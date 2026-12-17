package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/KevinBonnoron/sirene/apps/inference/engine"
	"github.com/KevinBonnoron/sirene/apps/inference/store"
	"github.com/KevinBonnoron/sirene/apps/internal/audio"
)

type modelSlot struct {
	engine.Runtime
	token  chan struct{}
	id     string
	active string
	dir    os.FileInfo
	used   time.Time
}

type Generation struct {
	root, device string
	refs         *references
	mu           sync.Mutex
	slots        map[string]*modelSlot
	backends     []string
	limit        int
}

func NewGeneration(root, cacheDir, device string) *Generation {
	limit, _ := strconv.Atoi(os.Getenv("INFERENCE_MAX_LOADED_MODELS"))
	if limit < 1 {
		limit = 2
	}
	g := &Generation{root: root, device: device, refs: newReferences(cacheDir), limit: limit, slots: map[string]*modelSlot{}, backends: []string{}}
	tools := map[string]string{"qwen_gguf": "tts-server", "omnivoice": "omnivoice-tts", "zonos3": "zonos3-cli", "piper": "espeak-ng", "kokoro": "espeak-ng"}
	for _, name := range engine.Names() {
		if _, err := exec.LookPath(cmp.Or(tools[name], "crispasr")); err != nil {
			continue
		}
		g.backends = append(g.backends, name)
		rt, _ := engine.Lookup(name)
		g.slots[name] = &modelSlot{Runtime: rt, token: make(chan struct{}, 1)}
	}
	return g
}

func (g *Generation) Backends() []string { return g.backends }

func (s *modelSlot) loaded() bool {
	if s.id != "" && s.active == "" && s.Resident != nil && !s.Resident() {
		s.id, s.dir = "", nil
	}
	return s.id != ""
}

func (g *Generation) status(name string) map[string]any {
	g.mu.Lock()
	defer g.mu.Unlock()
	var loaded, device any
	if s := g.slots[name]; s != nil && s.loaded() {
		loaded = s.id
		device = g.device
	}
	return map[string]any{"name": name, "available": g.slots[name] != nil, "loaded_model": loaded, "device": device}
}

func (g *Generation) Loaded() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	ids := []string{}
	for _, s := range g.slots {
		if s.loaded() {
			ids = append(ids, s.id)
		}
	}
	slices.Sort(ids)
	return ids
}

func (s *modelSlot) unload() error {
	if s.active != "" {
		return fmt.Errorf("model %q is generating", s.active)
	}
	s.id, s.dir = "", nil
	if s.Close != nil {
		return s.Close()
	}
	return nil
}

func (g *Generation) Unload(backend, id string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	s := g.slots[backend]
	if s == nil || id == "" || (s.active != id && (!s.loaded() || s.id != id)) {
		return os.ErrNotExist
	}
	return s.unload()
}

func (g *Generation) BeforeDelete(dir os.FileInfo) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, s := range g.slots {
		if s.active != "" && os.SameFile(s.dir, dir) {
			return fmt.Errorf("model %q is generating", s.active)
		}
	}
	for _, s := range g.slots {
		if s.id != "" && os.SameFile(s.dir, dir) {
			if err := s.unload(); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *Generation) Close() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	var err error
	for _, s := range g.slots {
		if s.id != "" || s.active != "" {
			err = errors.Join(err, s.unload())
		}
	}
	return err
}

func (g *Generation) evict() {
	var oldest *modelSlot
	loaded := 0
	for _, s := range g.slots {
		if s.active == "" && !s.loaded() {
			continue
		}
		loaded++
		if s.active == "" && (oldest == nil || s.used.Before(oldest.used)) {
			oldest = s
		}
	}
	if loaded > g.limit && oldest != nil {
		_ = oldest.unload()
	}
}

func (g *Generation) acquire(ctx context.Context, s *modelSlot, id string) (string, func(), error) {
	select {
	case s.token <- struct{}{}:
	case <-ctx.Done():
		return "", nil, ctx.Err()
	}
	dir, unlock, err := store.Acquire(g.root, id)
	if err != nil {
		<-s.token
		return "", nil, err
	}
	defer unlock()
	g.mu.Lock()
	defer g.mu.Unlock()
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		<-s.token
		return "", nil, fmt.Errorf("model %q not installed", id)
	}
	if s.loaded() && s.id != id {
		if err := s.unload(); err != nil {
			<-s.token
			return "", nil, err
		}
	}
	s.active, s.dir = id, st
	g.evict()
	return dir, func() {
		g.mu.Lock()
		s.active = ""
		if s.Resident != nil && s.Resident() {
			s.id, s.used = id, time.Now()
		} else {
			s.id, s.dir = "", nil
		}
		g.evict()
		g.mu.Unlock()
		<-s.token
	}, nil
}

func (g *Generation) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /generate", g.generate)
	mux.HandleFunc("POST /generate/stream", g.generate)
	mux.HandleFunc("POST /transcribe", g.transcribe)
	mux.HandleFunc("GET /cache", g.refs.handle)
	mux.HandleFunc("POST /cache/clear", g.refs.handle)
	mux.HandleFunc("POST /cache/evict", g.refs.handle)
}

