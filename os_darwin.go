//go:build darwin

package main

import (
	"context"
	"os/exec"
	"strings"
)

// systemName is "macOS" and its version.
func systemName() string {
	out, err := exec.CommandContext(context.Background(), "sw_vers", "-productVersion").Output()
	if err != nil {
		return "macOS"
	}
	return "macOS " + strings.TrimSpace(string(out))
}

// readLocalLoad runs loadScript: macOS has no /proc.
func readLocalLoad(ctx context.Context) (reading, error) {
	out, err := runCmd(exec.CommandContext(ctx, "sh", "-c", loadScript))
	if err != nil {
		return reading{}, err
	}
	return parseReading(string(out))
}
