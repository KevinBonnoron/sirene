package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/KevinBonnoron/sirene/apps/internal/audio"
)

type stringList []string

func (l *stringList) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		*l = stringList{s}
		return nil
	}
	return json.Unmarshal(data, (*[]string)(l))
}

var errRefMiss = errors.New("reference not cached; resend reference_audio_data")

type references struct {
	dir           string
	limit         int64
	mu            sync.Mutex
	active        map[string]int
	pendingDelete map[string]bool
	overBudget    bool
}

func newReferences(root string) *references {
	mb, err := strconv.ParseInt(os.Getenv("INFERENCE_CACHE_MAX_DISK_MB"), 10, 32)
	if err != nil || mb < 0 {
		mb = 2048
	}
	return &references{dir: filepath.Join(root, "references"), limit: mb << 20, active: map[string]int{}}
}

type reference struct {
	path, text string
	release    func()
}

func referenceText(count int, texts []string) string {
	return strings.TrimSpace(strings.Join(texts[:min(count, len(texts))], " "))
}

func (c *references) lease(path string, count int, texts []string) reference {
	c.active[path]++
	return reference{path, referenceText(count, texts), func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.active[path]--
		if c.active[path] == 0 {
			delete(c.active, path)
			if c.pendingDelete[path] {
				delete(c.pendingDelete, path)
				os.Remove(path)
			} else if c.overBudget {
				c.sweep(c.limit)
			}
		}
	}}
}

func (c *references) markForDeletion(path string) {
	if c.pendingDelete == nil {
		c.pendingDelete = map[string]bool{}
	}
	c.pendingDelete[path] = true
}

const referenceRate = 24000

func usableWAV(path string, maxPCM int) bool {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > int64(maxPCM+audio.HeaderSize) {
		return false
	}
	pcm := int(st.Size()) - audio.HeaderSize
	if pcm <= 0 || pcm%2 != 0 {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(st, opened) || st.Size() != opened.Size() {
		return false
	}
	var got, want [audio.HeaderSize]byte
	if _, err := io.ReadFull(f, got[:]); err != nil {
		return false
	}
	audio.WriteHeader(want[:], pcm, referenceRate)
	return got == want
}

func sameContent(path string, data []byte) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || st.Size() != int64(len(data)) {
		return false
	}
	var buf [32 << 10]byte
	for len(data) > 0 {
		n := min(len(buf), len(data))
		if _, err := io.ReadFull(f, buf[:n]); err != nil || !bytes.Equal(buf[:n], data[:n]) {
			return false
		}
		data = data[n:]
	}
	return true
}

func (c *references) prepare(ctx context.Context, in *generationRequest) (reference, error) {
	duration := 30
	switch in.Backend {
	case "zonos3":
		duration = 60
	case "cosyvoice_native":
		duration = 20
	case "chatterbox_native":
		duration = 25
	}
	prefix := ""
	if c.limit > 0 && in.Key != "" {
		prefix = fmt.Sprintf("%x-", sha256.Sum256([]byte("2:"+strconv.Itoa(duration)+":"+in.Key)))
	}
	if len(in.Samples)+len(in.URLs) == 0 {
		if prefix == "" {
			return reference{}, errRefMiss
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		matches, err := filepath.Glob(filepath.Join(c.dir, prefix+"*.wav"))
		if err != nil {
			return reference{}, err
		}
		for _, p := range matches {
			n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(p), prefix), ".wav"))
			if err != nil || n < 1 || c.pendingDelete[p] || !usableWAV(p, duration*referenceRate*2) {
				continue
			}
			now := time.Now()
			if os.Chtimes(p, now, now) == nil {
				return c.lease(p, n, in.Transcripts), nil
			}
		}
		return reference{}, errRefMiss
	}
	const rate = referenceRate
	limit := duration * rate * 2
	pcm := audio.NewAccumulator(rate)
	n := 0
	offered := len(in.Samples)
	if offered == 0 {
		offered = len(in.URLs)
	}
	for i := 0; i < offered && pcm.PCMBytes() < limit; i++ {
		src, err := openSample(ctx, in, i)
		if err != nil {
			return reference{}, err
		}
		b, err := decodeAudio(ctx, src, rate, duration+1)
		src.Close()
		if err != nil {
			return reference{}, err
		}
		if len(b)+pcm.PCMBytes() > limit {
			if n > 0 {
				break
			}
			switch in.Backend {
			case "cosyvoice_native", "qwen_gguf", "omnivoice":
				return reference{}, fmt.Errorf("reference audio exceeds the %d-second limit; trim the recording and provide a matching reference_text transcript", duration)
			}
			b = b[:limit]
		}
		_, _ = pcm.Write(b)
		n++
	}
	if err := os.MkdirAll(c.dir, 0700); err != nil {
		return reference{}, err
	}
	tmp, err := os.CreateTemp(c.dir, ".sample-*.wav")
	if err != nil {
		return reference{}, err
	}
	p := tmp.Name()
	_, err = tmp.Write(pcm.Bytes())
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(p)
		return reference{}, err
	}
	private := reference{p, referenceText(n, in.Transcripts), func() { os.Remove(p) }}
	if prefix == "" {
		return private, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	dest := filepath.Join(c.dir, prefix+strconv.Itoa(n)+".wav")
	if c.active[dest] > 0 {
		if c.pendingDelete[dest] || !sameContent(dest, pcm.Bytes()) {
			c.markForDeletion(dest)
			return private, nil
		}
		os.Remove(p)
	} else if err := os.Rename(p, dest); err != nil {
		os.Remove(p)
		return reference{}, err
	}
	ref := c.lease(dest, n, in.Transcripts)
	c.sweep(c.limit)
	return ref, nil
}

