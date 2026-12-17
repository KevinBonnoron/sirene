package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KevinBonnoron/sirene/apps/internal/audio"
)

func TestReferenceRejectsOverlongSample(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("requires ffmpeg")
	}
	for _, tc := range []struct {
		name        string
		backend     string
		seconds     int
		transcripts stringList
	}{
		{name: "provided transcript", backend: "qwen_gguf", seconds: 31, transcripts: stringList{"the complete recording"}},
		{name: "required transcript", backend: "cosyvoice_native", seconds: 21},
		{name: "OmniVoice", backend: "omnivoice", seconds: 31, transcripts: stringList{"audio"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("INFERENCE_CACHE_MAX_DISK_MB", "0")
			c := newReferences(t.TempDir())
			pcm := make([]byte, tc.seconds*24000*2)
			sample := "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(audio.BuildWAV(pcm, 24000))
			in := generationRequest{Backend: tc.backend, Samples: []string{sample}, Transcripts: tc.transcripts}
			if _, err := c.prepare(t.Context(), &in); err == nil || !strings.Contains(err.Error(), "matching reference_text") {
				t.Fatalf("expected actionable transcript alignment error, got %v", err)
			}
		})
	}
}

func TestReferenceDurationLimits(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("requires ffmpeg")
	}
	c := &references{dir: t.TempDir()}
	clip := func(seconds int) string {
		wav := audio.BuildWAV(make([]byte, seconds*24000*2), 24000)
		return "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(wav)
	}
	in := generationRequest{Backend: "cosyvoice_native", Samples: []string{clip(1), clip(26)}, Transcripts: stringList{"first", "second"}}
	ref, err := c.prepare(t.Context(), &in)
	if err != nil {
		t.Fatal(err)
	}
	defer ref.release()
	if ref.text != "first" {
		t.Fatalf("included transcript for omitted sample: %s", ref.text)
	}
	in.Backend, in.Samples, in.Transcripts = "chatterbox_native", in.Samples[1:], nil
	clipRef, err := c.prepare(t.Context(), &in)
	if err != nil {
		t.Fatal(err)
	}
	defer clipRef.release()
	st, err := os.Stat(clipRef.path)
	if err != nil || st.Size() != 44+25*24000*2 {
		t.Fatalf("expected 25 s of audio: %v, %v", st, err)
	}
}

