//go:build !linux && !darwin && !windows

package main

import "runtime"

func systemName() string { return runtime.GOOS }
