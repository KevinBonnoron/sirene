package main

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"syscall"
)

func cpuTimes() (idle, total uint64, ok bool) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	if !scanner.Scan() {
		return 0, 0, false
	}
	fields := strings.Fields(scanner.Text())
	if len(fields) < 2 {
		return 0, 0, false
	}
	for i, s := range fields[1:] {
		n, _ := strconv.ParseUint(s, 10, 64)
		if i < 8 {
			total += n
		}
		if i == 3 || i == 4 {
			idle += n
		}
	}
	return idle, total, true
}

func platformUsage(path string) (rss, total, used, diskTotal uint64) {
	var info syscall.Sysinfo_t
	if syscall.Sysinfo(&info) == nil {
		total = info.Totalram * uint64(info.Unit)
	}
	if b, err := os.ReadFile("/proc/self/statm"); err == nil {
		fields := strings.Fields(string(b))
		if len(fields) > 1 {
			pages, _ := strconv.ParseUint(fields[1], 10, 64)
			rss = pages * uint64(os.Getpagesize())
		}
	}
	var disk syscall.Statfs_t
	if err := syscall.Statfs(path, &disk); err != nil {
		_ = syscall.Statfs("/", &disk)
	}
	diskTotal = disk.Blocks * uint64(disk.Bsize)
	used = (disk.Blocks - disk.Bfree) * uint64(disk.Bsize)
	return
}