func TestReferenceLegacyCacheMiss(t *testing.T) {
	t.Setenv("INFERENCE_CACHE_MAX_DISK_MB", "1")
	c := newReferences(t.TempDir())
	if err := os.MkdirAll(c.dir, 0700); err != nil {
		t.Fatal(err)
	}
	in := generationRequest{Key: "voice", Transcripts: stringList{"complete transcript"}}
	legacyPrefix := fmt.Sprintf("%x-", sha256.Sum256([]byte("30:"+in.Key)))
	path := filepath.Join(c.dir, legacyPrefix+"1.wav")
	if err := os.WriteFile(path, audio.BuildWAV([]byte{0, 0}, 24000), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.prepare(t.Context(), &in); !errors.Is(err, errRefMiss) {
		t.Fatalf("legacy truncated cache entry must be refreshed, got %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("cache lookup removed legacy entry: %v", err)
	}
}

func currentCachePath(c *references, key string, n int) string {
	return filepath.Join(c.dir, fmt.Sprintf("%x-%d.wav", sha256.Sum256([]byte("2:30:"+key)), n))
}

func TestReferenceCorruptCurrentCacheMiss(t *testing.T) {
	t.Setenv("INFERENCE_CACHE_MAX_DISK_MB", "1")
	good := audio.BuildWAV(make([]byte, 4800), 24000)
	badRate := audio.BuildWAV(make([]byte, 4800), 16000)
	oddData := audio.BuildWAV(make([]byte, 4800), 24000)
	oddData = append(oddData, 0)
	for name, data := range map[string][]byte{
		"truncated body": good[:len(good)-2],
		"header only":    good[:44],
		"short header":   good[:20],
		"garbage":        []byte("not a wav file at all, but long enough to hold a header......"),
		"wrong rate":     badRate,
		"trailing byte":  oddData,
	} {
		t.Run(name, func(t *testing.T) {
			c := newReferences(t.TempDir())
			if err := os.MkdirAll(c.dir, 0700); err != nil {
				t.Fatal(err)
			}
			path := currentCachePath(c, "voice", 1)
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			in := generationRequest{Key: "voice", Transcripts: stringList{"text"}}
			if _, err := c.prepare(t.Context(), &in); !errors.Is(err, errRefMiss) {
				t.Fatalf("unusable entry was served: %v", err)
			}
			if len(c.active) != 0 {
				t.Fatalf("unusable entry was leased: %v", c.active)
			}
		})
	}
	c := newReferences(t.TempDir())
	if err := os.MkdirAll(c.dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(currentCachePath(c, "voice", 1), good[:len(good)-2], 0600); err != nil {
		t.Fatal(err)
	}
	valid := currentCachePath(c, "voice", 2)
	if err := os.WriteFile(valid, good, 0600); err != nil {
		t.Fatal(err)
	}
	ref, err := c.prepare(t.Context(), &generationRequest{Key: "voice", Transcripts: stringList{"a", "b"}})
	if err != nil {
		t.Fatal(err)
	}
	defer ref.release()
	if ref.path != valid || ref.text != "a b" {
		t.Fatalf("expected the usable entry: %s %q", ref.path, ref.text)
	}
}

func TestReferenceClearWithActiveLease(t *testing.T) {
	t.Setenv("INFERENCE_CACHE_MAX_DISK_MB", "1")
	c := newReferences(t.TempDir())
	if err := os.MkdirAll(c.dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := currentCachePath(c, "voice", 1)
	if err := os.WriteFile(path, audio.BuildWAV(make([]byte, 4800), 24000), 0600); err != nil {
		t.Fatal(err)
	}
	in := generationRequest{Key: "voice"}
	first, err := c.prepare(t.Context(), &in)
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.prepare(t.Context(), &in)
	if err != nil {
		t.Fatal(err)
	}
	c.handle(httptest.NewRecorder(), httptest.NewRequest("POST", "/cache/clear", nil))
	if _, err := c.prepare(t.Context(), &in); !errors.Is(err, errRefMiss) {
		t.Fatalf("cleared active entry served to a new lookup: %v", err)
	}
	first.release()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("removed file with a remaining lease: %v", err)
	}
	second.release()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cleared file remains within budget after final release: %v", err)
	}
	if len(c.pendingDelete) != 0 || len(c.active) != 0 {
		t.Fatalf("leaked state: %v %v", c.pendingDelete, c.active)
	}
}

func TestReferenceResendWhilePending(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("requires ffmpeg")
	}
	t.Setenv("INFERENCE_CACHE_MAX_DISK_MB", "1")
	sample := func(seconds int) string {
		return "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(audio.BuildWAV(make([]byte, seconds*24000*2), 24000))
	}
	size := func(path string) int64 {
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return st.Size()
	}
	for name, clearFirst := range map[string]bool{"cleared": true, "replaced": false} {
		t.Run(name, func(t *testing.T) {
			c := newReferences(t.TempDir())
			old, err := c.prepare(t.Context(), &generationRequest{Key: "voice", Samples: []string{sample(1)}})
			if err != nil {
				t.Fatal(err)
			}
			if clearFirst {
				c.handle(httptest.NewRecorder(), httptest.NewRequest("POST", "/cache/clear", nil))
			}
			fresh, err := c.prepare(t.Context(), &generationRequest{Key: "voice", Samples: []string{sample(2)}})
			if err != nil {
				t.Fatal(err)
			}
			if size(fresh.path) != 44+2*48000 || size(old.path) != 44+48000 {
				t.Fatal("resent audio was lost or replaced a leased file")
			}
			old.release()
			if size(fresh.path) != 44+2*48000 {
				t.Fatal("resent audio changed after the old lease ended")
			}
			if _, err := os.Stat(old.path); !errors.Is(err, os.ErrNotExist) && fresh.path != old.path {
				t.Fatalf("stale entry remains reachable: %v", err)
			}
			if _, err := c.prepare(t.Context(), &generationRequest{Key: "voice"}); !errors.Is(err, errRefMiss) {
				t.Fatalf("stale audio served after resend: %v", err)
			}
			fresh.release()
			if _, err := os.Stat(fresh.path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("private resend leaked: %v", err)
			}
		})
	}
}

func TestDialPublicFallsBackToNextAddress(t *testing.T) {
	ips := []netip.Addr{
		netip.MustParseAddr("127.0.0.1"),
		netip.MustParseAddr("10.0.0.1"),
		netip.MustParseAddr("100.64.0.1"),
		netip.MustParseAddr("93.184.216.34"),
		netip.MustParseAddr("::ffff:192.168.1.1"),
		netip.MustParseAddr("93.184.216.35"),
	}
	var tried []string
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	conn, err := dialPublic(t.Context(), "tcp", "443", ips, func(_ context.Context, _, addr string) (net.Conn, error) {
		tried = append(tried, addr)
		if addr == "93.184.216.34:443" {
			return nil, errors.New("refused")
		}
		return client, nil
	})
	if err != nil || conn != client {
		t.Fatalf("second public address not used: %v", err)
	}
	if strings.Join(tried, ",") != "93.184.216.34:443,93.184.216.35:443" {
		t.Fatalf("unexpected dial attempts: %v", tried)
	}
}

func TestDialPublicFailures(t *testing.T) {
	refused := errors.New("refused")
	dial := func(context.Context, string, string) (net.Conn, error) { return nil, refused }
	public := []netip.Addr{netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("93.184.216.35")}

	if _, err := dialPublic(t.Context(), "tcp", "443", public, dial); !errors.Is(err, refused) {
		t.Fatalf("all dials failing must report the dial error: %v", err)
	}
	private := []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("fd00::1")}
	if _, err := dialPublic(t.Context(), "tcp", "443", private, func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("dialed a non-public address")
		return nil, nil
	}); err == nil || !strings.Contains(err.Error(), "must be public") {
		t.Fatalf("expected public-address error, got %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	attempts := 0
	if _, err := dialPublic(ctx, "tcp", "443", public, func(context.Context, string, string) (net.Conn, error) {
		attempts++
		cancel()
		return nil, context.Canceled
	}); !errors.Is(err, context.Canceled) || attempts != 1 {
		t.Fatalf("dialing continued after the context ended: %d %v", attempts, err)
	}
}

func TestReferenceDisabledCacheLookup(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("requires ffmpeg")
	}
	root := t.TempDir()
	t.Setenv("INFERENCE_CACHE_MAX_DISK_MB", "1")
	wav := audio.BuildWAV(make([]byte, 4800), 24000)
	in := generationRequest{Key: "voice", Samples: []string{"data:audio/wav;base64," + base64.StdEncoding.EncodeToString(wav)}}
	ref, err := newReferences(root).prepare(t.Context(), &in)
	if err != nil {
		t.Fatal(err)
	}
	ref.release()
	t.Setenv("INFERENCE_CACHE_MAX_DISK_MB", "0")
	in.Samples = nil
	if _, err := newReferences(root).prepare(t.Context(), &in); !errors.Is(err, errRefMiss) {
		t.Fatalf("disabled cache served a previous recording: %v", err)
	}
	if _, err := os.Stat(ref.path); err != nil {
		t.Fatalf("disabled lookup removed the recording: %v", err)
	}
}

