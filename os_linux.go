//go:build linux

package main

import (
	"os"
	"strings"
)

// systemName is the distribution and its version, such as "Ubuntu 24.04".
func systemName() string {
	data, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return "Linux"
	}
	var name, version string
	for _, line := range strings.Split(string(data), "\n") {
		key, value, ok := strings.Cut(line, "=")
		value = strings.Trim(value, `"'`)
		switch {
		case !ok:
		case key == "NAME":
			name = value
		case key == "VERSION_ID":
			version = value
		}
	}
	if name == "" {
		return "Linux"
	}
	return strings.TrimSpace(name + " " + version)
}
