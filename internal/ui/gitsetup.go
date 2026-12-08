package ui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/eutima/jelly-dev/internal/source"
)

// gitInstallTimeout is how long installing git may take.
const gitInstallTimeout = 12 * time.Minute

// gitInitTimeout is how long the first commit of a new repository may take.
const gitInitTimeout = 5 * time.Minute

// gitButtons are the choices of the question whether a folder should become a git repository.
var gitButtons = []dialogButton{{"yes", "Yes", "y"}, {"no", "Not now", "n"}, {"never", "Never", "v"}}

// gitMissingMsg says that git cannot be found: it is installed for the user now.
type gitMissingMsg struct{ root string }

// repoStateMsg is the result of making sure that git exists and of the look at the project folder. ask is true when the folder is
// not in a git repository and the user should be asked whether to make one.
type repoStateMsg struct {
	root       string
	installErr error
	ask        bool
}

// repoInitMsg is the result of making the project folder a git repository.
type repoInitMsg struct {
	root  string
	files int
	err   error
}

// checkRepository makes sure git is installed and, in a folder that is not under git control, offers to start a repository. Without
// the hook EnsureGit (tests, a window without setup) it does nothing.
func (m ProjectModel) checkRepository() tea.Cmd {
	if m.hooks.EnsureGit == nil {
		return nil
	}
	root := m.root
	return func() tea.Msg {
		if _, err := exec.LookPath("git"); err != nil {
			return gitMissingMsg{root: root}
		}
		return m.repoState(root, nil)
	}
}

// repoState looks at the folder once git is known to be there.
func (m ProjectModel) repoState(root string, installErr error) repoStateMsg {
	msg := repoStateMsg{root: root, installErr: installErr}
	if installErr != nil || inGitRepository(root) {
		return msg
	}
	home, _ := os.UserHomeDir()
	if source.CanInitialize(root, home) != nil || m.insideScratch(root) {
		return msg
	}
	msg.ask = m.hooks.GitDeclined == nil || !m.hooks.GitDeclined(root)
	return msg
}

// insideScratch tells whether the folder is the folder of the scratch files or below it: they belong to no project.
func (m ProjectModel) insideScratch(root string) bool {
	if m.hooks.ScratchDir == nil {
		return false
	}
	scratch := m.hooks.ScratchDir()
	if scratch == "" {
		return false
	}
	rel, err := filepath.Rel(scratch, root)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// installGit installs git for the user in the background.
func (m ProjectModel) installGit(msg gitMissingMsg) (tea.Model, tea.Cmd) {
	if msg.root != m.root {
		return m, nil
	}
	m.toolStatus = "Git is missing: installing it for your user (about 250 MB)..."
	ensure := m.hooks.EnsureGit
	return m, func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), gitInstallTimeout)
		defer cancel()
		return m.repoState(msg.root, ensure(ctx))
	}
}

// repoChecked handles the result: a failed installation is reported, a folder without repository gets the question.
func (m ProjectModel) repoChecked(msg repoStateMsg) (tea.Model, tea.Cmd) {
	if msg.root != m.root {
		return m, nil // the window shows another project by now
	}
	m.toolStatus = ""
	switch {
	case msg.installErr != nil:
		m.say("Git is not installed and could not be installed: "+msg.installErr.Error(), true)
	case msg.ask && m.dlg == nil:
		root := msg.root
		m.dlg = &unsavedDialog{
			title:   "Start a git repository in this folder?",
			hint:    " y yes, n not now, v never ask for this folder",
			buttons: gitButtons,
			strict:  true, // ctrl+d does not start a repository
			then:    func(next ProjectModel) (tea.Model, tea.Cmd) { return next.initRepository() },
			never: func(next ProjectModel) ProjectModel {
				if next.hooks.DeclineGit != nil {
					next.hooks.DeclineGit(root)
				}
				return next
			},
		}
	case msg.installErr == nil && !msg.ask:
		return m, m.checkGit() // git may have just been installed: look at the repository again
	}
	return m, nil
}

// initRepository makes the project folder a git repository with the common .gitignore and a first commit, in the background.
func (m ProjectModel) initRepository() (tea.Model, tea.Cmd) {
	root := m.root
	m.toolStatus = "Starting a git repository..."
	return m, func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), gitInitTimeout)
		defer cancel()
		files, err := source.InitRepository(ctx, root)
		return repoInitMsg{root: root, files: files, err: err}
	}
}

// repoInitialized reports what InitRepository did and shows the new .gitignore in the tree.
func (m ProjectModel) repoInitialized(msg repoInitMsg) (tea.Model, tea.Cmd) {
	if msg.root != m.root {
		return m, nil
	}
	m.toolStatus = ""
	if msg.err != nil {
		m.say("E1: "+msg.err.Error(), true)
		return m, m.checkGit()
	}
	m.tree.Refresh()
	m.say(fmt.Sprintf("Git repository started in %s: .gitignore written, %d files committed", msg.root, msg.files), false)
	return m, m.checkGit()
}
