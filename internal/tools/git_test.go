package tools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// gitEnv is an Env on a temporary home where git is missing until the fake micromamba "installs" it.
func gitEnv(t *testing.T, fetched []byte) (Env, *[]string) {
	t.Helper()
	home := t.TempDir()
	var ran []string
	env := Env{
		Home: home, GOOS: "linux", Getenv: func(string) string { return "" },
		LookPath: func(name string) (string, error) {
			if name == "git" {
				if _, err := os.Stat(filepath.Join(home, ".local", "bin", "git")); err == nil {
					return "git", nil
				}
			}
			return "", exec.ErrNotFound
		},
		Fetch: func(_ context.Context, _, dest string) error { return os.WriteFile(dest, fetched, 0o600) },
		Run: func(_ context.Context, _ []string, name string, args ...string) error {
			ran = append(ran, name)
			for i, arg := range args {
				if arg == "-p" { // the fake creates the environment with a git program in it
					bin := filepath.Join(args[i+1], "bin")
					if err := os.MkdirAll(bin, 0o755); err != nil {
						return err
					}
					return os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\n"), 0o755)
				}
			}
			return errors.New("no prefix")
		},
	}
	return env, &ran
}

func pinGit(t *testing.T, content []byte) {
	t.Helper()
	key := "linux/" + runtime.GOARCH
	before, had := gitBuilds[key]
	sum := sha256.Sum256(content)
	gitBuilds[key] = gitBuild{url: "https://example.invalid/micromamba", sha256: hex.EncodeToString(sum[:])}
	t.Cleanup(func() {
		if had {
			gitBuilds[key] = before
		} else {
			delete(gitBuilds, key)
		}
	})
}

func TestInstallGit_WritesLauncher_WhenGitIsMissing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the launcher is a shell script here")
	}
	content := []byte("micromamba")
	pinGit(t, content)
	env, ran := gitEnv(t, content)
	if err := env.InstallGit(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(*ran) != 1 || !env.GitInstalled() {
		t.Fatalf("ran %v, installed %v", *ran, env.GitInstalled())
	}
	script, err := os.ReadFile(filepath.Join(env.BinDir(), "git"))
	if err != nil || len(script) == 0 {
		t.Fatalf("launcher: %q %v", script, err)
	}
}

func TestInstallGit_Refuses_WhenChecksumDiffers(t *testing.T) {
	pinGit(t, []byte("the pinned file"))
	env, ran := gitEnv(t, []byte("something else"))
	if err := env.InstallGit(context.Background()); err == nil || len(*ran) != 0 {
		t.Fatalf("a download that differs must not run: err=%v ran=%v", err, *ran)
	}
}

func TestInstallGit_DoesNothing_WhenGitIsInstalled(t *testing.T) {
	env, ran := gitEnv(t, nil)
	env.LookPath = func(string) (string, error) { return "/usr/bin/git", nil }
	if err := env.InstallGit(context.Background()); err != nil || len(*ran) != 0 {
		t.Fatalf("err=%v ran=%v", err, *ran)
	}
}
