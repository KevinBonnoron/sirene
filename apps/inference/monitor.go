package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const logCapacity = 1000
const maxLogMessage = 4096
const historyCapacity = 4320

var logLevels = map[string]int{"DEBUG": 10, "INFO": 20, "WARNING": 30, "ERROR": 40, "CRITICAL": 50}

type logLine struct {
	Time    string `json:"time"`
	Level   string `json:"level"`
	Logger  string `json:"logger"`
	Message string `json:"message"`
}
type sample struct {
	T      int64   `json:"t"`
	CPU    float64 `json:"cpu"`
	Memory uint64  `json:"memory"`
	GPU    any     `json:"gpu"`
	VRAM   any     `json:"vram"`
}
type gpuStat struct {
	Index       int     `json:"index"`
	Name        string  `json:"name"`
	Utilization float64 `json:"utilization"`
	MemoryUsed  uint64  `json:"memoryUsed"`
	MemoryTotal uint64  `json:"memoryTotal"`
}
type hostStats struct {
	rss, memoryTotal, diskUsed, diskTotal uint64
	gpus                                  []gpuStat
}
type monitor struct {
	mu                  sync.Mutex
	logs                []logLine
	history             []sample
	subscribers         map[chan logLine]struct{}
	c                   config
	generation          *Generation
	cpu                 float64
	host                hostStats
	lastTotal, lastIdle uint64
	usage               func(path string) (rss, total, used, diskTotal uint64)
	gpus                func() []gpuStat
}

func newMonitor(c config, g *Generation) *monitor {
	return &monitor{c: c, generation: g, subscribers: make(map[chan logLine]struct{}), host: hostStats{gpus: []gpuStat{}}, usage: platformUsage, gpus: queryGPUs}
}
func capturedLog(p []byte) (level, message string) {
	level, message = "INFO", strings.TrimSpace(string(p))
	if len(message) > 20 && message[19] == ' ' {
		if _, err := time.Parse("2006/01/02 15:04:05", message[:19]); err == nil {
			message = strings.TrimSpace(message[20:])
		}
	}
	if i := strings.IndexByte(message, ' '); i > 0 {
		candidate := strings.ToUpper(message[:i])
		if _, ok := logLevels[candidate]; ok {
			level = candidate
			message = strings.TrimSpace(message[i+1:])
		}
	}
	return
}
func truncateMessage(s string) string {
	if len(s) <= maxLogMessage {
		return s
	}
	s = s[:maxLogMessage]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s + "…"
}
func engineLevel(line string) (level, message string) {
	level, message = capturedLog([]byte(line))
	if level != "INFO" || message != strings.TrimSpace(line) {
		return
	}
	lower := strings.ToLower(message)
	switch {
	case strings.HasPrefix(lower, "error") || strings.HasPrefix(lower, "fatal") || strings.HasPrefix(lower, "panic") || strings.Contains(lower, " error:") || strings.Contains(lower, "failed"):
		level = "ERROR"
	case strings.HasPrefix(lower, "warn") || strings.Contains(lower, " warning:"):
		level = "WARNING"
	}
	return
}

