package main

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	"golang.org/x/crypto/ssh"
)

// toolRunner runs argv in dir at a place and returns its stdout. dir may be
// "~" or start with "~/", the home folder there, and "" is the home folder. A
// program that isn't installed there is errHerdrMissing.
type toolRunner func(ctx context.Context, dir string, argv ...string) ([]byte, error)

// toolScript runs "$@" in the folder $1, with the PATH programScript has.
const toolScript = programPath + `d=$1; shift
case $d in ""|"~") d=$HOME;; "~/"*) d=$HOME/${d#"~/"};; esac
cd "$d" || exit 1
exec "$@"`

// toolsAt is how programs run at pl now: over a remote's live connection,
// which it never opens, and false while there is none. It runs on the main
// thread.
func (a *app) toolsAt(pl place) (toolRunner, bool) {
	run, ok := a.runnerAt(pl)
	if !ok {
		return nil, false
	}
	return func(ctx context.Context, dir string, argv ...string) ([]byte, error) {
		done := step(ctx, commandName(argv[0], argv[1:]))
		out, err := run(ctx, dir, argv...)
		done(err)
		return out, err
	}, true
}

func (a *app) runnerAt(pl place) (toolRunner, bool) {
	if a.tools != nil {
		return a.tools(pl)
	}
	switch pl.kind {
	case placeRemote:
		client, ok := a.loadSource(pl)
		if !ok {
			return nil, false
		}
		return clientTools(client), true
	case placeWSL:
		if _, ok := a.loadSource(pl); !ok {
			return nil, false
		}
		return wslTools(pl.distro), true
	case placeLocal:
	}
	return runLocalTool, true
}

func runLocalTool(ctx context.Context, dir string, argv ...string) ([]byte, error) {
	path, err := findProgram(argv[0])
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, path, argv[1:]...) //nolint:gosec // the user's own programs
	cmd.Dir = resolveHerdrFolder(dir, localHome())
	hideConsole(cmd)
	return runCmd(cmd)
}

func wslTools(distro string) toolRunner {
	return func(ctx context.Context, dir string, argv ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "wsl.exe", append([]string{"-d", distro, "--", "sh", "-c", toolScript, "sh", dir}, argv...)...) //nolint:gosec // the user's own distribution
		hideConsole(cmd)
		return runCmd(cmd)
	}
}

// clientTools runs programs over a connection a session of the remote holds.
// The command line goes through sh as the remote's own shell may not be POSIX.
func clientTools(client *ssh.Client) toolRunner {
	return func(ctx context.Context, dir string, argv ...string) ([]byte, error) {
		s, err := client.NewSession()
		if err != nil {
			return nil, fmt.Errorf("open session: %w", err)
		}
		defer func() { _ = s.Close() }()
		words := []string{"sh", "-c", posixQuote(toolScript), "sh", posixQuote(dir)}
		for _, w := range argv {
			words = append(words, posixQuote(w))
		}
		return runSession(ctx, s, strings.Join(words, " "))
	}
}
