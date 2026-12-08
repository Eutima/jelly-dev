package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/eutima/jelly-dev/internal/filetree"
	"github.com/eutima/jelly-dev/internal/project"
)

func TestLineKinds_MarksAddedModifiedAndDeleted_WhenBufferDiffersFromHead(t *testing.T) {
	head := []string{"a", "b", "c", "d", "e"}
	current := []string{"a", "B", "c", "new", "d"} // b changed, new added, e removed at the end
	got := lineKinds(head, current)
	want := []gitKind{gitSame, gitModified, gitSame, gitAdded, gitDeleted}
	if len(got) != len(want) {
		t.Fatalf("kinds = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d: %v, want %v", i, got[i], want[i])
		}
	}
	if lineKinds(head, head) != nil {
		t.Error("equal texts have no marks")
	}
}

// gitEditor is an editor of a file whose HEAD text is given, with the gutter active.
func gitEditor(t *testing.T, head, text string) EditorModel {
	t.Helper()
	m, path := newEditorForTest(t, text)
	marks := newGitMarks()
	marks.update(gitStateMsg{active: true, heads: map[string]gitHead{path: {lines: strings.Split(strings.TrimSuffix(head, "\n"), "\n"), known: true}}})
	return m.WithGit(marks)
}

func TestView_ShowsGutterMarksAndNoEllipsis_WhenFileDiffersFromHead(t *testing.T) {
	m := gitEditor(t, "one\ntwo\nthree\n", "one\nTWO\nthree\nfour\n")
	view := stripANSI(m.View())
	if !strings.Contains(view, "~ ") && !strings.Contains(view, "~") {
		t.Fatalf("no modified mark:\n%s", view)
	}
	if !strings.Contains(view, "+") || strings.Contains(view, "…") {
		t.Fatalf("view:\n%s", view)
	}
	if got := m.gitWidth(); got != 1 {
		t.Errorf("gitWidth = %d", got)
	}
}

func TestView_ShowsNoGutter_WhenNotInRepositoryOrNano(t *testing.T) {
	m, _ := newEditorForTest(t, "x\n")
	if m.gitWidth() != 0 {
		t.Error("no git state: no column")
	}
	m = gitEditor(t, "x\n", "y\n")
	m.git.active = false
	if m.gitWidth() != 0 {
		t.Error("outside a repository: no column")
	}
}

func TestKinds_FollowUnsavedEdits_WhenTyping(t *testing.T) {
	m := gitEditor(t, "one\ntwo\n", "one\ntwo\n")
	if m.git.kinds(m.doc.Path, m.vim) != nil {
		t.Fatal("same as HEAD: no marks")
	}
	m, _ = typeEditor(m, "ox<esc>")
	if kinds := m.git.kinds(m.doc.Path, m.vim); len(kinds) < 2 || kinds[1] != gitAdded {
		t.Fatalf("kinds after open line: %v", kinds)
	}
}

// changedProject makes a committed repository with two modified files and returns a window on it.
func changedProject(t *testing.T) (ProjectModel, string) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("old\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q", "-b", "main")
	run("add", "-A")
	run("commit", "-q", "-m", "first")
	for _, name := range []string{"a.txt", "c.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("new\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m, err := NewProjectModel(dir, filepath.Join(dir, "a.txt"), project.Session{}, ProjectHooks{})
	if err != nil {
		t.Fatal(err)
	}
	sized, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	return sized.(ProjectModel), dir
}

// lookAtRepo runs the look at the repository and hands the answer to the window.
func lookAtRepo(t *testing.T, m ProjectModel) ProjectModel {
	t.Helper()
	msg := m.checkGit()()
	next, _ := m.Update(msg)
	return next.(ProjectModel)
}

func TestNextChanged_OpensNextChangedFileAndWraps_WhenGnPressed(t *testing.T) {
	m, dir := changedProject(t)
	m = lookAtRepo(t, m)
	next, _ := m.nextChanged()
	m = next.(ProjectModel)
	if got := m.editor.Path(); got != filepath.Join(dir, "c.txt") {
		t.Fatalf("after a.txt: %s", got)
	}
	next, _ = m.nextChanged()
	m = next.(ProjectModel)
	if got := m.editor.Path(); got != filepath.Join(dir, "a.txt") {
		t.Fatalf("wrapped: %s", got)
	}
}