func (m *monitor) engineLine(line string) {
	if strings.TrimSpace(line) == "" {
		return
	}
	level, message := engineLevel(line)
	m.add(level, "engine", message)
}
func (m *monitor) Write(p []byte) (int, error) {
	os.Stderr.Write(p)
	level, message := capturedLog(p)
	m.add(level, "worker", message)
	return len(p), nil
}
func (m *monitor) add(level, logger, message string) {
	entry := logLine{time.Now().UTC().Format(time.RFC3339Nano), level, logger, truncateMessage(message)}
	m.mu.Lock()
	if len(m.logs) == logCapacity {
		copy(m.logs, m.logs[1:])
		m.logs = m.logs[:logCapacity-1]
	}
	m.logs = append(m.logs, entry)
	for ch := range m.subscribers {
		select {
		case ch <- entry:
		default:
		}
	}
	m.mu.Unlock()
}
func (m *monitor) snapshot() map[string]any {
	m.mu.Lock()
	cpu, host := m.cpu, m.host
	m.mu.Unlock()
	loaded := m.generation.Loaded()
	if loaded == nil {
		loaded = []string{}
	}
	return map[string]any{"device": m.c.device, "cpu": map[string]any{"percent": cpu, "cores": runtime.NumCPU()}, "memory": map[string]any{"used": host.rss, "total": host.memoryTotal}, "disk": map[string]any{"used": host.diskUsed, "total": host.diskTotal}, "gpus": host.gpus, "loadedModels": loaded}
}
func (m *monitor) gpuMemory() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.host.gpus) == 0 {
		return 0
	}
	return m.host.gpus[0].MemoryTotal
}
func queryGPUs() []gpuStat {
	out := []gpuStat{}
	if _, err := exec.LookPath("nvidia-smi"); err != nil {
		return out
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, "nvidia-smi", "--query-gpu=index,name,utilization.gpu,memory.total,memory.used", "--format=csv,noheader,nounits").Output()
	if err != nil {
		return out
	}
	rows, err := csv.NewReader(strings.NewReader(string(b))).ReadAll()
	if err != nil {
		return out
	}
	for _, r := range rows {
		if len(r) != 5 {
			continue
		}
		i, e := strconv.Atoi(strings.TrimSpace(r[0]))
		if e != nil {
			continue
		}
		util, _ := strconv.ParseFloat(strings.TrimSpace(r[2]), 64)
		mem, _ := strconv.ParseUint(strings.TrimSpace(r[3]), 10, 64)
		used, _ := strconv.ParseUint(strings.TrimSpace(r[4]), 10, 64)
		out = append(out, gpuStat{i, strings.TrimSpace(r[1]), util, used << 20, mem << 20})
	}
	return out
}
func cpuPercent(prevIdle, prevTotal, idle, total uint64) (float64, bool) {
	if prevTotal == 0 || total <= prevTotal || idle < prevIdle {
		return 0, false
	}
	elapsed, idleDelta := total-prevTotal, idle-prevIdle
	if idleDelta > elapsed {
		return 0, false
	}
	return 100 * float64(elapsed-idleDelta) / float64(elapsed), true
}
func (m *monitor) record() {
	idle, total, counters := cpuTimes()
	var cpu float64
	if !counters {
		cpu = platformCPU()
	}
	var host hostStats
	host.rss, host.memoryTotal, host.diskUsed, host.diskTotal = m.usage(m.c.models)
	host.gpus = m.gpus()
	m.mu.Lock()
	if !counters {
		m.cpu = cpu
	} else {
		if v, ok := cpuPercent(m.lastIdle, m.lastTotal, idle, total); ok {
			m.cpu = v
		}
		m.lastIdle, m.lastTotal = idle, total
	}
	m.host = host
	item := sample{T: time.Now().UnixMilli(), CPU: m.cpu, Memory: host.rss}
	if len(host.gpus) > 0 {
		item.GPU = host.gpus[0].Utilization
		item.VRAM = host.gpus[0].MemoryUsed
	}
	if len(m.history) == historyCapacity {
		copy(m.history, m.history[1:])
		m.history = m.history[:historyCapacity-1]
	}
	m.history = append(m.history, item)
	m.mu.Unlock()
}
func (m *monitor) run(ctx context.Context) {
	m.record()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.record()
		}
	}
}
func (m *monitor) stats(w http.ResponseWriter, r *http.Request) {
	s := m.snapshot()
	if r.URL.Query().Get("history") == "true" {
		m.mu.Lock()
		h := append([]sample{}, m.history...)
		m.mu.Unlock()
		s["history"] = h
		s["historySeconds"] = 21600
	}
	writeJSON(w, s)
}
func (m *monitor) logsHandler(w http.ResponseWriter, r *http.Request) {
	limit := 200
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > logCapacity {
			http.Error(w, "invalid limit", http.StatusUnprocessableEntity)
			return
		}
		limit = n
	}
	floor := logLevels[strings.ToUpper(r.URL.Query().Get("level"))]
	m.mu.Lock()
	lines := make([]logLine, 0, len(m.logs))
	for _, l := range m.logs {
		if logLevels[l.Level] >= floor {
			lines = append(lines, l)
		}
	}
	m.mu.Unlock()
	if len(lines) > limit {
		lines = lines[len(lines)-limit:]
	}
	writeJSON(w, map[string]any{"lines": lines, "capacity": logCapacity})
}
func (m *monitor) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	ch := make(chan logLine, 500)
	m.mu.Lock()
	m.subscribers[ch] = struct{}{}
	m.mu.Unlock()
	defer func() { m.mu.Lock(); delete(m.subscribers, ch); m.mu.Unlock() }()
	send := func(name string, v any) bool {
		b, err := json.Marshal(v)
		if err != nil {
			return false
		}
		if _, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, b); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	if !send("stats", m.snapshot()) {
		return
	}
	samples := time.NewTicker(5 * time.Second)
	stats := time.NewTicker(30 * time.Second)
	defer samples.Stop()
	defer stats.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case l := <-ch:
			if !send("log", l) {
				return
			}
		case <-samples.C:
			m.mu.Lock()
			var s *sample
			if n := len(m.history); n > 0 {
				v := m.history[n-1]
				s = &v
			}
			m.mu.Unlock()
			if s != nil && !send("sample", s) {
				return
			}
		case <-stats.C:
			if !send("stats", m.snapshot()) {
				return
			}
		}
	}
}
