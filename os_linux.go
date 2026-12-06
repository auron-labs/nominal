//go:build linux

package main

import (
	"context"
	"fmt"
	"os"
	"runtime"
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

// readLocalLoad reads /proc in the shape loadScript prints it.
func readLocalLoad(context.Context) (reading, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "cores %d\n", runtime.NumCPU())
	for _, name := range []string{"stat", "meminfo"} {
		data, err := os.ReadFile("/proc/" + name) //nolint:gosec // fixed names
		if err != nil {
			return reading{}, fmt.Errorf("read /proc/%s: %w", name, err)
		}
		b.Write(data)
	}
	for _, name := range []string{"loadavg", "uptime"} {
		data, err := os.ReadFile("/proc/" + name) //nolint:gosec // fixed names
		if err != nil {
			return reading{}, fmt.Errorf("read /proc/%s: %w", name, err)
		}
		fmt.Fprintf(&b, "%s %s", name, data)
	}
	return parseReading(b.String())
}
