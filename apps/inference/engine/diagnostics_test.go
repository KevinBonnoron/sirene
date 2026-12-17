package engine

import (
	"bytes"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
)

func captureDiagnostics(t *testing.T) func() []string {
	t.Helper()
	var mu sync.Mutex
	var lines []string
	SetDiagnosticSink(func(line string) {
		mu.Lock()
		lines = append(lines, line)
		mu.Unlock()
	})
	t.Cleanup(func() { SetDiagnosticSink(nil) })
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(lines)
	}
}

func TestDiagnosticWriterSplitsLinesAcrossWrites(t *testing.T) {
	lines := captureDiagnostics(t)
	w := &diagnosticWriter{}
	_, _ = w.Write([]byte("first\r\nsec"))
	_, _ = w.Write([]byte("ond\n\n\x1b[0mthird\x00 done"))
	if got := lines(); !slices.Equal(got, []string{"first", "second"}) {
		t.Fatalf("before flush: %q", got)
	}
	w.Flush()
	if got := lines(); !slices.Equal(got, []string{"first", "second", "[0mthird  done"}) {
		t.Fatalf("after flush: %q", got)
	}
}

func TestDiagnosticWriterBoundsLongLines(t *testing.T) {
	lines := captureDiagnostics(t)
	w := &diagnosticWriter{}
	_, _ = w.Write([]byte(strings.Repeat("x", 3*maxDiagnosticLine) + "\nnext\n"))
	got := lines()
	if len(got) != 2 || got[1] != "next" || len(got[0]) > maxDiagnosticLine+len("…") {
		t.Fatalf("lines: %d", len(got))
	}
}

func TestDiagnosticsRedactOnlyTheirOwnProcess(t *testing.T) {
	lines := captureDiagnostics(t)
	w := &diagnosticWriter{}
	w.protect("The quick brown fox jumps over the lazy dog. Another sentence follows here.")
	_, _ = w.Write([]byte("tts: THE quick, brown fox jumps\nanother sentence follows here again\nloaded model in 1.2s\n"))
	other := &diagnosticWriter{}
	_, _ = other.Write([]byte("tts: the quick brown fox jumps\n"))
	want := []string{redactedLine, redactedLine, "loaded model in 1.2s", "tts: the quick brown fox jumps"}
	if got := lines(); !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestProtectRedactsShortAndUnspacedText(t *testing.T) {
	lines := captureDiagnostics(t)
	w := &diagnosticWriter{}
	w.protect("Hello", "你好，世界今天天气很好")
	_, _ = w.Write([]byte("say hello now\n世界今天天气很好 done\nprogress 50%\n"))
	if got := lines(); !slices.Equal(got, []string{redactedLine, redactedLine, "progress 50%"}) {
		t.Fatalf("got %q", got)
	}
}

func TestRunCLIRoutesStderr(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh unavailable")
	}
	lines := captureDiagnostics(t)
	err = runCLI(exec.Command(sh, "-c", "echo 'tts: synthesize this private sentence' >&2; echo 'warning: slow' >&2; printf 'no newline' >&2; exit 3"), "synthesize this private sentence")
	if err == nil {
		t.Fatal("expected exit error")
	}
	if got := lines(); !slices.Equal(got, []string{redactedLine, "warning: slow", "no newline"}) {
		t.Fatalf("got %q", got)
	}
}

func TestDiagnosticStderrReceivesOnlySanitizedLines(t *testing.T) {
	for _, withSink := range []bool{true, false} {
		var lines func() []string
		if withSink {
			lines = captureDiagnostics(t)
		} else {
			SetDiagnosticSink(nil)
		}
		stderr := &bytes.Buffer{}
		w := &diagnosticWriter{stderr: stderr}
		w.protect("synthesize this private sentence", "tok-123")
		_, _ = w.Write([]byte("tts: synth"))
		_, _ = w.Write([]byte("esize this private sentence now\r\nkey tok"))
		_, _ = w.Write([]byte("-123\nok\x00line\n\x07\n\x1b"))
		w.Flush()
		want := redactedLine + "\n" + redactedLine + "\nok line\n"
		if got := stderr.String(); got != want {
			t.Fatalf("sink=%v: stderr %q, want %q", withSink, got, want)
		}
		if withSink {
			if got := lines(); !slices.Equal(got, []string{redactedLine, redactedLine, "ok line"}) {
				t.Fatalf("sink lines: %q", got)
			}
		}
	}
}

func TestDiagnosticStderrBoundsLongLines(t *testing.T) {
	stderr := &bytes.Buffer{}
	w := &diagnosticWriter{stderr: stderr}
	_, _ = w.Write([]byte(strings.Repeat("x", 2*maxDiagnosticLine)))
	_, _ = w.Write([]byte("\nnext\n"))
	want := strings.Repeat("x", maxDiagnosticLine) + "…\nnext\n"
	if got := stderr.String(); got != want {
		t.Fatalf("stderr length %d, want %d", len(got), len(want))
	}
}
