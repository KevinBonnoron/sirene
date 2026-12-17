package main

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestHealthReportsEmptyBackendsAsEmptyList(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	g := NewGeneration(t.TempDir(), t.TempDir(), "cpu")
	rec := httptest.NewRecorder()
	handler(config{}, g, newMonitor(config{}, g), &registration{}).ServeHTTP(rec, httptest.NewRequest("GET", "/health", nil))
	var health map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil {
		t.Fatal(err)
	}
	if got := string(health["backends"]); got != "[]" {
		t.Fatalf("backends = %s, want []", got)
	}
}
