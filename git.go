package main

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
)

// gitCountFiles is how many untracked files have their lines counted.
const gitCountFiles = 50

// gitChanges is the uncommitted work of the repository a folder is in.
type gitChanges struct {
	// top is the repository's folder, branch its branch ("" when detached)
	// and ahead how many commits it has that its upstream hasn't.
	top    string
	branch string
	ahead  int
	files  []gitFile
}

// gitFile is a changed file, by its path in the repository.
type gitFile struct {
	path string
	// status is M (modified), A (added), D (deleted), R (renamed), U
	// (untracked) or ! (conflicted).
	status byte
	// added and deleted count its lines, unless binary.
	added, deleted int
	binary         bool
}

func (g gitChanges) totals() (added, deleted int) {
	for _, f := range g.files {
		added += f.added
		deleted += f.deleted
	}
	return added, deleted
}

// notRepo reports whether err only says that git, or a repository, isn't
// there, which hides the changes rather than failing.
func notRepo(err error) bool {
	var he *herdrError
	return errors.Is(err, errHerdrMissing) || errors.As(err, &he)
}

// readGit reads the changes of the repository dir is in, and false when it is
// in none.
func readGit(ctx context.Context, run toolRunner, dir string) (gitChanges, bool, error) {
	out, err := run(ctx, dir, "git", "rev-parse", "--show-toplevel")
	if err != nil {
		if notRepo(err) {
			err = nil
		}
		return gitChanges{}, false, err
	}
	g := gitChanges{top: strings.TrimSpace(string(out))}
	out, err = run(ctx, g.top, "git", "status", "--porcelain=v2", "--branch", "-z", "--untracked-files=all")
	if err != nil {
		return gitChanges{}, false, err
	}
	g.parseStatus(string(out))
	// A repository without a commit has no HEAD to compare with: its files
	// show without their counts.
	if out, err := run(ctx, g.top, "git", "diff", "HEAD", "--numstat", "-z"); err == nil {
		g.parseNumstat(string(out))
	}
	var untracked []string
	for _, f := range g.files {
		if f.status == 'U' && len(untracked) < gitCountFiles {
			untracked = append(untracked, f.path)
		}
	}
	if len(untracked) > 0 {
		// Not worth failing for, and git exits 1 when every file is empty or
		// binary.
		out, _ := run(ctx, g.top, append([]string{"git", "grep", "--no-index", "-I", "-c", "-e", "", "--"}, untracked...)...)
		g.parseLineCounts(string(out))
	}
	return g, true, nil
}

// parseStatus reads git status --porcelain=v2 --branch -z.
func (g *gitChanges) parseStatus(out string) {
	entries := strings.Split(out, "\x00")
	for i := 0; i < len(entries); i++ {
		e := entries[i]
		switch {
		case strings.HasPrefix(e, "# branch.head "):
			if head := strings.TrimPrefix(e, "# branch.head "); head != "(detached)" {
				g.branch = head
			}
		case strings.HasPrefix(e, "# branch.ab "):
			if f := strings.Fields(e); len(f) == 4 {
				g.ahead, _ = strconv.Atoi(strings.TrimPrefix(f[2], "+"))
			}
		case strings.HasPrefix(e, "1 "), strings.HasPrefix(e, "2 "):
			fields := 9
			if e[0] == '2' {
				fields = 10
				i++ // the path it was renamed from
			}
			f := strings.SplitN(e, " ", fields)
			if len(f) == fields {
				g.files = append(g.files, gitFile{path: f[fields-1], status: changeLetter(f[1])})
			}
		case strings.HasPrefix(e, "u "):
			if f := strings.SplitN(e, " ", 11); len(f) == 11 {
				g.files = append(g.files, gitFile{path: f[10], status: '!'})
			}
		case strings.HasPrefix(e, "? "):
			g.files = append(g.files, gitFile{path: e[2:], status: 'U'})
		}
	}
}

// changeLetter is the change of an XY status: the work tree's, else the
// index's.
func changeLetter(xy string) byte {
	c := xy[1]
	if c == '.' {
		c = xy[0]
	}
	switch c {
	case 'A', 'D', 'R':
		return c
	case 'C':
		return 'A'
	}
	return 'M'
}

// parseNumstat reads git diff --numstat -z.
func (g *gitChanges) parseNumstat(out string) {
	entries := strings.Split(out, "\x00")
	for i := 0; i < len(entries); i++ {
		f := strings.SplitN(entries[i], "\t", 3)
		if len(f) != 3 {
			continue
		}
		p := f[2]
		if p == "" && i+2 < len(entries) { // a rename: from, then to
			p = entries[i+2]
			i += 2
		}
		j := slices.IndexFunc(g.files, func(gf gitFile) bool { return gf.path == p })
		if j < 0 {
			continue
		}
		if f[0] == "-" {
			g.files[j].binary = true
			continue
		}
		g.files[j].added, _ = strconv.Atoi(f[0])
		g.files[j].deleted, _ = strconv.Atoi(f[1])
	}
}

// parseLineCounts reads git grep -c, path:count lines, as untracked files'
// added lines.
func (g *gitChanges) parseLineCounts(out string) {
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\n")
		i := strings.LastIndexByte(line, ':')
		if i < 0 {
			continue
		}
		n, err := strconv.Atoi(line[i+1:])
		if j := slices.IndexFunc(g.files, func(gf gitFile) bool { return gf.path == line[:i] }); err == nil && j >= 0 {
			g.files[j].added = n
		}
	}
}

// diffLine is a line of a file's diff.
type diffLine struct {
	// kind is '+', '-', ' ' or '@' for a hunk's header.
	kind byte
	text string
	// line is its line in the new file, 0 for a removed line.
	line int
}

// readDiff reads f's changes in the repository at top: its diff with HEAD,
// or for an untracked file all its lines.
func readDiff(ctx context.Context, run toolRunner, top string, f gitFile) ([]diffLine, error) {
	if f.status == 'U' {
		// git exits 1 for an empty or binary file, which has no lines to show.
		out, _ := run(ctx, top, "git", "grep", "--no-index", "-I", "-h", "-e", "", "--", f.path)
		var lines []diffLine
		for line := range strings.Lines(string(out)) {
			lines = append(lines, diffLine{kind: '+', text: strings.TrimRight(line, "\n"), line: len(lines) + 1})
		}
		return lines, nil
	}
	out, err := run(ctx, top, "git", "diff", "HEAD", "--no-color", "--no-ext-diff", "--", f.path)
	if err != nil {
		return nil, err
	}
	return parseDiff(string(out)), nil
}

// parseDiff reads a unified diff, leaving out its file headers.
func parseDiff(out string) []diffLine {
	var lines []diffLine
	next := 0
	inHunk := false
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\n")
		switch {
		case strings.HasPrefix(line, "@@"):
			inHunk = true
			// @@ -a,b +c,d @@
			if _, after, ok := strings.Cut(line, " +"); ok {
				start, _, _ := strings.Cut(after, ",")
				start, _, _ = strings.Cut(start, " ")
				next, _ = strconv.Atoi(start)
			}
			lines = append(lines, diffLine{kind: '@', text: line})
		case !inHunk || line == "" || line[0] == '\\':
		case line[0] == '+':
			lines = append(lines, diffLine{kind: '+', text: line[1:], line: next})
			next++
		case line[0] == '-':
			lines = append(lines, diffLine{kind: '-', text: line[1:]})
		case line[0] == ' ':
			lines = append(lines, diffLine{kind: ' ', text: line[1:], line: next})
			next++
		}
	}
	return lines
}
