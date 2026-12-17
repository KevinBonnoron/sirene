package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestRegistrationFailureKeepsRemoteDetailsOutOfHealth(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		json.NewEncoder(w).Encode(map[string]string{"message": "denied\r\n\x1bworker-secret registration-secret " + strings.Repeat("語", 1000)})
	}))
	defer server.Close()
	t.Setenv("SIRENE_URL", server.URL)
	t.Setenv("SIRENE_REGISTRATION_TOKEN", "registration-secret")
	t.Setenv("INFERENCE_PUBLIC_URL", "https://worker.example.com")
	var logs bytes.Buffer
	old := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(old)
	var reg registration
	reg.run(t.Context(), "worker-secret")
	if got := reg.snapshot(); got.Status != "failed" || got.Error != "HTTP 403" {
		t.Fatalf("public registration status: %+v", got)
	}
	line := strings.TrimSuffix(logs.String(), "\n")
	if !strings.Contains(line, "denied") || strings.Contains(line, "secret") || strings.ContainsAny(line, "\r\n\x1b") || len(line) > 600 || !utf8.ValidString(line) {
		t.Fatalf("unsafe registration log: %q", line)
	}
}

func TestRegistrationRedirects(t *testing.T) {
	t.Setenv("SIRENE_REGISTRATION_TOKEN", "registration")
	t.Setenv("INFERENCE_PUBLIC_URL", "https://worker.example.com")
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("registration request left the Sirene origin")
		w.WriteHeader(http.StatusForbidden)
	}))
	defer other.Close()
	for _, tc := range []struct {
		name, location, status string
		code                   int
	}{
		{"direct", "", "registered", 0},
		{"same origin", "/register", "registered", 307},
		{"temporary off origin", other.URL, "failed", 307},
		{"permanent off origin", other.URL, "failed", 308},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.location != "" && r.URL.Path != "/register" {
					http.Redirect(w, r, tc.location, tc.code)
					return
				}
				var body struct{ AuthToken string }
				if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer registration" || json.NewDecoder(r.Body).Decode(&body) != nil || body.AuthToken != "worker" {
					t.Error("registration did not preserve the credentials on the configured origin")
				}
				w.Write([]byte(`{"id":"local"}`))
			}))
			defer server.Close()
			t.Setenv("SIRENE_URL", server.URL)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			var reg registration
			reg.run(ctx, "worker")
			if got := reg.snapshot(); got.Status != tc.status {
				t.Fatalf("registration: %+v, want %s", got, tc.status)
			}
		})
	}
}
