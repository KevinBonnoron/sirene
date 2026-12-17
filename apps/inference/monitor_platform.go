package main

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func commandOutput(name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func platformCPU() float64 {
	if runtime.GOOS == "darwin" {
		return parseDarwinCPU(commandOutput("top", "-l", "2", "-n", "0", "-stats", "cpu"))
	}
	return 0
}

func parseDarwinCPU(output string) float64 {
	lines := strings.Split(output, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		fields := strings.Fields(lines[i])
		if len(fields) < 2 || fields[0] != "CPU" || fields[1] != "usage:" {
			continue
		}
		for j := len(fields) - 1; j > 0; j-- {
			if fields[j] == "idle" {
				idle, err := strconv.ParseFloat(strings.TrimSuffix(fields[j-1], "%"), 64)
				if err == nil {
					return 100 - idle
				}
			}
		}
	}
	return 0
}

func portableUsage(path string) (rss, total, used, diskTotal uint64) {
	if runtime.GOOS == "darwin" {
		rss, _ = strconv.ParseUint(commandOutput("ps", "-o", "rss=", "-p", strconv.Itoa(os.Getpid())), 10, 64)
		rss *= 1024
		total, _ = strconv.ParseUint(commandOutput("sysctl", "-n", "hw.memsize"), 10, 64)
		lines := strings.Split(commandOutput("df", "-Pk", path), "\n")
		if len(lines) > 1 {
			fields := strings.Fields(lines[len(lines)-1])
			if len(fields) >= 3 {
				diskTotal, _ = strconv.ParseUint(fields[1], 10, 64)
				used, _ = strconv.ParseUint(fields[2], 10, 64)
				diskTotal *= 1024
				used *= 1024
			}
		}
	}
	return
}
