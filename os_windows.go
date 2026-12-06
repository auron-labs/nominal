//go:build windows

package main

import (
	"context"
	"fmt"
	"runtime"
	"strconv"
	"time"
	"unsafe"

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

var (
	kernel32           = windows.NewLazySystemDLL("kernel32.dll")
	procGetSystemTimes = kernel32.NewProc("GetSystemTimes")
	procGlobalMemoryEx = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetTickCount64 = kernel32.NewProc("GetTickCount64")
)

// memoryStatusEx is MEMORYSTATUSEX.
type memoryStatusEx struct {
	length, memoryLoad                               uint32
	totalPhys, availPhys, totalPage, availPage       uint64
	totalVirtual, availVirtual, availExtendedVirtual uint64
}

func ticks(t windows.Filetime) uint64 { return uint64(t.HighDateTime)<<32 | uint64(t.LowDateTime) }

// readLocalLoad reads the CPU times, memory and uptime from kernel32. The
// kernel time it reports includes the idle time.
func readLocalLoad(context.Context) (reading, error) {
	var idle, kernel, user windows.Filetime
	if r, _, err := procGetSystemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user))); r == 0 { //nolint:gosec // kernel32 takes pointers
		return reading{}, fmt.Errorf("GetSystemTimes: %w", err)
	}
	mem := memoryStatusEx{length: uint32(unsafe.Sizeof(memoryStatusEx{}))}
	if r, _, err := procGlobalMemoryEx.Call(uintptr(unsafe.Pointer(&mem))); r == 0 { //nolint:gosec // kernel32 takes pointers
		return reading{}, fmt.Errorf("GlobalMemoryStatusEx: %w", err)
	}
	up, _, _ := procGetTickCount64.Call()
	total := ticks(kernel) + ticks(user)
	return reading{
		total: total, busy: total - ticks(idle),
		cores:   runtime.NumCPU(),
		memUsed: mem.totalPhys - mem.availPhys, memTotal: mem.totalPhys,
		uptime: time.Duration(up) * time.Millisecond, //nolint:gosec // milliseconds since boot fit an int64
	}, nil
}