func TestReferenceCacheGetDoesNotEvict(t *testing.T) {
	c := &references{dir: t.TempDir(), limit: 1, active: map[string]int{}}
	path := filepath.Join(c.dir, "cached.wav")
	if err := os.WriteFile(path, make([]byte, 2048), 0600); err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	c.handle(response, httptest.NewRequest(http.MethodGet, "/cache", nil))
	var body struct {
		AudioFiles int `json:"audio_files"`
		Evicted    int `json:"evicted"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.AudioFiles != 1 || body.Evicted != 0 {
		t.Fatalf("unexpected cache stats: %+v", body)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("GET evicted cached audio: %v", err)
	}
}

func TestReferenceBudgetAfterLeases(t *testing.T) {
	c := &references{dir: t.TempDir(), limit: 1, active: map[string]int{}}
	path := filepath.Join(c.dir, "cached.wav")
	if err := os.WriteFile(path, make([]byte, 2048), 0600); err != nil {
		t.Fatal(err)
	}
	first := c.lease(path, 1, []string{"transcript"})
	second := c.lease(path, 1, []string{"transcript"})
	if _, _, removed := c.sweep(c.limit); removed != 0 {
		t.Fatalf("removed %d actively leased files", removed)
	}
	first.release()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("removed file with a remaining lease: %v", err)
	}
	second.release()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("over-budget file remains after final lease: %v", err)
	}
}
