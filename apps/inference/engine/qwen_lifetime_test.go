package engine

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	qwenTestRole     = "SIRENE_QWEN_TEST_ROLE"
	qwenTestPortFile = "SIRENE_QWEN_TEST_PORTFILE"
	qwenTestMarker   = "qwen-test-stderr-marker"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestQwenLifetimeHelper(t *testing.T) {
	switch os.Getenv(qwenTestRole) {
	case "server":
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(os.Stderr, qwenTestMarker)
		port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
		if err := os.WriteFile(os.Getenv(qwenTestPortFile), []byte(port), 0o600); err != nil {
			t.Fatal(err)
		}
		go func() {
			for {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				conn.Close()
			}
		}()
		time.Sleep(time.Minute)
	case "worker":
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		os.Setenv(qwenTestRole, "server")
		cmd, release, err := startQwenProcess(exe, []string{"-test.run=^TestQwenLifetimeHelper$"}, struct{ io.Writer }{os.Stderr})
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		t.Fatalf("server exited before worker: %v", cmd.Wait())
	}
}

func awaitQwenPort(t *testing.T, portFile string) string {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(portFile); err == nil && len(data) > 0 {
			return "127.0.0.1:" + string(data)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("fake tts-server did not start")
	return ""
}

func qwenReachable(addr string) bool {
	conn, err := net.DialTimeout("tcp4", addr, 200*time.Millisecond)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func awaitQwenGone(t *testing.T, addr string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if !qwenReachable(addr) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("tts-server outlived its worker")
}

func TestQwenServerDiesWithKilledWorker(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	portFile := filepath.Join(t.TempDir(), "port")
	stderr := &syncBuffer{}
	worker := exec.Command(exe, "-test.run=^TestQwenLifetimeHelper$")
	worker.Env = append(os.Environ(), qwenTestRole+"=worker", qwenTestPortFile+"="+portFile)
	worker.Stderr = stderr
	if err := worker.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = worker.Process.Kill() })
	addr := awaitQwenPort(t, portFile)
	if !qwenReachable(addr) {
		t.Fatal("fake tts-server is not serving")
	}
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(stderr.String(), qwenTestMarker) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(stderr.String(), qwenTestMarker) {
		t.Fatalf("tts-server stderr was not forwarded: %q", stderr.String())
	}
	if err := worker.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = worker.Wait()
	awaitQwenGone(t, addr)
}

func TestQwenReleaseStopsServer(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	portFile := filepath.Join(t.TempDir(), "port")
	t.Setenv(qwenTestRole, "server")
	t.Setenv(qwenTestPortFile, portFile)
	cmd, release, err := startQwenProcess(exe, []string{"-test.run=^TestQwenLifetimeHelper$"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	t.Cleanup(release)
	addr := awaitQwenPort(t, portFile)
	release()
	select {
	case <-exited:
	case <-time.After(15 * time.Second):
		t.Fatal("release did not stop the process")
	}
	awaitQwenGone(t, addr)
}

func TestQwenResidentConcurrentWithStop(t *testing.T) {
	q := &qwenRuntime{}
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for range 4 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					q.resident()
				}
			}
		})
	}
	defer func() {
		close(stop)
		wg.Wait()
	}()
	for range 200 {
		done := make(chan struct{})
		p := &qwenProcess{release: func() { close(done) }, done: done}
		q.process.Store(p)
		if !q.resident() {
			t.Fatal("stored live process is not resident")
		}
		q.stop(p)
		if q.resident() {
			t.Fatal("stopped process is still resident")
		}
	}
}
