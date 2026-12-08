package source

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
)

// HeadText returns the text a file has in the last commit. found is false when HEAD does not hold the file (a new file, an
// ignored file, or a repository without commits). A binary or too large file is an error.
func HeadText(ctx context.Context, path string) (text string, found bool, err error) {
	dir, name := filepath.Split(path)
	listed, err := runGit(ctx, dir, MaxTextBytes, "ls-tree", "-z", "--name-only", "HEAD", "--", name)
	if err != nil || len(listed) == 0 {
		return "", false, nil // no HEAD or no such entry: there is nothing to compare with
	}
	data, err := runGit(ctx, dir, MaxTextBytes+1, "cat-file", "blob", "HEAD:./"+name)
	if err != nil {
		return "", false, fmt.Errorf("read %s from HEAD: %w", name, err)
	}
	text, err = checkText(name, data)
	return text, err == nil, err
}

// ChangedPaths returns the absolute paths of the files of the repository around dir that differ from HEAD (modified, added,
// renamed, untracked), and the repository root. Deleted files are not listed: there is nothing to open. A directory outside
// a repository is an error.
func ChangedPaths(dir string) (paths []string, root string, err error) {
	changes, err := OpenGit(dir, GitSpec{})
	if err != nil {
		return nil, "", err
	}
	files, err := changes.List()
	if err != nil {
		return nil, "", err
	}
	for _, file := range files {
		if file.Status == StatusDeleted {
			continue
		}
		paths = append(paths, filepath.Join(changes.root, filepath.FromSlash(strings.TrimSpace(file.Path))))
	}
	return paths, changes.root, nil
}
