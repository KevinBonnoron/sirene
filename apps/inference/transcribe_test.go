package main

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestInvalidTranscriptionDoesNotUnloadWarmModel(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("requires ffmpeg")
	}
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "other"), 0700); err != nil {
		t.Fatal(err)
	}
	g := NewGeneration(root, t.TempDir(), "cpu")
	s := &modelSlot{id: "warm", token: make(chan struct{}, 1)}
	s.Resident = func() bool { return true }
	g.slots["whisper"] = s
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err := form.WriteField("model_path", "other"); err != nil {
		t.Fatal(err)
	}
	part, err := form.CreateFormFile("audio", "bad.wav")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(part, "not audio"); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/transcribe", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	rec := httptest.NewRecorder()
	g.transcribe(rec, req)
	if rec.Code != 400 || g.status("whisper")["loaded_model"] != "warm" {
		t.Fatalf("bad audio: status=%d, resident=%q", rec.Code, s.id)
	}
}
