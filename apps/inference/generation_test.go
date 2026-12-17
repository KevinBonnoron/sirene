package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/KevinBonnoron/sirene/apps/inference/engine"
	"github.com/KevinBonnoron/sirene/apps/inference/store"
	"github.com/KevinBonnoron/sirene/apps/internal/audio"
)

func TestStreamingProsodyAndPauses(t *testing.T) {
	var calls []engine.Request
	rt := engine.Runtime{Rate: 24000, Generate: func(_ context.Context, r engine.Request, w io.Writer) error {
		calls = append(calls, r)
		_, err := w.Write([]byte{1, 2})
		return err
	}}
	out := bytes.Buffer{}
	req := engine.Request{Instruction: "Narrate.", Text: `First [ pause ] <prosody tone="Whispering">second</prosody> [ LONG PAUSE ] <prosody tone="With Style">third</prosody>[laughs]`}
	if err := synthesize(t.Context(), rt, req, 1, 0, &out); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 4 || calls[0].Instruction != "Narrate." || calls[1].Instruction != "Speak in a soft whisper." || calls[2].Instruction != "With Style" || calls[3].Instruction != req.Instruction || calls[3].Text != "[laughs]" {
		t.Fatalf("unexpected calls: %+v", calls)
	}
	if out.Len() != 72008 || out.Bytes()[24002] != 1 || out.Bytes()[72004] != 1 {
		t.Fatal("wrong pause length")
	}
	calls = nil
	req.Gender = "female"
	req.Text = `First[pause]<prosody tone="happy">second</prosody>[long pause]`
	if err := synthesize(t.Context(), rt, req, 1, 0, io.Discard); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[0].Instruction != "female voice. Narrate." || calls[1].Instruction != "female voice. Speak in a happy, cheerful tone." || calls[0].Text != "First" {
		t.Fatalf("voice design instructions: %+v", calls)
	}
}

func TestPitchAndSpeed(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("requires ffmpeg")
	}
	const rate = 24000
	b := make([]byte, rate*4)
	for i := range len(b) / 2 {
		binary.LittleEndian.PutUint16(b[i*2:], uint16(int16(15000*math.Sin(2*math.Pi*200*float64(i)/rate))))
	}
	rt := engine.Runtime{Rate: rate, Generate: func(_ context.Context, _ engine.Request, w io.Writer) error { _, err := w.Write(b); return err }}
	for _, pitch := range []float64{-12, -2, 3, 12} {
		var out bytes.Buffer
		if err := synthesize(t.Context(), rt, engine.Request{Text: `<prosody rate="+25%">tone</prosody>`}, 1, pitch, &out); err != nil {
			t.Fatal(err)
		}
		seconds := float64(out.Len()) / (2 * rate)
		if math.Abs(seconds-1.6) > .06 {
			t.Errorf("duration: %v", seconds)
		}
		crossings := 0
		for i := 2; i < out.Len(); i += 2 {
			if out.Bytes()[i-1] >= 128 && out.Bytes()[i+1] < 128 {
				crossings++
			}
		}
		if hz := float64(crossings) / seconds; math.Abs(hz-200*math.Exp2(pitch/12)) > 2 {
			t.Errorf("shift %.1f: %.1fHz", pitch, hz)
		}
	}
}

func TestReferenceCacheMissTrimAndClear(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("requires ffmpeg")
	}
	t.Setenv("INFERENCE_CACHE_MAX_DISK_MB", "1")
	c := newReferences(t.TempDir())
	in := generationRequest{Key: "../../key", Transcripts: stringList{"one", "two"}}
	if _, err := c.prepare(t.Context(), &in); err != errRefMiss {
		t.Fatal(err)
	}
	wav := audio.BuildWAV(make([]byte, 16*24000*2), 24000)
	encoded := "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(wav)
	in.Samples = []string{encoded, encoded}
	first, err := c.prepare(t.Context(), &in)
	if err != nil {
		t.Fatal(err)
	}
	if first.text != "one" || filepath.Dir(first.path) != c.dir {
		t.Fatalf("wrong clip: %s %s", first.path, first.text)
	}
	in.Samples = nil
	in.Transcripts[0] = "corrected"
	second, err := c.prepare(t.Context(), &in)
	if err != nil {
		t.Fatal(err)
	}
	if second.text != "corrected" || second.path != first.path {
		t.Fatal("stale transcript or missing cache hit")
	}
	first.release()
	clear := func() { c.handle(httptest.NewRecorder(), httptest.NewRequest("POST", "/cache/clear", nil)) }
	clear()
	if _, err := os.Stat(second.path); err != nil {
		t.Fatalf("evicted active clip: %s", err)
	}
	second.release()
	clear()
	if _, err := c.prepare(t.Context(), &in); err != errRefMiss {
		t.Fatalf("cache clear: %s", err)
	}
}

