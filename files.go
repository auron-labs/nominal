package main

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pkg/sftp"
)

// fileEntry is a row of the files panel.
type fileEntry struct {
	Name string
	Dir  bool
}

// fileSource lists the directories of a session's machine: this computer's
// for a local shell, the remote's over SFTP for an SSH session.
type fileSource interface {
	list(dir string) ([]fileEntry, error)
	home() (string, error)
	join(dir, name string) string
	parent(dir string) string
}

type localFiles struct{}

func (localFiles) list(dir string) ([]fileEntry, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", dir, err)
	}
	return sortEntries(entries, func(e fs.DirEntry) fileEntry {
		isDir := e.IsDir()
		if e.Type()&fs.ModeSymlink != 0 {
			if info, err := os.Stat(filepath.Join(dir, e.Name())); err == nil {
				isDir = info.IsDir()
			}
		}
		return fileEntry{Name: e.Name(), Dir: isDir}
	}), nil
}

func (localFiles) home() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("find home directory: %w", err)
	}
	return home, nil
}

func (localFiles) join(dir, name string) string { return filepath.Join(dir, name) }
func (localFiles) parent(dir string) string     { return filepath.Dir(dir) }

type remoteFiles struct{ client *sftp.Client }

func (r remoteFiles) list(dir string) ([]fileEntry, error) {
	infos, err := r.client.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", dir, err)
	}
	return sortEntries(infos, func(info os.FileInfo) fileEntry {
		isDir := info.IsDir()
		if info.Mode()&fs.ModeSymlink != 0 {
			if target, err := r.client.Stat(path.Join(dir, info.Name())); err == nil {
				isDir = target.IsDir()
			}
		}
		return fileEntry{Name: info.Name(), Dir: isDir}
	}), nil
}

func (r remoteFiles) home() (string, error) {
	dir, err := r.client.Getwd()
	if err != nil {
		return "", fmt.Errorf("find home directory: %w", err)
	}
	return dir, nil
}

func (remoteFiles) join(dir, name string) string { return path.Join(dir, name) }
func (remoteFiles) parent(dir string) string     { return path.Dir(dir) }

// sortEntries lists folders before files, each by name.
func sortEntries[T any](items []T, entry func(T) fileEntry) []fileEntry {
	out := make([]fileEntry, 0, len(items))
	for _, it := range items {
		out = append(out, entry(it))
	}
	slices.SortFunc(out, func(a, b fileEntry) int {
		if a.Dir != b.Dir {
			if a.Dir {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out
}

// shellQuote quotes a path for a POSIX shell, or with double quotes for
// Windows shells.
func shellQuote(p string, windows bool) string {
	if windows {
		return `"` + p + `"`
	}
	if p != "" && strings.IndexFunc(p, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("/._-+:@~", r)
	}) < 0 {
		return p
	}
	return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
}
