package source

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
)

// HeadRevision returns the id of the last commit of the repository around dir, "" when there is none (a repository without commits,
// or no repository).
func HeadRevision(ctx context.Context, dir string) string {
	out, err := runGit(ctx, dir, MaxTextBytes, "rev-parse", "--verify", "-q", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// HeadText returns the text a file has in the last commit. found is false when HEAD does not hold the file (a new file, an
// ignored file, or a repository without commits). A binary or too large file, and a repository that cannot be read, are errors.
func HeadText(ctx context.Context, path string) (text string, found bool, err error) {
	dir, name := filepath.Split(path)
	if HeadRevision(ctx, dir) == "" {
		return "", false, nil // no commits yet: there is nothing to compare with
	}
	listed, err := runGit(ctx, dir, MaxTextBytes, "ls-tree", "-z", "--name-only", "HEAD", "--", name)
	if err != nil {
		return "", false, fmt.Errorf("look up %s in HEAD: %w", name, err)
	}
	if len(listed) == 0 {
		return "", false, nil
	}
	data, err := runGit(ctx, dir, MaxTextBytes+1, "cat-file", "blob", "HEAD:./"+name)
	if err != nil {
		return "", false, fmt.Errorf("read %s from HEAD: %w", name, err)
	}
	text, err = checkText(name, data)
	return text, err == nil, err
}

// ChangedPaths returns the paths of the files of the repository around dir that differ from HEAD (modified, added, renamed,
// untracked) and lie below dir. Deleted files are not listed: there is nothing to open. The paths start with dir as given, not with the repository
// root git reports (which has symbolic links resolved), so they match the paths of the files a window has open. A directory
// outside a repository is an error.
func ChangedPaths(dir string) ([]string, error) {
	changes, err := OpenGit(dir, GitSpec{})
	if err != nil {
		return nil, err
	}
	files, err := changes.List()
	if err != nil {
		return nil, err
	}
	prefix, err := runGit(context.Background(), dir, MaxTextBytes, "rev-parse", "--show-prefix")
	if err != nil {
		return nil, fmt.Errorf("find the place of %s in the repository: %w", dir, err)
	}
	top := filepath.Clean(dir) // dir with the folders below the repository root taken off
	for _, element := range strings.Split(strings.Trim(strings.TrimSpace(string(prefix)), "/"), "/") {
		if element != "" {
			top = filepath.Dir(top)
		}
	}
	inside := filepath.Clean(dir) + string(filepath.Separator)
	var paths []string
	for _, file := range files {
		path := filepath.Join(top, filepath.FromSlash(file.Path))
		if file.Status != StatusDeleted && strings.HasPrefix(path, inside) { // a project in a subfolder has no use for changes outside it
			paths = append(paths, path)
		}
	}
	return paths, nil
}
