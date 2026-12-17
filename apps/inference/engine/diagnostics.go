package engine

import (
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
)

const (
	maxDiagnosticLine = 4096
	redactedLine      = "[redacted: line contains request text]"
)

var diagnosticSink atomic.Pointer[func(string)]

// SetDiagnosticSink receives sanitized, bounded lines of native engine stderr. nil disables it.
func SetDiagnosticSink(sink func(line string)) {
	if sink == nil {
		diagnosticSink.Store(nil)
		return
	}
	diagnosticSink.Store(&sink)
}

type diagnosticWriter struct {
	mu       sync.Mutex
	line     []byte
	skipping bool
	private  []string
	stderr   io.Writer
}

func (d *diagnosticWriter) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, b := range p {
		if b == '\n' || b == '\r' {
			d.flush()
			continue
		}
		if d.skipping {
			continue
		}
		if len(d.line) == maxDiagnosticLine {
			d.deliver(append(d.line, "…"...))
			d.line, d.skipping = d.line[:0], true
			continue
		}
		d.line = append(d.line, b)
	}
	return len(p), nil
}

func (d *diagnosticWriter) Flush() {
	d.mu.Lock()
	d.flush()
	d.mu.Unlock()
}

func (d *diagnosticWriter) flush() {
	if len(d.line) > 0 {
		d.deliver(d.line)
		d.line = d.line[:0]
	}
	d.skipping = false
}

func (d *diagnosticWriter) deliver(line []byte) {
	text := strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(string(line), "\uFFFD")))
	if text == "" {
		return
	}
	if len(d.private) > 0 {
		line := fold(text)
		for _, fragment := range d.private {
			if strings.Contains(line, fragment) {
				text = redactedLine
				break
			}
		}
	}
	stderr := d.stderr
	if stderr == nil {
		stderr = os.Stderr
	}
	_, _ = io.WriteString(stderr, text+"\n")
	if sink := diagnosticSink.Load(); sink != nil {
		(*sink)(text)
	}
}

func (d *diagnosticWriter) protect(values ...string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.private = nil
	for _, value := range values {
		for _, part := range strings.FieldsFunc(value, func(r rune) bool { return strings.ContainsRune("\r\n.!?;，、。！？；", r) }) {
			words := strings.Fields(fold(part))
			if len(words) > 0 {
				d.private = append(d.private, strings.Join(words[:min(4, len(words))], " "))
			}
		}
	}
}

func fold(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ")
}