func TestFailedStartupDoesNotReportLoaded(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "broken"), 0700); err != nil {
		t.Fatal(err)
	}
	g := NewGeneration(root, t.TempDir(), "cpu")
	rt, _ := engine.Lookup("piper")
	g.slots["piper"] = &modelSlot{Runtime: rt, token: make(chan struct{}, 1)}
	for _, path := range []string{"/generate", "/generate/stream"} {
		rec := httptest.NewRecorder()
		g.generate(rec, httptest.NewRequest("POST", path, strings.NewReader(`{"model_path":"broken","backend":"piper","text":"hi"}`)))
		if rec.Code != 500 || !strings.Contains(rec.Body.String(), "no Piper ONNX model") {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
		if len(g.Loaded()) != 0 || g.status("piper")["loaded_model"] != nil {
			t.Fatal("failed startup advertised a loaded model")
		}
	}
}

func TestIdleChildExitDoesNotEvictResidentModel(t *testing.T) {
	g := NewGeneration(t.TempDir(), t.TempDir(), "cpu")
	g.limit = 1
	qwen := &modelSlot{id: "qwen", used: time.Now()}
	qwen.Resident = func() bool { return false }
	g.slots["qwen_gguf"] = qwen
	other := &modelSlot{id: "other"}
	other.Resident = func() bool { return true }
	g.slots["other"] = other
	g.evict()
	if loaded := g.Loaded(); len(loaded) != 1 || loaded[0] != "other" {
		t.Fatalf("loaded after child exit: %v", loaded)
	}
	other.Resident = func() bool { return false }
	if g.status("other")["loaded_model"] != nil || len(g.Loaded()) != 0 {
		t.Fatal("idle child still reported as loaded")
	}
}

func TestUnloadTargetsBackendAndDeletionChecksAllUsers(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "voice")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	g := NewGeneration(root, t.TempDir(), "cpu")
	g.limit = 3
	mux := http.NewServeMux()
	store.Register(mux, root, g)
	open := func(name string) func() {
		t.Helper()
		slot := &modelSlot{token: make(chan struct{}, 1)}
		slot.Resident = func() bool { return true }
		g.slots[name] = slot
		_, release, err := g.acquire(t.Context(), slot, "voice")
		if err != nil {
			t.Fatal(err)
		}
		return release
	}
	check := func(method, path, body string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		if w.Code != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, w.Code, w.Body, want)
		}
	}
	open("first")()
	open("second")()
	release := open("active")
	const unload = "/models/unload"
	check("POST", unload, `{"backend":"unknown","model_path":"voice"}`, 404)
	check("POST", unload, `{"backend":"first","model_path":"other"}`, 404)
	check("POST", unload, `{"backend":"active","model_path":"voice"}`, 409)
	check("POST", unload, `{"backend":"first","model_path":"voice"}`, 200)
	check("POST", unload, `{"backend":"first","model_path":"voice"}`, 404)
	check("DELETE", "/models/voice", "", 409)
	if err := os.Rename(dir, filepath.Join(root, "Voice")); err != nil {
		t.Fatal(err)
	}
	check("DELETE", "/models/Voice", "", 409)
	if g.status("second")["loaded_model"] != "voice" {
		t.Fatal("busy deletion evicted another backend")
	}
	release()
	check("DELETE", "/models/Voice", "", 200)
	if len(g.Loaded()) != 0 {
		t.Fatal("deleted directory still reported as loaded")
	}
}

