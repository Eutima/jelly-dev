package ui

import (
	"github.com/eutima/jelly-dev/internal/diff"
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
// Update and View run on one goroutine, so the marks cache that View fills needs no lock.
type gitMarks struct {
	active  bool               // the project is in a git repository: the editors show the gutter column
	heads   map[string]gitHead // by absolute path of the open files
	changed []string           // absolute paths of the files that differ from HEAD, sorted by path, case ignored (pathLess)
	rev     string             // the commit the heads were read from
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
	rev     string
	heads   map[string]gitHead
}

// update replaces what is known with the answer of a look at the repository.
func (g *gitMarks) update(msg gitStateMsg) {
	if g == nil {
		return
	}
	g.active, g.changed, g.rev, g.heads = msg.active, msg.changed, msg.rev, msg.heads
	if g.heads == nil {
		g.heads = map[string]gitHead{}
	}
	for path := range g.cache { // the marks of a file that is no longer open are not kept
		if _, open := g.heads[path]; !open {
			delete(g.cache, path)
		}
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
