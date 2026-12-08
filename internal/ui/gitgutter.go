package ui

import (
	"context"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/eutima/jelly-dev/internal/diff"
	"github.com/eutima/jelly-dev/internal/source"
	"github.com/eutima/jelly-dev/internal/vimbuf"
)

// gitKind tells how a line of the buffer differs from the last commit.
type gitKind int

const (
	gitSame     gitKind = iota
	gitAdded            // the line is not in HEAD
	gitModified         // the line replaces others of HEAD
	gitDeleted          // lines of HEAD were removed in front of this line
)

// gitMaxLines is the size of the buffers that are compared with HEAD while typing; a bigger file shows no marks.
const gitMaxLines = 20000

// Glyphs of the gutter column. Every one fills a single cell.
const (
	gitAddedMark    = "+"
	gitModifiedMark = "~"
	gitDeletedMark  = "_"
)

// gitHead is what a file has in the last commit.
type gitHead struct {
	lines []string // no lines for an untracked file: all of its lines are new
	known bool     // false: nothing to compare with (an ignored file, a file that cannot be read)
}

// gitMarks is what the project window knows about the uncommitted changes: the text of every open file in HEAD, and the files
// that differ from it. The window owns it and every editor holds the same pointer, because an editor is copied on every key press.
type gitMarks struct {
	active  bool               // the project is in a git repository: the editors show the gutter column
	heads   map[string]gitHead // by absolute path of the open files
	changed []string           // absolute paths of the files that differ from HEAD, sorted
	version int                // counts the updates, so cached marks of an older state are dropped
	cache   map[string]gitCache
}

// gitCache holds the marks computed for one revision of a buffer.
type gitCache struct {
	revision, version int
	kinds             []gitKind
}

func newGitMarks() *gitMarks {
	return &gitMarks{heads: map[string]gitHead{}, cache: map[string]gitCache{}}
}

// gitStateMsg carries the answer of a look at the repository.
type gitStateMsg struct {
	root    string
	active  bool
	changed []string
	heads   map[string]gitHead
}

// update replaces what is known with the answer of a look at the repository.
func (g *gitMarks) update(msg gitStateMsg) {
	if g == nil {
		return
	}
	g.active, g.changed, g.heads = msg.active, msg.changed, msg.heads
	if g.heads == nil {
		g.heads = map[string]gitHead{}
	}
	g.version++
}

// knows tells whether the last look covered a file.
func (g *gitMarks) knows(path string) bool {
	if g == nil {
		return true
	}
	_, found := g.heads[path]
	return found
}

// kinds returns for every line of the buffer how it differs from HEAD (nil: no differences, or nothing to compare with).
func (g *gitMarks) kinds(path string, buffer *vimbuf.Buffer) []gitKind {
	if g == nil || !g.active || path == "" {
		return nil
	}
	head, found := g.heads[path]
	if !found || !head.known || buffer.LineCount() > gitMaxLines || len(head.lines) > gitMaxLines {
		return nil
	}
	if cached, hit := g.cache[path]; hit && cached.revision == buffer.Revision() && cached.version == g.version {
		return cached.kinds
	}
	kinds := lineKinds(head.lines, buffer.Lines())
	g.cache[path] = gitCache{revision: buffer.Revision(), version: g.version, kinds: kinds}
	return kinds
}

// lineKinds compares the lines of HEAD with the lines of the buffer. It returns nil when they are the same.
func lineKinds(old, current []string) []gitKind {
	var kinds []gitKind
	mark := func(line int, kind gitKind) {
		if line >= len(current) {
			line = len(current) - 1 // lines removed at the end of the file: the mark sits on the last line
		}
		if line < 0 {
			return
		}
		if kinds == nil {
			kinds = make([]gitKind, len(current))
		}
		if kinds[line] == gitSame {
			kinds[line] = kind
		}
	}
	for _, block := range diff.Lines(old, current) {
		if block.Kind != diff.Change {
			continue
		}
		switch {
		case len(block.New) == 0:
			mark(block.NewStart, gitDeleted)
		default:
			kind := gitModified
			if len(block.Old) == 0 {
				kind = gitAdded
			}
			for line := block.NewStart; line < block.NewStart+len(block.New); line++ {
				mark(line, kind)
			}
		}
	}
	return kinds
}

// gitKindAt is the kind of a line of a slice that may be nil or shorter.
func gitKindAt(kinds []gitKind, line int) gitKind {
	if line < 0 || line >= len(kinds) {
		return gitSame
	}
	return kinds[line]
}

// gitWidth is the width of the gutter column that shows the changes: one cell in the vim style inside a repository.
func (m EditorModel) gitWidth() int {
	if m.git != nil && m.git.active && m.nano == nil {
		return 1
	}
	return 0
}

