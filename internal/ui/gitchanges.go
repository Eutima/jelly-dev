package ui

import (
	"context"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/eutima/jelly-dev/internal/diff"
	"github.com/eutima/jelly-dev/internal/source"
)

// checkGit looks at the repository in the background: which files differ from HEAD, and what the open files have in HEAD. The text
// of a file in a commit never changes, so the heads of the last look are kept while HEAD is the same commit.
func (m ProjectModel) checkGit() tea.Cmd {
	root := m.root
	var paths []string
	for _, e := range m.openEditors() {
		if path := e.Path(); path != "" && !e.doc.New {
			paths = append(paths, path)
		}
	}
	lastRev, lastHeads := "", map[string]gitHead{}
	if m.git != nil {
		lastRev, lastHeads = m.git.rev, maps.Clone(m.git.heads) // copied here: the command runs beside the window
	}
	return func() tea.Msg {
		if !inGitRepository(root) {
			return gitStateMsg{root: root}
		}
		changed, err := source.ChangedPaths(root)
		if err != nil {
			return gitStateMsg{root: root} // an error counts as no repository: the next look on a key press tries again
		}
		rev := source.HeadRevision(context.Background(), root)
		isChanged := map[string]bool{}
		for _, path := range changed {
			isChanged[path] = true
		}
		heads := make(map[string]gitHead, len(paths))
		for _, path := range paths {
			if known, found := lastHeads[path]; found && rev == lastRev && (known.known || !isChanged[path]) {
				heads[path] = known
				continue
			}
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
		sort.Slice(changed, func(i, j int) bool { return pathLess(changed[i], changed[j]) })
		return gitStateMsg{root: root, active: true, changed: changed, rev: rev, heads: heads}
	}
}

// gitUnknown tells whether an open file was not covered by the last look at the repository. Outside a repository, and after a look
// that failed, nothing is unknown: the look is repeated on key presses, not on every tick of the file watch.
func (m ProjectModel) gitUnknown() bool {
	if m.git == nil || !m.git.active {
		return false
	}
	for _, e := range m.openEditors() {
		if path := e.Path(); path != "" && !e.doc.New && !m.git.knows(path) {
			return true
		}
	}
	return false
}

// nextChanged opens the next file that differs from HEAD, after the shown one files of a folder first, then its subfolders, wrapping around.
func (m ProjectModel) nextChanged() (tea.Model, tea.Cmd) { return m.stepChanged(1) }

// prevChanged opens the previous file that differs from HEAD, wrapping around.
func (m ProjectModel) prevChanged() (tea.Model, tea.Cmd) { return m.stepChanged(-1) }

// stepChanged opens the file that differs from HEAD after (direction 1) or before (-1) the shown one in the order of pathLess.
func (m ProjectModel) stepChanged(direction int) (tea.Model, tea.Cmd) {
	if m.git == nil || !m.git.active {
		m.say("E1: "+m.root+" is not a git repository, there are no uncommitted changes", true)
		return m, m.checkGit() // the first look may not be through yet
	}
	changed := m.git.changed
	if len(changed) == 0 {
		m.say("No uncommitted changes", false)
		return m, m.checkGit() // the list may be out of date: look again
	}
	current := m.editor.Path()
	count := len(changed)
	index := sort.Search(count, func(i int) bool { return !pathLess(changed[i], current) }) // where the shown file is, or would be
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
	m.say(filepath.Base(next)+" ("+strconv.Itoa(slices.Index(changed, next)+1)+" of "+strconv.Itoa(count)+" changed files)", false)
	return m, m.checkGit()
}

// pathLess is the order in which the changed files are stepped through: by absolute path, without regard to case.
func pathLess(a, b string) bool {
	lowerA, lowerB := strings.ToLower(a), strings.ToLower(b)
	if lowerA != lowerB {
		return lowerA < lowerB
	}
	return a < b // the same path in another case: any fixed order will do
}
