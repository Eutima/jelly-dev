package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// micromambaVersion and gitBuilds pin the user-space install of git, for a machine where git is missing and the package manager is out
// of reach (no root rights). On Linux and macOS git comes from conda-forge through one micromamba binary; on Windows it is MinGit, the
// minimal git of Git for Windows. The checksums were taken from the files of these releases; raise version and checksums together.
const (
	micromambaVersion = "2.10.0-0"
	minGitVersion     = "2.56.1.2"
	minGitTag         = "v2.56.1.windows.2"
)

// gitBuild is a download of the user-space git install.
type gitBuild struct {
	url, sha256 string
}

// gitBuilds are the downloads by "<goos>/<goarch>". It is a variable so tests can pin a file they build.
var gitBuilds = map[string]gitBuild{
	"linux/amd64":   {"https://github.com/mamba-org/micromamba-releases/releases/download/" + micromambaVersion + "/micromamba-linux-64", "701f39c06f8e6a670a0e186c8479b9e5c0502a2f0cda6cef65d83bdd2875e8bd"},
	"linux/arm64":   {"https://github.com/mamba-org/micromamba-releases/releases/download/" + micromambaVersion + "/micromamba-linux-aarch64", "3bb56786e21b9b24024f599fe9185b4a59dc3f9f59937a42311ee583adbbb23c"},
	"darwin/amd64":  {"https://github.com/mamba-org/micromamba-releases/releases/download/" + micromambaVersion + "/micromamba-osx-64", "8421462a1ef1df9f7acd114f9e2a24c1332ce4f4e29f44465b4acb44e2755172"},
	"darwin/arm64":  {"https://github.com/mamba-org/micromamba-releases/releases/download/" + micromambaVersion + "/micromamba-osx-arm64", "c547639f5caf742236641c362746abb4a3505774753ecd08fe341643670c4c01"},
	"windows/amd64": {"https://github.com/git-for-windows/git/releases/download/" + minGitTag + "/MinGit-" + minGitVersion + "-64-bit.zip", "e9a9cad9be796c049d2bf709aadb728d85615011675b8e0c67548bda66f30d28"},
	"windows/arm64": {"https://github.com/git-for-windows/git/releases/download/" + minGitTag + "/MinGit-" + minGitVersion + "-arm64.zip", "84ae1d8b39131a6ad363004a3681cc9fa7490ce8eb82bc4f956fa047a2701caf"},
}

// gitDir is the folder the user-space git lives in.
func (e Env) gitDir() string { return filepath.Join(e.DataDir(), "jd", "runtimes", "git") }

// GitInstalled reports whether the command git can be found.
func (e Env) GitInstalled() bool {
	_, err := e.LookPath("git")
	return err == nil
}

// InstallGit installs git for the user, without root rights, into the data folder of jd and puts a launcher into ~/.local/bin. It does
// nothing when git is installed already.
func (e Env) InstallGit(ctx context.Context) error {
	if e.GitInstalled() {
		return nil
	}
	build, ok := gitBuilds[e.GOOS+"/"+runtime.GOARCH]
	if !ok {
		return fmt.Errorf("git cannot be installed for %s/%s by jd: install it with your package manager", e.GOOS, runtime.GOARCH)
	}
	holder, err := os.CreateTemp("", "jd-git-*") // a name of its own: another window may install at the same time
	if err != nil {
		return err
	}
	download := holder.Name()
	holder.Close()
	defer os.Remove(download)
	if err := e.Fetch(ctx, build.url, download); err != nil {
		return fmt.Errorf("download git: %w", err)
	}
	if err := verifySHA256(download, build.sha256); err != nil {
		return fmt.Errorf("git download: %w", err)
	}
	target := e.gitDir()
	if err := os.RemoveAll(target); err != nil {
		return err
	}
	if e.GOOS == "windows" {
		return e.installMinGit(download, target)
	}
	return e.installCondaGit(ctx, download, target)
}

// installCondaGit makes a conda environment with git from conda-forge (micromamba is the downloaded file).
func (e Env) installCondaGit(ctx context.Context, micromamba, target string) error {
	if err := os.Chmod(micromamba, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	root := filepath.Join(filepath.Dir(target), "micromamba") // its package cache
	if err := e.Run(ctx, []string{"MAMBA_ROOT_PREFIX=" + root}, micromamba, "create", "-y", "-q", "-r", root, "-p", target,
		"-c", "conda-forge", "--override-channels", "git"); err != nil {
		return fmt.Errorf("install git with micromamba: %w", err)
	}
	_ = os.RemoveAll(root) // the packages are in the environment now
	gitBinary := filepath.Join(target, "bin", "git")
	if _, err := os.Stat(gitBinary); err != nil {
		return fmt.Errorf("git was not installed: %w", err)
	}
	// a script instead of a link: git finds its helper programs from the path it was started by
	return e.writeLauncher("git", "#!/bin/sh\nexec '"+gitBinary+"' \"$@\"\n", "")
}

// installMinGit unpacks MinGit.
func (e Env) installMinGit(archive, target string) error {
	if err := os.MkdirAll(target, 0o755); err != nil {
		return err
	}
	if err := extractZip(archive, target); err != nil {
		return fmt.Errorf("unpack git: %w", err)
	}
	gitExe := filepath.Join(target, "cmd", "git.exe")
	if _, err := os.Stat(gitExe); err != nil {
		return fmt.Errorf("git was not installed: %w", err)
	}
	return e.writeLauncher("git", "", "@echo off\r\n\""+gitExe+"\" %*\r\n")
}
