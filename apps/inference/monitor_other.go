//go:build !linux && !windows

package main

func platformUsage(path string) (uint64, uint64, uint64, uint64) { return portableUsage(path) }

func cpuTimes() (idle, total uint64, ok bool) { return 0, 0, false }