func TestNextChanged_SaysSo_WhenNothingChanged(t *testing.T) {
	m, dir := changedProject(t)
	for _, name := range []string{"a.txt", "c.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("old\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m = lookAtRepo(t, m)
	next, _ := m.nextChanged()
	if got := next.(ProjectModel).editor.status; !strings.Contains(got, "No uncommitted changes") {
		t.Fatalf("status = %q", got)
	}
}

func TestKeyGN_SendsNextChangeCommand_WhenInProjectWindow(t *testing.T) {
	m, _ := changedProject(t)
	e := m.editor
	e, _ = typeEditor(e, "g")
	_, cmd := typeEditor(e, "n")
	if cmd == nil {
		t.Fatal("no command")
	}
	if msg, ok := cmd().(ExCommandMsg); !ok || msg.Command != "nextchange" {
		t.Fatalf("msg = %#v", msg)
	}
}

func TestPrevChanged_OpensPreviousChangedFileAndWraps_WhenCtrlUpPressed(t *testing.T) {
	m, dir := changedProject(t)
	m = lookAtRepo(t, m)
	prev, _ := m.prevChanged()
	m = prev.(ProjectModel)
	if got := m.editor.Path(); got != filepath.Join(dir, "c.txt") {
		t.Fatalf("wrapped back from a.txt: %s", got)
	}
	_, send := m.editor.Update(tea.KeyMsg{Type: tea.KeyCtrlUp})
	if send == nil {
		t.Fatal("ctrl+up sends nothing in normal mode")
	}
	if msg, ok := send().(ExCommandMsg); !ok || msg.Command != "prevchange" {
		t.Fatalf("msg = %#v", msg)
	}
}

func TestPathLess_FollowsTheTreeOrder_WhenCaseAndFoldersDiffer(t *testing.T) {
	root := string(filepath.Separator) + "p" + string(filepath.Separator)
	want := []string{"a/b", "docs/x.md", "src/a.go", "a_file", "alpha.txt", "README.md", "Zed.txt"}
	got := []string{"Zed.txt", "src/a.go", "README.md", "a_file", "a/b", "alpha.txt", "docs/x.md"}
	for i := range got {
		got[i] = root + filepath.FromSlash(got[i])
	}
	sort.Slice(got, func(i, j int) bool { return filetree.PathLess(got[i], got[j]) })
	for i := range want {
		if got[i] != root+filepath.FromSlash(want[i]) {
			t.Fatalf("order = %v", got)
		}
	}
}

func TestNextChanged_FollowsTheTreeOrder_WhenNamesDifferInCase(t *testing.T) {
	m, dir := changedProject(t)
	for _, name := range []string{"Zed.txt", "alpha.txt", "sub/inner.txt"} {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m = lookAtRepo(t, m)
	var visited []string
	for i := 0; i < 5; i++ {
		next, _ := m.nextChanged()
		m = next.(ProjectModel)
		visited = append(visited, filepath.ToSlash(strings.TrimPrefix(m.editor.Path(), dir+string(filepath.Separator))))
	}
	// sub/ is a folder: it comes first; then a.txt (the shown file), alpha.txt, c.txt, Zed.txt; a.txt starts again
	if got := strings.Join(visited, " "); got != "alpha.txt c.txt Zed.txt sub/inner.txt a.txt" {
		t.Fatalf("visited: %s", got)
	}
}

// TestNextChanged_MatchesTheRowsOfTheTree_WhenFoldersAreNested compares the order of the jump with the rows the tree shows.
func TestNextChanged_MatchesTheRowsOfTheTree_WhenFoldersAreNested(t *testing.T) {
	m, dir := changedProject(t)
	names := []string{"a/b/c.txt", "b/a.txt", "B/z.txt", "a/Z.txt", "a/b/A.txt", "Mid.txt", "x/y/z/deep.txt", "x/o.txt"}
	for _, name := range names {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m.tree.Refresh()
	var expand func(n *filetree.Node)
	expand = func(n *filetree.Node) {
		for _, child := range n.Children {
			if child.Dir {
				m.tree.Expand(child)
				expand(child)
			}
		}
	}
	expand(m.tree.Root)
	var want []string
	changed := map[string]bool{}
	for _, path := range m.git.changed {
		changed[path] = true
	}
	m = lookAtRepo(t, m)
	for _, path := range m.git.changed {
		changed[path] = true
	}
	for _, row := range m.tree.Visible() {
		if !row.Dir && changed[row.Path] {
			want = append(want, row.Path)
		}
	}
	if got := m.git.changed; strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("jump order:\n%s\ntree order:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestGitUnknown_IsFalse_WhenTheLastLookFoundNoRepository(t *testing.T) {
	m, _ := changedProject(t)
	m.git.update(gitStateMsg{root: m.root}) // a look that failed or found no repository
	if m.gitUnknown() {
		t.Fatal("a failed look must not be repeated on every tick of the file watch")
	}
}

func TestUpdate_DropsTheMarksOfClosedFiles_WhenHeadsChange(t *testing.T) {
	marks := newGitMarks()
	marks.cache["/gone"] = gitCache{}
	marks.cache["/kept"] = gitCache{}
	marks.update(gitStateMsg{active: true, heads: map[string]gitHead{"/kept": {}}})
	if _, found := marks.cache["/gone"]; found || len(marks.cache) != 1 {
		t.Fatalf("cache = %v", marks.cache)
	}
}

func TestCheckGit_KeepsHeadsOfTheSameCommit_WhenLookedAtAgain(t *testing.T) {
	m, dir := changedProject(t)
	m = lookAtRepo(t, m)
	path := filepath.Join(dir, "a.txt")
	m.git.heads[path] = gitHead{lines: []string{"kept"}, known: true} // what a second look must not read again
	m = lookAtRepo(t, m)
	if got := m.git.heads[path].lines; len(got) != 1 || got[0] != "kept" {
		t.Fatalf("heads were read again: %v", got)
	}
}
