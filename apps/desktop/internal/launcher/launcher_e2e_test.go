package launcher

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

func TestBootstrapEndToEnd(t *testing.T) {
	if os.Getenv("SIRENE_E2E") != "1" {
		t.Skip("set SIRENE_E2E=1 to run")
	}
	worker := filepath.Join(t.TempDir(), "sirene-inference")
	if runtime.GOOS == "windows" {
		worker += ".exe"
	}
	output, err := exec.Command("go", "build", "-o", worker, "../../../inference").CombinedOutput()
	if err != nil {
		t.Fatalf("build inference worker: %v\n%s", err, output)
	}
	t.Setenv("SIRENE_INFERENCE_BINARY", worker)
	t.Setenv("SIRENE_HOME", t.TempDir())
	paths, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	port, err := ReservePort()
	if err != nil {
		t.Fatal(err)
	}
	espeak, err := exec.LookPath("espeak-ng")
	testDiscovery := err == nil && runtime.GOOS != "windows"
	if testDiscovery {
		if err := os.Symlink(espeak, filepath.Join(filepath.Dir(worker), "espeak-ng")); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", t.TempDir())
	}
	addr := fmt.Sprintf("http://127.0.0.1:%d/health", port.Port())
	proc, err := Bootstrap(ctx, paths, port, t.Logf, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Stop()
	if testDiscovery {
		resp, err := http.Get(addr)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var health struct{ Backends []string }
		if err := json.NewDecoder(resp.Body).Decode(&health); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(health.Backends, "piper") {
			t.Fatalf("worker did not discover adjacent espeak-ng: %v", health.Backends)
		}
	}
}