func TestZonos3GuidanceValidation(t *testing.T) {
	g := NewGeneration(t.TempDir(), t.TempDir(), "cpu")
	rt, _ := engine.Lookup("zonos3")
	g.slots["zonos3"] = &modelSlot{Runtime: rt, token: make(chan struct{}, 1)}
	for _, path := range []string{"/generate", "/generate/stream"} {
		for _, params := range []string{`"cfg_scale":1.5`, `"reference_cache_key":"missing","cfg_scale":0`, `"reference_cache_key":"missing","cfg_scale":3.1`} {
			rec := httptest.NewRecorder()
			g.generate(rec, httptest.NewRequest("POST", path, strings.NewReader(`{"backend":"zonos3","text":"Hello",`+params+`}`)))
			if rec.Code != 400 || !strings.Contains(rec.Body.String(), "cfg_scale") {
				t.Errorf("%s %s: %d %s", path, params, rec.Code, rec.Body.String())
			}
		}
	}
}

func TestStreamKeepAlive(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "voice"), 0700); err != nil {
		t.Fatal(err)
	}
	g := NewGeneration(root, t.TempDir(), "cpu")
	slot := &modelSlot{token: make(chan struct{}, 1)}
	slot.Rate = 24000
	g.slots["test"] = slot
	for _, empty := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			rec := httptest.NewRecorder()
			slot.Generate = func(_ context.Context, _ engine.Request, w io.Writer) error {
				time.Sleep(31 * time.Second)
				synctest.Wait()
				if !rec.Flushed || !bytes.Equal(rec.Body.Bytes(), []byte{0, 0, 0, 0}) {
					t.Fatalf("idle stream: flushed=%v body=%x", rec.Flushed, rec.Body.Bytes())
				}
				if empty {
					return nil
				}
				_, err := w.Write([]byte{1, 2})
				time.Sleep(20 * time.Second)
				return err
			}
			if empty {
				defer func() {
					if recover() != http.ErrAbortHandler {
						t.Error("silence alone must not complete a take")
					}
				}()
			}
			g.generate(rec, httptest.NewRequest("POST", "/generate/stream", strings.NewReader(`{"model_path":"voice","backend":"test","text":"hi"}`)))
			if !bytes.Equal(rec.Body.Bytes(), []byte{0, 0, 0, 0, 1, 2}) {
				t.Fatalf("unexpected PCM after first audio: %x", rec.Body.Bytes())
			}
		})
	}
}

func TestGenerationHTTP(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "voice"), 0700); err != nil {
		t.Fatal(err)
	}
	g := NewGeneration(root, t.TempDir(), "cpu")
	g.slots["test"] = &modelSlot{token: make(chan struct{}, 1), Runtime: engine.Runtime{Rate: 22050, Generate: func(_ context.Context, r engine.Request, w io.Writer) error {
		_, err := w.Write([]byte{1, 2, 3, 4})
		return err
	}}}
	for _, tc := range []struct {
		path, params string
		status       int
	}{{"/generate", `,"reference_cache_key":"missing"`, 412}, {"/generate", `,"pitch_shift":13`, 400}, {"/generate", "", 200}, {"/generate/stream", "", 200}} {
		w := httptest.NewRecorder()
		g.generate(w, httptest.NewRequest("POST", tc.path, strings.NewReader(`{"model_path":"voice","backend":"test","text":"hi"`+tc.params+`}`)))
		if w.Code != tc.status {
			t.Fatalf("%d: %s", w.Code, w.Body)
		}
		if tc.status != 200 {
			continue
		}
		if tc.path == "/generate" {
			info, err := audio.ParseWAV(bytes.NewReader(w.Body.Bytes()))
			if err != nil || info.SampleRate != 22050 || w.Body.Len() != 48 {
				t.Fatalf("WAV %+v: %v", info, err)
			}
		} else if !w.Flushed || w.Header().Get("X-Sample-Rate") != "22050" || !bytes.Equal(w.Body.Bytes(), []byte{1, 2, 3, 4}) {
			t.Fatal("stream must flush raw PCM")
		}
	}
}
