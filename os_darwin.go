//go:build darwin

package main

import (
	"os/exec"
	"strings"
)

// systemName is "macOS" and its version.
func systemName() string {
	out, err := exec.Command("sw_vers", "-productVersion").Output()
	if err != nil {
		return "macOS"
	}
	return "macOS " + strings.TrimSpace(string(out))
}