// gitCell is the gutter cell of a line.
func (m EditorModel) gitCell(kind gitKind) string {
	switch kind {
	case gitAdded:
		return m.theme.StatusAdded.Render(gitAddedMark)
	case gitModified:
		return m.theme.StatusModified.Render(gitModifiedMark)
	case gitDeleted:
		return m.theme.StatusDeleted.Render(gitDeletedMark)
	}
	return m.theme.LineNumber.Render(" ")
}

// WithGit gives the editor the uncommitted changes of the project window and the gutter column that shows them.
func (m EditorModel) WithGit(git *gitMarks) EditorModel {
	m.git = git
	return m
}

// checkGit looks at the repository in the background: which files differ from HEAD, and what the open files have in HEAD.
func (m ProjectModel) checkGit() tea.Cmd {
	root := m.root
	if !inGitRepository(root) {
		return func() tea.Msg { return gitStateMsg{root: root} }
	}
	var paths []string
	for _, e := range m.openEditors() {
		if path := e.Path(); path != "" && !e.doc.New {
			paths = append(paths, path)
		}
	}
	return func() tea.Msg {
		changed, _, err := source.ChangedPaths(root)
		if err != nil {
			return gitStateMsg{root: root} // an error counts as no repository: the next look tries again
		}
		isChanged := map[string]bool{}
		for _, path := range changed {
			isChanged[path] = true
		}
		heads := make(map[string]gitHead, len(paths))
		for _, path := range paths {
			text, found, err := source.HeadText(context.Background(), path)
			switch {
			case err != nil:
				heads[path] = gitHead{}
			case found:
				heads[path] = gitHead{lines: diff.SplitLines(text), known: true}
			default:
				heads[path] = gitHead{known: isChanged[path]} // a new file: every line is added
			}
		}
		sort.Slice(changed, func(i, j int) bool { return treeLess(changed[i], changed[j]) })
		return gitStateMsg{root: root, active: true, changed: changed, heads: heads}
	}
}

// gitUnknown tells whether an open file was not covered by the last look at the repository.
func (m ProjectModel) gitUnknown() bool {
	if m.git == nil {
		return false
	}
	for _, e := range m.openEditors() {
		if path := e.Path(); path != "" && !e.doc.New && !m.git.knows(path) {
			return true
		}
	}
	return false
}

// nextChanged opens the next file that differs from HEAD, after the shown one in path order, wrapping around.
func (m ProjectModel) nextChanged() (tea.Model, tea.Cmd) { return m.stepChanged(1) }

// prevChanged opens the previous file that differs from HEAD, wrapping around.
func (m ProjectModel) prevChanged() (tea.Model, tea.Cmd) { return m.stepChanged(-1) }

// stepChanged opens the file that differs from HEAD after (direction 1) or before (-1) the shown one in path order.
func (m ProjectModel) stepChanged(direction int) (tea.Model, tea.Cmd) {
	if !inGitRepository(m.root) {
		m.say("E1: "+m.root+" is not a git repository, there are no uncommitted changes", true)
		return m, nil
	}
	changed := m.git.changedFiles()
	if len(changed) == 0 {
		m.say("No uncommitted changes", false)
		return m, m.checkGit() // the list may be out of date: look again
	}
	current := m.editor.Path()
	count := len(changed)
	index := sort.Search(count, func(i int) bool { return !treeLess(changed[i], current) }) // where the shown file is, or would be
	if direction > 0 && index < count && changed[index] == current {
		index++
	} else if direction < 0 {
		index--
	}
	next := changed[(index%count+count)%count]
	if next == current {
		m.say("No other file with uncommitted changes", false)
		return m, nil
	}
	if err := m.openFile(next, false); err != nil {
		m.say(err.Error(), true)
		return m, nil
	}
	m.say(filepath.Base(next)+" ("+strconv.Itoa(slices.Index(changed, next)+1)+" of "+strconv.Itoa(len(changed))+" changed files)", false)
	return m, m.checkGit()
}

// changedFiles returns the files that differ from HEAD as last seen.
func (g *gitMarks) changedFiles() []string {
	if g == nil {
		return nil
	}
	return g.changed
}

// treeLess tells whether the absolute path a is listed before b in the file tree: in every folder the folders come first (with all
// they hold), then the files, each by name without regard to case.
func treeLess(a, b string) bool {
	partsA, partsB := strings.Split(a, string(filepath.Separator)), strings.Split(b, string(filepath.Separator))
	for i := 0; i < len(partsA) && i < len(partsB); i++ {
		if partsA[i] == partsB[i] {
			continue
		}
		dirA, dirB := i < len(partsA)-1, i < len(partsB)-1 // an element that is not the last one is a folder
		if dirA != dirB {
			return dirA
		}
		lowerA, lowerB := strings.ToLower(partsA[i]), strings.ToLower(partsB[i])
		if lowerA != lowerB {
			return lowerA < lowerB
		}
		return partsA[i] < partsB[i]
	}
	return len(partsA) < len(partsB)
}
