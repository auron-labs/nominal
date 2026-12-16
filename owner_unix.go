//go:build unix

package main

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// ownedByRoot reports whether root owns the file.
func ownedByRoot(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == 0
}

// localWritable reports whether this account can write path.
func localWritable(path string) bool { return unix.Access(path, unix.W_OK) == nil }
