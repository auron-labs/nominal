package main

import "os"

// ownedByRoot is false on Windows, which has no root.
func ownedByRoot(os.FileInfo) bool { return false }

// localWritable reports whether path is not read-only.
func localWritable(path string) bool {
	info, err := os.Stat(path)
	return err != nil || info.Mode().Perm()&0o200 != 0
}
