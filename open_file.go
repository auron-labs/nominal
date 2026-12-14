package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/auron-labs/mygo"
)

// What the Open files with preference stores; any other value is an editor's
// key, and "" follows the first editor found.
const (
	openSystem = "system"
	openCustom = "custom"
)

// editor is a program that opens a file at a line, found on this computer.
type editor struct {
	key, name string
	// program is the editor's executable, args its arguments with the
	// {file}, {line} and {column} placeholders.
	program string
	args    []string
}

var knownEditors = []editor{
	{key: "code", name: "VS Code", program: "code", args: []string{"--goto", "{file}:{line}:{column}"}},
	{key: "cursor", name: "Cursor", program: "cursor", args: []string{"--goto", "{file}:{line}:{column}"}},
	{key: "zed", name: "Zed", program: "zed", args: []string{"{file}:{line}:{column}"}},
	{key: "subl", name: "Sublime Text", program: "subl", args: []string{"{file}:{line}:{column}"}},
}

// detectEditors lists the known editors installed here. It looks on the disk,
// so it runs off the main thread.
func detectEditors() []editor {
	var found []editor
	for _, e := range knownEditors {
		if p, err := findProgram(e.program); err == nil {
			e.program = p
			found = append(found, e)
		}
	}
	return found
}

// fileTarget is a file a terminal link names, and the place in it, 0 when the
// link has none.
type fileTarget struct {
	path      string
	line, col int
}

var (
	// urlScheme starts what the system opens, not a file path.
	urlScheme = regexp.MustCompile(`^(?:[A-Za-z][A-Za-z0-9+.-]+://|mailto:)`)
	// linkPlace is the :line:col a terminal normalises a path's place to.
	linkPlace = regexp.MustCompile(`:(\d+)(?::(\d+))?$`)
)

// resolveLink is the file a path printed in a terminal of pl names: relative
// to dir, with ~ as home, and for a WSL distribution as the Windows path that
// reaches it. home and dir are paths of pl's own system.
func resolveLink(link, dir, home string, pl place) fileTarget {
	t := fileTarget{path: link}
	if m := linkPlace.FindStringSubmatch(link); m != nil {
		t.path = strings.TrimSuffix(link, m[0])
		t.line, _ = strconv.Atoi(m[1])
		t.col, _ = strconv.Atoi(m[2])
	}
	join, isAbs := filepath.Join, filepath.IsAbs
	if pl.kind == placeWSL {
		join, isAbs = path.Join, path.IsAbs
	}
	expand := func(p string) string {
		if rest, ok := strings.CutPrefix(p, "~"); ok && (rest == "" || rest[0] == '/' || rest[0] == '\\') {
			return join(home, rest)
		}
		return p
	}
	t.path = expand(t.path)
	if !isAbs(t.path) {
		if dir == "" {
			dir = "~"
		}
		t.path = join(expand(dir), t.path)
	}
	if pl.kind == placeWSL {
		t.path = `\\wsl.localhost\` + pl.distro + strings.ReplaceAll(t.path, "/", `\`)
	}
	return t
}

// splitCommand splits a command line into its words. A word may be quoted
// with ' or " to hold spaces; there is no other escaping, as backslashes are
// Windows paths.
func splitCommand(s string) []string {
	var (
		words  []string
		word   strings.Builder
		quote  rune
		inWord bool
	)
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, inWord = r, true
		case unicode.IsSpace(r):
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
		default:
			word.WriteRune(r)
			inWord = true
		}
	}
	if inWord {
		words = append(words, word.String())
	}
	return words
}

// expandCommand is the command that opens t: words with {file}, {line} and
// {column} replaced, the line and column being 1 when the link has none.
func expandCommand(words []string, t fileTarget) ([]string, error) {
	if len(words) == 0 {
		return nil, errors.New("the command to open files is empty")
	}
	line, col := max(t.line, 1), max(t.col, 1)
	r := strings.NewReplacer("{file}", t.path, "{line}", strconv.Itoa(line), "{column}", strconv.Itoa(col))
	argv := make([]string, len(words))
	for i, w := range words {
		argv[i] = r.Replace(w)
	}
	return argv, nil
}

// openWith is the command's words that open files, or system when the
// system's default app does. It follows the first editor found when the
// preference is unset.
func (a *app) openWith(prefs preferences) (words []string, system bool) {
	switch with := a.openWithChoice(prefs); with {
	case openSystem:
		return nil, true
	case openCustom:
		return splitCommand(prefs.OpenCommand), false
	default:
		for _, e := range a.editors {
			if e.key == with {
				return append([]string{e.program}, e.args...), false
			}
		}
		return nil, true
	}
}

// openWithChoice is the preference's value, or what it follows when unset.
func (a *app) openWithChoice(prefs preferences) string {
	switch {
	case prefs.OpenWith != "":
		return prefs.OpenWith
	case len(a.editors) > 0:
		return a.editors[0].key
	}
	return openSystem
}

// openLink handles a Ctrl+click on a link in p's terminal. It leaves URLs to
// the system, and paths of a remote, which this computer doesn't have. Any
// other path opens in the background, and it reports whether it took it.
func (a *app) openLink(p *pane, link string) bool {
	if urlScheme.MatchString(link) || p.remote() != nil {
		return false
	}
	pl, dir := p.session.place, p.dirNow()
	words, system := a.openWith(a.prefs.Get())
	a.background("open link", func(ctx context.Context) error {
		home, err := linkHome(ctx, pl, link, dir)
		if err != nil {
			return err
		}
		t := resolveLink(link, dir, home, pl)
		if _, err := os.Stat(t.path); err != nil {
			return fmt.Errorf("open %s: %w", t.path, err)
		}
		var argv []string
		if !system {
			if argv, err = expandCommand(words, t); err != nil {
				return fmt.Errorf("open %s: %w", t.path, err)
			}
		}
		if err := a.launchFile(argv, t.path); err != nil {
			return fmt.Errorf("open %s: %w", t.path, err)
		}
		return nil
	}, a.report)
	return true
}

// linkHome is the home folder of pl's system that resolving link in dir needs,
// or "" when neither names it. An unknown dir is the home folder.
func linkHome(ctx context.Context, pl place, link, dir string) (string, error) {
	if !strings.HasPrefix(link, "~") && dir != "" && !strings.HasPrefix(dir, "~") {
		return "", nil
	}
	if pl.kind != placeWSL {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("find the home folder: %w", err)
		}
		return home, nil
	}
	cmd := exec.CommandContext(ctx, "wsl.exe", "-d", pl.distro, "--", "sh", "-c", "echo $HOME") //nolint:gosec // the distribution is one of the installed ones
	hideConsole(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("find the home folder in %s: %w", pl.distro, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// launchFile opens path with argv, or with the system's default app when argv
// is nil. The editor outlives this process. Tests replace it.
func launchFile(argv []string, path string) error {
	if argv == nil {
		if err := mygo.Shell.OpenPath(path); err != nil {
			return fmt.Errorf("open with the system: %w", err)
		}
		return nil
	}
	// Not bound to a context: the editor must outlive the call and the app.
	cmd := exec.Command(argv[0], argv[1:]...) //nolint:gosec,noctx // the user's own editor command
	detachProcess(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", argv[0], err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
