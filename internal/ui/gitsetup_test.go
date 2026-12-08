package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/eutima/jelly-dev/internal/project"
)

// plainProject opens a folder that is not under git control, with the git setup switched on.
func plainProject(t *testing.T, hooks ProjectHooks) (ProjectModel, string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if hooks.EnsureGit == nil {
		hooks.EnsureGit = func(context.Context) error { return nil }
	}
	m, err := NewProjectModel(dir, "", project.Session{}, hooks)
	if err != nil {
		t.Fatal(err)
	}
	sized, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	return sized.(ProjectModel), dir
}

// feed runs the command of the window, with the commands of a batch, and hands every answer to the window.
func feed(t *testing.T, m ProjectModel, cmd tea.Cmd) ProjectModel {
	t.Helper()
	if cmd == nil {
		return m
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, each := range batch {
			m = feed(t, m, each)
		}
		return m
	}
	if msg == nil {
		return m
	}
	next, _ := m.Update(msg)
	return next.(ProjectModel)
}

func answer(t *testing.T, m ProjectModel, key string) (ProjectModel, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
	return next.(ProjectModel), cmd
}

func TestRepoSetup_AsksToStartRepository_WhenFolderIsNoRepository(t *testing.T) {
	m, _ := plainProject(t, ProjectHooks{})
	m = feed(t, m, m.checkRepository())
	if m.dlg == nil || !strings.Contains(m.dlg.title, "git repository") {
		t.Fatalf("no question: %+v", m.dlg)
	}
}

func TestRepoSetup_StartsRepositoryWithGitignoreAndCommit_WhenAnswerIsYes(t *testing.T) {
	m, dir := plainProject(t, ProjectHooks{})
	m = feed(t, m, m.checkRepository())
	m, cmd := answer(t, m, "y")
	if cmd == nil {
		t.Fatal("yes starts nothing")
	}
	m = feed(t, m, cmd)
	if _, err := os.Stat(filepath.Join(dir, ".gitignore")); err != nil {
		t.Fatalf("no .gitignore: %v (status %q %q)", err, m.status, m.editor.status)
	}
	if !inGitRepository(dir) || !strings.Contains(m.editor.status+m.status, "files committed") {
		t.Fatalf("status %q %q", m.status, m.editor.status)
	}
}

func TestRepoSetup_RemembersNever_WhenAnswerIsNever(t *testing.T) {
	declined := ""
	m, dir := plainProject(t, ProjectHooks{DeclineGit: func(root string) { declined = root }})
	m = feed(t, m, m.checkRepository())
	m, _ = answer(t, m, "v")
	if declined != dir || m.dlg != nil {
		t.Fatalf("declined %q, dialog %v", declined, m.dlg)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		t.Fatal("never must not start a repository")
	}
}

func TestRepoSetup_DoesNotAsk_WhenDeclinedBeforeOrAlreadyARepository(t *testing.T) {
	m, _ := plainProject(t, ProjectHooks{GitDeclined: func(string) bool { return true }})
	if m = feed(t, m, m.checkRepository()); m.dlg != nil {
		t.Fatal("asked again after never")
	}
	repo, _ := changedProject(t)
	repo.hooks.EnsureGit = func(context.Context) error { return nil }
	if repo = feed(t, repo, repo.checkRepository()); repo.dlg != nil {
		t.Fatal("asked inside a repository")
	}
}

func TestRepoSetup_DoesNothing_WhenHookIsMissing(t *testing.T) {
	dir := t.TempDir()
	m, err := NewProjectModel(dir, "", project.Session{}, ProjectHooks{})
	if err != nil {
		t.Fatal(err)
	}
	if m.checkRepository() != nil {
		t.Fatal("without the hook nothing may happen")
	}
}

func TestRepoSetup_ReportsFailure_WhenGitCannotBeInstalled(t *testing.T) {
	m, _ := plainProject(t, ProjectHooks{EnsureGit: func(context.Context) error { return errors.New("no network") }})
	next, _ := m.Update(gitMissingMsg{root: m.root})
	m = next.(ProjectModel)
	if m.toolStatus == "" {
		t.Fatal("no progress message while git installs")
	}
	next, _ = m.Update(m.repoState(m.root, errors.New("no network")))
	m = next.(ProjectModel)
	if got := m.status + m.editor.status; !strings.Contains(got, "could not be installed") || m.dlg != nil {
		t.Fatalf("status %q dialog %v", got, m.dlg)
	}
}
