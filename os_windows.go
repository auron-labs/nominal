//go:build windows

package main

import (
	"strconv"

	"golang.org/x/sys/windows"
)

// systemName is "Windows" and its major version, from RtlGetVersion, which
// unlike GetVersionEx does not report the version a manifest asks for.
func systemName() string {
	info := windows.RtlGetVersion()
	if info.MajorVersion == 10 && info.BuildNumber >= 22000 {
		return "Windows 11"
	}
	return "Windows " + strconv.FormatUint(uint64(info.MajorVersion), 10)
}