type generationRequest struct {
	Backend     string     `json:"backend"`
	Model       string     `json:"model_path"`
	Text        string     `json:"text"`
	Voice       string     `json:"voice_path"`
	Language    string     `json:"language"`
	Instruction string     `json:"instruct_text"`
	Gender      string     `json:"instruct_gender"`
	Speed       float64    `json:"speed"`
	Pitch       float64    `json:"pitch_shift"`
	Noise       *float64   `json:"noise_scale"`
	CFGScale    *float64   `json:"cfg_scale"`
	Seed        *int64     `json:"seed"`
	Key         string     `json:"reference_cache_key"`
	URLs        stringList `json:"reference_audio"`
	Samples     []string   `json:"reference_audio_data"`
	Transcripts stringList `json:"reference_text"`
}

func inferenceError(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"detail": err.Error()})
}

type streamWriter struct {
	http.ResponseWriter
	stop    func()
	started bool
	audio   bool
}

func newStreamWriter(ctx context.Context, w http.ResponseWriter, rate int, cancel context.CancelFunc) *streamWriter {
	w.Header().Set("Content-Type", "audio/pcm")
	w.Header().Set("X-Sample-Rate", strconv.Itoa(rate))
	w.Header().Set("X-Channels", "1")
	w.Header().Set("X-Bits-Per-Sample", "16")
	done := make(chan struct{})
	var wg sync.WaitGroup
	s := &streamWriter{ResponseWriter: w, stop: sync.OnceFunc(func() {
		close(done)
		wg.Wait()
	})}
	wg.Go(func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-ticker.C:
				// One silent PCM16 sample keeps idle proxies open without padding the take appreciably.
				if _, err := s.flush([]byte{0, 0}); err != nil {
					cancel()
					return
				}
			}
		}
	})
	return s
}

func (s *streamWriter) Write(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}
	if !s.audio {
		s.stop()
		s.audio = true
	}
	return s.flush(data)
}

func (s *streamWriter) flush(data []byte) (int, error) {
	s.started = true
	n, err := s.ResponseWriter.Write(data)
	if err == nil {
		err = http.NewResponseController(s.ResponseWriter).Flush()
	}
	return n, err
}

func (s *streamWriter) fail(status int, err error) {
	s.stop()
	if s.started {
		panic(http.ErrAbortHandler)
	}
	inferenceError(s.ResponseWriter, status, err)
}

func (g *Generation) generate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	in := generationRequest{Speed: 1}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<20)).Decode(&in); err != nil {
		inferenceError(w, 400, err)
		return
	}
	s := g.slots[in.Backend]
	if s == nil || s.Generate == nil || strings.TrimSpace(in.Text) == "" || in.Speed < 0.1 || in.Speed > 5 || in.Pitch < -12 || in.Pitch > 12 || in.Noise != nil && (*in.Noise < 0 || *in.Noise > 2) || in.Seed != nil && *in.Seed < 0 {
		inferenceError(w, 400, errors.New("invalid backend, text or synthesis parameters"))
		return
	}
	hasReference := in.Key != "" || len(in.Samples) > 0 || len(in.URLs) > 0
	if in.CFGScale != nil && (in.Backend != "zonos3" || !hasReference || *in.CFGScale < 1 || *in.CFGScale > 3) {
		inferenceError(w, 400, errors.New("cfg_scale requires ZONOS3 voice cloning and a value between 1 and 3"))
		return
	}
	req := engine.Request{Device: g.device, Text: in.Text, Language: cmp.Or(in.Language, "en"), Voice: in.Voice, Instruction: in.Instruction, Seed: in.Seed, NoiseScale: in.Noise, CFGScale: in.CFGScale}
	if strings.Contains(in.Model, "-voice-design-") {
		req.Gender = in.Gender
	}
	if hasReference {
		ref, err := g.refs.prepare(ctx, &in)
		if err != nil {
			if errors.Is(err, errRefMiss) {
				inferenceError(w, 412, err)
			} else {
				inferenceError(w, 400, err)
			}
			return
		}
		defer ref.release()
		req.Reference, req.Transcript = ref.path, ref.text
	}
	var stream *streamWriter
	if r.URL.Path == "/generate/stream" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		stream = newStreamWriter(ctx, w, s.Rate, cancel)
		defer stream.stop()
	}
	dir, release, err := g.acquire(ctx, s, in.Model)
	if err != nil {
		if stream != nil {
			stream.fail(400, err)
		} else {
			inferenceError(w, 400, err)
		}
		return
	}
	defer release()
	req.ModelDir = dir
	if stream != nil {
		if err := synthesize(ctx, s.Runtime, req, in.Speed, in.Pitch, stream); err != nil {
			stream.fail(500, err)
		} else if !stream.audio {
			stream.fail(500, io.ErrUnexpectedEOF)
		}
		return
	}
	out := audio.NewAccumulator(s.Rate)
	if err := synthesize(ctx, s.Runtime, req, in.Speed, in.Pitch, out); err != nil {
		inferenceError(w, 500, err)
		return
	}
	if out.PCMBytes() == 0 {
		inferenceError(w, 500, errors.New("engine returned no audio"))
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	_, _ = w.Write(out.Bytes())
}
