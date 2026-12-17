package main

import (
	"encoding/json"
	"log"
	"math"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func probedMonitor(t *testing.T, usage func(string) (uint64, uint64, uint64, uint64), gpus func() []gpuStat) *monitor {
	t.Helper()
	m := newMonitor(config{}, NewGeneration(t.TempDir(), t.TempDir(), "cpu"))
	m.usage, m.gpus = usage, gpus
	return m
}

func TestStatsReuseSampledHostMetrics(t *testing.T) {
	var usageCalls, gpuCalls atomic.Int32
	m := probedMonitor(t, func(string) (uint64, uint64, uint64, uint64) {
		usageCalls.Add(1)
		return 1, 2, 3, 4
	}, func() []gpuStat {
		gpuCalls.Add(1)
		return []gpuStat{{Name: "gpu", MemoryTotal: 8 << 30}}
	})
	if m.gpuMemory() != 0 {
		t.Fatal("gpu memory reported before the first sample")
	}
	m.record()
	for range 20 {
		rec := httptest.NewRecorder()
		m.stats(rec, httptest.NewRequest("GET", "/stats", nil))
		var s struct {
			Memory struct{ Used, Total uint64 }
			Disk   struct{ Used, Total uint64 }
			GPUs   []gpuStat
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
			t.Fatal(err)
		}
		if s.Memory.Used != 1 || s.Memory.Total != 2 || s.Disk.Used != 3 || s.Disk.Total != 4 || len(s.GPUs) != 1 {
			t.Fatalf("stats: %+v", s)
		}
	}
	if usageCalls.Load() != 1 || gpuCalls.Load() != 1 || m.gpuMemory() != 8<<30 {
		t.Fatalf("probes: usage=%d gpu=%d memory=%d", usageCalls.Load(), gpuCalls.Load(), m.gpuMemory())
	}
}

func TestSnapshotDoesNotWaitForProbes(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	m := probedMonitor(t, func(string) (uint64, uint64, uint64, uint64) {
		close(entered)
		<-release
		return 0, 0, 0, 0
	}, func() []gpuStat { return nil })
	recorded := make(chan struct{})
	go func() { m.record(); close(recorded) }()
	defer func() { close(release); <-recorded }()
	<-entered
	done := make(chan struct{})
	go func() { m.snapshot(); m.gpuMemory(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("snapshot blocked on a running probe")
	}
}

func TestEngineLinesAreBoundedAndLeveled(t *testing.T) {
	m := newMonitor(config{}, nil)
	m.engineLine("   ")
	m.engineLine("loading model")
	m.engineLine("error: out of memory")
	m.engineLine("2026/01/02 03:04:05 WARNING low vram")
	m.engineLine(strings.Repeat("é", maxLogMessage))
	rec := httptest.NewRecorder()
	m.logsHandler(rec, httptest.NewRequest("GET", "/logs", nil))
	var result struct{ Lines []logLine }
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Lines) != 4 {
		t.Fatalf("lines: %+v", result.Lines)
	}
	for i, want := range []struct{ level, message string }{{"INFO", "loading model"}, {"ERROR", "error: out of memory"}, {"WARNING", "low vram"}} {
		if l := result.Lines[i]; l.Logger != "engine" || l.Level != want.level || l.Message != want.message {
			t.Errorf("line %d: %+v", i, l)
		}
	}
	long := result.Lines[3].Message
	if !strings.HasSuffix(long, "…") || len(long) > maxLogMessage+len("…") || strings.ContainsRune(long, '\uFFFD') {
		t.Errorf("long line: %d bytes", len(long))
	}
}

func TestCapturedLogSeverity(t *testing.T) {
	m := newMonitor(config{}, nil)
	logger := log.New(m, "", log.LstdFlags)
	logger.Print("registered with Sirene")
	logger.Print("ERROR registration failed: unavailable")

	for _, tc := range []struct {
		level, first string
		count        int
	}{
		{"INFO", "registered with Sirene", 2},
		{"ERROR", "registration failed: unavailable", 1},
	} {
		rec := httptest.NewRecorder()
		m.logsHandler(rec, httptest.NewRequest("GET", "/logs?level="+tc.level, nil))
		var result struct{ Lines []logLine }
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if len(result.Lines) != tc.count || result.Lines[0].Level != tc.level || result.Lines[0].Message != tc.first {
			t.Errorf("%s logs: %+v", tc.level, result.Lines)
		}
	}
}

func TestCPUPercentFromCounterDeltas(t *testing.T) {
	cases := []struct {
		name                             string
		prevIdle, prevTotal, idle, total uint64
		want                             float64
		ok                               bool
	}{
		{"first sample", 0, 0, 50, 100, 0, false},
		{"half busy", 50, 100, 100, 200, 50, true},
		{"fully idle", 10, 100, 110, 200, 0, true},
		{"fully busy", 10, 100, 10, 200, 100, true},
		{"no elapsed time", 10, 100, 10, 100, 0, false},
		{"total went backwards", 10, 100, 10, 90, 0, false},
		{"idle went backwards", 10, 100, 5, 200, 0, false},
		{"idle exceeds elapsed", 10, 100, 200, 150, 0, false},
	}
	for _, c := range cases {
		got, ok := cpuPercent(c.prevIdle, c.prevTotal, c.idle, c.total)
		if ok != c.ok || math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%s: got (%v, %v), want (%v, %v)", c.name, got, ok, c.want, c.ok)
		}
	}
}

func TestParseDarwinCPU(t *testing.T) {
	output := `CPU usage: 10.0% user, 20.0% sys, 70.0% idle
Processes: 400 total
CPU usage: 12.5% user, 12.5% sys, 75.0% idle`
	if got := parseDarwinCPU(output); math.Abs(got-25) > 1e-9 {
		t.Fatalf("parseDarwinCPU() = %v, want 25", got)
	}
}
