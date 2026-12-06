//go:build !linux && !darwin && !windows

package main

import (
	"context"
	"errors"
	"runtime"
)

func systemName() string { return runtime.GOOS }

func readLocalLoad(context.Context) (reading, error) { return reading{}, errLoadUnsupported }

var errLoadUnsupported = errors.New("load is not read on this system")
