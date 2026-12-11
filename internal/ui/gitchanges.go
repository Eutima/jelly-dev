package ui

import (
	"context"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/eutima/jelly-dev/internal/diff"
	"github.com/eutima/jelly-dev/internal/filetree"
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
		sort.Slice(changed, func(i, j int) bool { return filetree.PathLess(changed[i], changed[j]) })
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

// nextChanged moves to the next changed line: the next change of the shown file, and after its last one the first change of the
// next file with uncommitted changes (files in the order of the file tree, wrapping around).
func (m ProjectModel) nextChanged() (tea.Model, tea.Cmd) { return m.stepChanged(1) }

// prevChanged moves to the previous changed line, the other way round.
func (m ProjectModel) prevChanged() (tea.Model, tea.Cmd) { return m.stepChanged(-1) }

// headLookupTimeout bounds the look at a file in HEAD that a jump to a change waits for.
const headLookupTimeout = 5 * time.Second

// changeStarts returns the lines (zero-based) where a run of changed lines begins.
func changeStarts(kinds []gitKind) []int {
	var starts []int
	for i, kind := range kinds {
		if kind != gitSame && (i == 0 || kinds[i-1] == gitSame) {
			starts = append(starts, i)
		}
	}
	return starts
}

// shownChangeStarts returns where the changes of the shown file begin. A file that the last look did not cover (it was just opened)
// is compared with its text in HEAD here, so that the cursor can go to its first change at once.
func (m ProjectModel) shownChangeStarts() []int {
	path := m.editor.Path()
	if path == "" {
		return nil
	}
	if !m.git.knows(path) {
		head := gitHead{known: true} // not in HEAD: a new file, every line is added
		ctx, cancel := context.WithTimeout(context.Background(), headLookupTimeout)
		text, found, err := source.HeadText(ctx, path)
		cancel()
		if err != nil {
			m.say("Cannot read "+filepath.Base(path)+" in HEAD: "+err.Error(), true)
			return nil
		} else if found {
			head.lines = diff.SplitLines(text)
		}
		m.git.heads[path] = head
	}
	return changeStarts(m.git.kinds(path, m.editor.vim))
}

// moveToChange puts the cursor of the shown file on a line and scrolls to it.
func (m *ProjectModel) moveToChange(line int) {
	m.editor.vim.GotoLine(line + 1)
	row, col := m.editor.Cursor()
	m.editor = m.editor.At(row, col)
}

// stepChanged moves the cursor to the next (direction 1) or previous (-1) changed line. It stays in the shown file while that has
// more changes in that direction, then opens the file after or before it in the order of the file tree (filetree.PathLess).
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
	if starts := m.shownChangeStarts(); len(starts) > 0 {
		row, _ := m.editor.Cursor()
		for step := range starts {
			index := step
			if direction < 0 {
				index = len(starts) - 1 - step
			}
			if (direction > 0 && starts[index] > row) || (direction < 0 && starts[index] < row) {
				m.moveToChange(starts[index])
				m.say(filepath.Base(current)+": change "+strconv.Itoa(index+1)+" of "+strconv.Itoa(len(starts)), false)
				return m, nil
			}
		}
	}
	count := len(changed)
	index := sort.Search(count, func(i int) bool { return !filetree.PathLess(changed[i], current) }) // where the shown file is, or would be
	if direction > 0 && index < count && changed[index] == current {
		index++
	} else if direction < 0 {
		index--
	}
	next := changed[(index%count+count)%count]
	if next != current {
		if err := m.openFile(next, false); err != nil {
			m.say(err.Error(), true)
			return m, nil
		}
	}
	starts := m.shownChangeStarts()
	if len(starts) > 0 { // the first change of the next file, the last one of the previous file; a lone file wraps around
		target := starts[0]
		if direction < 0 {
			target = starts[len(starts)-1]
		}
		m.moveToChange(target)
	} else if next == current {
		m.say("No other file with uncommitted changes", false)
		return m, nil
	}
	m.say(filepath.Base(next)+" ("+strconv.Itoa(slices.Index(changed, next)+1)+" of "+strconv.Itoa(count)+" changed files)", false)
	return m, m.checkGit()
}