func (c *references) scan() ([]os.FileInfo, int64) {
	entries, _ := os.ReadDir(c.dir)
	var files []os.FileInfo
	var total int64
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") || filepath.Ext(e.Name()) != ".wav" {
			continue
		}
		if st, err := e.Info(); err == nil && st.Mode().IsRegular() {
			files = append(files, st)
			total += st.Size()
		}
	}
	return files, total
}

func (c *references) sweep(limit int64) (count int, total int64, removed int) {
	files, total := c.scan()
	if total > limit {
		slices.SortFunc(files, func(a, b os.FileInfo) int { return a.ModTime().Compare(b.ModTime()) })
		for _, f := range files {
			if total <= limit {
				break
			}
			path := filepath.Join(c.dir, f.Name())
			if c.active[path] == 0 && os.Remove(path) == nil {
				removed++
				total -= f.Size()
			}
		}
	}
	c.overBudget = total > c.limit
	return len(files) - removed, total, removed
}

func (c *references) clear() (count int, total int64, removed int) {
	files, total := c.scan()
	for _, f := range files {
		path := filepath.Join(c.dir, f.Name())
		if c.active[path] > 0 {
			c.markForDeletion(path)
		} else if os.Remove(path) == nil {
			removed++
			total -= f.Size()
		}
	}
	c.overBudget = total > c.limit
	return len(files) - removed, total, removed
}

func (c *references) handle(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var count, removed int
	var size int64
	if r.Method != http.MethodPost {
		var files []os.FileInfo
		files, size = c.scan()
		count = len(files)
	} else {
		if r.URL.Path == "/cache/clear" {
			count, size, removed = c.clear()
		} else {
			count, size, removed = c.sweep(c.limit)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"audio_files": count, "audio_size_mb": float64(size) / (1 << 20), "prompt_files": 0, "prompt_size_mb": 0, "memory_entries": 0, "evicted": removed})
}

var sampleClient = &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DialContext: publicDial}}

var carrierGradeNAT = netip.MustParsePrefix("100.64.0.0/10")

func publicDial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	return dialPublic(ctx, network, port, ips, (&net.Dialer{}).DialContext)
}

func dialPublic(ctx context.Context, network, port string, ips []netip.Addr, dial func(context.Context, string, string) (net.Conn, error)) (net.Conn, error) {
	var last error
	for _, ip := range ips {
		ip = ip.Unmap()
		if !ip.IsGlobalUnicast() || ip.IsPrivate() || carrierGradeNAT.Contains(ip) {
			continue
		}
		conn, err := dial(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		if ctx.Err() != nil {
			return nil, err
		}
		last = err
	}
	if last != nil {
		return nil, last
	}
	return nil, errors.New("reference URL must be public")
}

func openSample(ctx context.Context, in *generationRequest, i int) (io.ReadCloser, error) {
	if len(in.Samples) > 0 {
		s := in.Samples[i]
		if strings.HasPrefix(s, "data:") {
			_, s, _ = strings.Cut(s, ",")
		}
		return io.NopCloser(base64.NewDecoder(base64.StdEncoding, strings.NewReader(s))), nil
	}
	req, err := http.NewRequestWithContext(ctx, "GET", in.URLs[i], nil)
	if err != nil {
		return nil, err
	}
	resp, err := sampleClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		return nil, fmt.Errorf("reference download: %s", resp.Status)
	}
	return resp.Body, nil
}

func decodeAudio(ctx context.Context, src io.Reader, rate, seconds int) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error", "-protocol_whitelist", "pipe", "-i", "pipe:0", "-vn", "-t", strconv.Itoa(seconds), "-ar", strconv.Itoa(rate), "-ac", "1", "-f", "s16le", "pipe:1")
	cmd.Stdin = io.LimitReader(src, 96<<20)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("decode audio: %w", err)
	}
	if out.Len() == 0 {
		return nil, errors.New("empty audio")
	}
	return out.Bytes(), nil
}
