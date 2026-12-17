package engine

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type qwenFake struct {
	mu       sync.Mutex
	requests []string
	handler  func(w http.ResponseWriter, r *http.Request)
}

func (f *qwenFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.Method+" "+r.URL.Path)
	f.mu.Unlock()
	f.handler(w, r)
}

func qwenWithFake(t *testing.T, handler func(w http.ResponseWriter, r *http.Request)) (*qwenRuntime, *qwenFake, Request) {
	t.Helper()
	fake := &qwenFake{handler: handler}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	reference := filepath.Join(t.TempDir(), "ref.wav")
	if err := os.WriteFile(reference, []byte("RIFF"), 0o600); err != nil {
		t.Fatal(err)
	}
	req := Request{ModelDir: "model", Device: "cpu", Text: "hello", Reference: reference, Transcript: "hi"}
	q := &qwenRuntime{client: server.Client()}
	done := make(chan struct{})
	q.process.Store(&qwenProcess{release: sync.OnceFunc(func() { close(done) }), done: done, diagnostics: &diagnosticWriter{}, url: server.URL, alias: "alias", model: req.ModelDir, device: req.Device})
	return q, fake, req
}

func TestQwenKeepsServerOnClientRejection(t *testing.T) {
	tests := []struct {
		name        string
		reference   bool
		failPath    string
		wantDeleted bool
	}{
		{"speech", false, "/v1/audio/speech", false},
		{"speech with reference", true, "/v1/audio/speech", true},
		{"registration", true, "/v1/audio/voices", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q, fake, req := qwenWithFake(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == tt.failPath && r.Method == http.MethodPost {
					http.Error(w, "bad request", http.StatusUnprocessableEntity)
					return
				}
				_, _ = w.Write([]byte("pcm"))
			})
			if !tt.reference {
				req.Reference = ""
			}
			err := q.generate(context.Background(), req, io.Discard)
			if err == nil || !strings.Contains(err.Error(), "422") {
				t.Fatalf("want 422 error, got %v", err)
			}
			if !q.resident() {
				t.Fatal("client rejection stopped the resident server")
			}
			deleted := false
			fake.mu.Lock()
			for _, r := range fake.requests {
				deleted = deleted || strings.HasPrefix(r, "DELETE /v1/audio/voices/")
			}
			fake.mu.Unlock()
			if deleted != tt.wantDeleted {
				t.Fatalf("deleted voice = %v, want %v (%q)", deleted, tt.wantDeleted, fake.requests)
			}
		})
	}
}

func TestQwenStopsServerWhenCleanupFailsAfterRejection(t *testing.T) {
	q, _, req := qwenWithFake(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodDelete:
			http.Error(w, "gone", http.StatusNotFound)
		case r.URL.Path == "/v1/audio/speech":
			http.Error(w, "bad", http.StatusBadRequest)
		}
	})
	err := q.generate(context.Background(), req, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "400") {
		t.Fatalf("want the speech rejection, got %v", err)
	}
	if q.resident() {
		t.Fatal("server with a leaked reference voice is still resident")
	}
}

func TestQwenStopsServerOnBrokenResponses(t *testing.T) {
	tests := []struct {
		name    string
		handler func(w http.ResponseWriter, r *http.Request)
	}{
		{"server error", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/audio/speech" {
				http.Error(w, "boom", http.StatusInternalServerError)
			}
		}},
		{"registration server error", func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && r.URL.Path == "/v1/audio/voices" {
				http.Error(w, "boom", http.StatusBadGateway)
			}
		}},
		{"dropped connection", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/audio/speech" {
				conn, _, _ := w.(http.Hijacker).Hijack()
				conn.Close()
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q, _, req := qwenWithFake(t, tt.handler)
			if err := q.generate(context.Background(), req, io.Discard); err == nil {
				t.Fatal("expected error")
			}
			if q.resident() {
				t.Fatal("broken server is still resident")
			}
		})
	}
}

func TestQwenStopsServerOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	q, _, req := qwenWithFake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/audio/speech" {
			cancel()
		}
	})
	err := q.generate(ctx, req, io.Discard)
	if err == nil || qwenRejected(err) {
		t.Fatalf("want a transport error, got %v", err)
	}
	if q.resident() {
		t.Fatal("cancelled request left the server resident")
	}
}
