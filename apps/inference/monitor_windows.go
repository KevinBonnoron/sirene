//go:build windows

package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32                    = windows.NewLazySystemDLL("kernel32.dll")
	procGetSystemTimes          = kernel32.NewProc("GetSystemTimes")
	procGlobalMemoryStatusEx    = kernel32.NewProc("GlobalMemoryStatusEx")
	procK32GetProcessMemoryInfo = kernel32.NewProc("K32GetProcessMemoryInfo")
)

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

type processMemoryCounters struct {
	Cb                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
}

func filetimeTicks(ft windows.Filetime) uint64 {
	return uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime)
}

// Kernel time from GetSystemTimes already includes idle time.
func cpuTimes() (idle, total uint64, ok bool) {
	var idleTime, kernelTime, userTime windows.Filetime
	r, _, _ := procGetSystemTimes.Call(uintptr(unsafe.Pointer(&idleTime)), uintptr(unsafe.Pointer(&kernelTime)), uintptr(unsafe.Pointer(&userTime)))
	if r == 0 {
		return 0, 0, false
	}
	return filetimeTicks(idleTime), filetimeTicks(kernelTime) + filetimeTicks(userTime), true
}

func platformUsage(path string) (rss, total, used, diskTotal uint64) {
	var memory memoryStatusEx
	memory.Length = uint32(unsafe.Sizeof(memory))
	if r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&memory))); r != 0 {
		total = memory.TotalPhys
	}
	var counters processMemoryCounters
	counters.Cb = uint32(unsafe.Sizeof(counters))
	if r, _, _ := procK32GetProcessMemoryInfo.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&counters)), uintptr(counters.Cb)); r != 0 {
		rss = uint64(counters.WorkingSetSize)
	}
	p, err := windows.UTF16PtrFromString(path)
	var free uint64
	if err == nil && windows.GetDiskFreeSpaceEx(p, nil, &diskTotal, &free) == nil {
		used = diskTotal - min(diskTotal, free)
	}
	return
}
