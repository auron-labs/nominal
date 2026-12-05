//go:build windows

package main

import (
	"strconv"
	"syscall"
	"unsafe"
)

// systemName is "Windows" and its major version, from RtlGetVersion, which
// unlike GetVersionEx does not report the version a manifest asks for.
func systemName() string {
	info := struct {
		size                   uint32
		major, minor, build    uint32
		platform               uint32
		servicePack            [128]uint16
		spMajor, spMinor, mask uint16
		productType, reserved  byte
	}{}
	info.size = uint32(unsafe.Sizeof(info))
	proc := syscall.NewLazyDLL("ntdll.dll").NewProc("RtlGetVersion")
	if status, _, _ := proc.Call(uintptr(unsafe.Pointer(&info))); status != 0 {
		return "Windows"
	}
	if info.major == 10 && info.build >= 22000 {
		return "Windows 11"
	}
	return "Windows " + strconv.FormatUint(uint64(info.major), 10)
}
