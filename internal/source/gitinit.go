package source

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ErrNotInitializable is returned for a folder that must not get a repository on its own: the home folder and the root of a file system.
var ErrNotInitializable = errors.New("not a folder for a new git repository")

// gitignoreName is the file InitRepository writes.
const gitignoreName = ".gitignore"

// CommonGitignore holds what almost every project keeps out of git: secrets and local settings, dependencies, build output, caches,
// logs, and the files of editors and operating systems.
const CommonGitignore = `# Secrets and local settings
.env
.env.*
!.env.example
*.pem
*.key

# Dependencies
node_modules/
.venv/
venv/
__pycache__/
*.py[cod]
.pytest_cache/
.mypy_cache/
.ruff_cache/
.tox/

# Build output
dist/
build/
out/
target/
obj/
*.egg-info/
*.o
*.so
*.dll
*.exe
*.class
*.jar

# Test and coverage output
coverage/
.coverage
htmlcov/

# Logs and temporary files
*.log
*.tmp
*.swp
*~

# Editors and operating systems
.idea/
.vscode/
.DS_Store
Thumbs.db

# jd
.jd/
`

// CanInitialize tells whether dir may get a repository of its own: it must be a folder, not the home folder, and not the root of a
// file system. It does not look for an existing repository (the caller does, without starting a process).
func CanInitialize(dir, home string) error {
	dir = filepath.Clean(dir)
	info, err := os.Stat(dir)
	switch {
	case err != nil:
		return err
	case !info.IsDir():
		return fmt.Errorf("%s: %w: it is not a folder", dir, ErrNotInitializable)
	case filepath.Dir(dir) == dir:
		return fmt.Errorf("%s: %w: it is the root of a file system", dir, ErrNotInitializable)
	case home != "" && sameFolder(dir, home):
		return fmt.Errorf("%s: %w: it is your home folder", dir, ErrNotInitializable)
	}
	return nil
}

func sameFolder(a, b string) bool {
	infoA, errA := os.Stat(a)
	infoB, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(infoA, infoB)
}

// InitRepository makes dir a git repository: git init, a .gitignore with the common exclusions (an existing one is kept as it is), and
// a first commit of everything that is not ignored. It returns the number of files committed. A folder that is a repository already is
// left alone and is an error.
func InitRepository(ctx context.Context, dir string) (files int, err error) {
	if _, statErr := os.Stat(filepath.Join(dir, ".git")); statErr == nil {
		return 0, fmt.Errorf("%s is a git repository already", dir)
	}
	if _, err := runGit(ctx, dir, MaxTextBytes, "init", "-q"); err != nil {
		return 0, fmt.Errorf("git init: %w", err)
	}
	ignore := filepath.Join(dir, gitignoreName)
	if _, statErr := os.Stat(ignore); errors.Is(statErr, os.ErrNotExist) {
		if err := os.WriteFile(ignore, []byte(CommonGitignore), 0o644); err != nil { // #nosec G306 -- a .gitignore is meant to be read
			return 0, fmt.Errorf("write %s: %w", gitignoreName, err)
		}
	}
	if _, err := runGit(ctx, dir, MaxTextBytes, "add", "-A"); err != nil {
		return 0, fmt.Errorf("git add: %w", err)
	}
	listed, err := runGit(ctx, dir, MaxTextBytes, "diff", "--cached", "--name-only", "-z")
	if err != nil {
		return 0, fmt.Errorf("list the files to commit: %w", err)
	}
	files = len(strings.FieldsFunc(string(listed), func(r rune) bool { return r == 0 }))
	args := []string{"commit", "-q", "-m", "chore: initial commit"}
	if !identityKnown(ctx, dir) { // a machine that never committed has no name: commit as jd instead of failing
		args = append([]string{"-c", "user.name=jd", "-c", "user.email=jd@localhost"}, args...)
	}
	if _, err := runGit(ctx, dir, MaxTextBytes, args...); err != nil {
		return files, fmt.Errorf("git commit: %w", err)
	}
	return files, nil
}

// identityKnown tells whether git has a name and an email to commit with.
func identityKnown(ctx context.Context, dir string) bool {
	name, errName := runGit(ctx, dir, MaxTextBytes, "config", "user.name")
	email, errEmail := runGit(ctx, dir, MaxTextBytes, "config", "user.email")
	return errName == nil && errEmail == nil && strings.TrimSpace(string(name)) != "" && strings.TrimSpace(string(email)) != ""
}
