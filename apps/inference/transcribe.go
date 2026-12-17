package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
)

func (g *Generation) transcribe(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 100<<20)
	f, _, err := r.FormFile("audio")
	if err != nil {
		inferenceError(w, 400, err)
		return
	}
	defer f.Close()
	s := g.slots["whisper"]
	if s == nil {
		inferenceError(w, 503, errors.New("Whisper not available"))
		return
	}
	tmp, err := os.MkdirTemp("", "sirene-stt-*")
	if err != nil {
		inferenceError(w, 500, err)
		return
	}
	defer os.RemoveAll(tmp)
	wav := filepath.Join(tmp, "input.wav")
	if err := normalizeUpload(r.Context(), f, wav); err != nil {
		inferenceError(w, 400, err)
		return
	}
	dir, release, err := g.acquire(r.Context(), s, r.FormValue("model_path"))
	if err != nil {
		inferenceError(w, 400, err)
		return
	}
	defer release()
	text, lang, err := s.Transcribe(r.Context(), dir, g.device, wav)
	if err != nil {
		inferenceError(w, 500, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"text": text, "language": lang})
}

func normalizeUpload(ctx context.Context, src io.Reader, wav string) error {
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error", "-protocol_whitelist", "pipe", "-i", "pipe:0", "-vn", "-ar", "16000", "-ac", "1", "-fs", "536870912", wav)
	cmd.Stdin = src
	return cmd.Run()
}
