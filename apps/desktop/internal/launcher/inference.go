package launcher

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

type logWriter struct {
	logf func(string, ...any)
}

func (w logWriter) Write(b []byte) (int, error) {
	w.logf("%s", string(b))
	return len(b), nil
}

type Process struct {
	cmd  *exec.Cmd
	done chan struct{}
	mu   sync.Mutex
	err  error
}

func (p *Process) Stop() {
	if p == nil || p.cmd.Process == nil {
		return
	}
	terminate(p.cmd)
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}

func (p *Process) Wait() error {
	<-p.done
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.err
}

type Reservation struct {
	listener net.Listener
}

func ReservePort() (*Reservation, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	return &Reservation{listener: l}, nil
}

func (r *Reservation) Port() int {
	return r.listener.Addr().(*net.TCPAddr).Port
}

func (r *Reservation) Release() {
	if r.listener != nil {
		r.listener.Close()
		r.listener = nil
	}
}

func prependPaths(dirs []string, existing string) string {
	if existing != "" {
		dirs = append(dirs, existing)
	}
	return strings.Join(dirs, string(os.PathListSeparator))
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func Start(ctx context.Context, p Paths, port *Reservation, logf func(string, ...any)) (*Process, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	native := filepath.Join(filepath.Dir(executable), "native")
	bin := filepath.Join(native, "bin")
	lib := filepath.Join(native, "lib")
	name := "sirene-inference"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	worker := os.Getenv("SIRENE_INFERENCE_BINARY")
	override := worker != ""
	if override {
		worker, err = exec.LookPath(worker)
		if err != nil {
			return nil, err
		}
		worker, err = filepath.Abs(worker)
		if err != nil {
			return nil, err
		}
	} else {
		worker = filepath.Join(bin, name)
		if _, err := os.Stat(worker); os.IsNotExist(err) {
			worker, err = exec.LookPath(name)
			if err != nil {
				return nil, fmt.Errorf("inference worker not found in %s or PATH: %w", bin, err)
			}
		}
	}
	device := os.Getenv("SIRENE_INFERENCE_DEVICE")
	if device == "" {
		device = "cpu"
		if override {
			device = detectDevice(ctx)
		}
	}
	logf("inference device: %s", device)
	cmd := exec.Command(worker)
	tools := []string{bin}
	libraries := []string{lib}
	data := filepath.Join(native, "share", "espeak-ng-data")
	if override {
		dir := filepath.Dir(worker)
		tools = []string{dir, bin}
		prefix := dir
		if filepath.Base(dir) == "bin" {
			prefix = filepath.Dir(dir)
		}
		libraries = []string{dir, filepath.Join(prefix, "lib"), lib}
		if local := filepath.Join(prefix, "share", "espeak-ng-data"); isDir(local) {
			data = local
		}
	}
	if runtime.GOOS == "windows" {
		tools = append(tools, libraries...)
	}
	libVar := "LD_LIBRARY_PATH"
	if runtime.GOOS == "darwin" {
		libVar = "DYLD_LIBRARY_PATH"
	}
	cmd.Env = append(os.Environ(),
		"PATH="+prependPaths(tools, os.Getenv("PATH")),
		libVar+"="+prependPaths(libraries, os.Getenv(libVar)),
		"INFERENCE_HOST=127.0.0.1",
		"INFERENCE_PORT="+strconv.Itoa(port.Port()),
		"ESPEAK_DATA_PATH="+data,
		"INFERENCE_MODELS_PATH="+p.Models,
		"INFERENCE_CACHE_DIR="+filepath.Join(p.Cache, "prompts"),
		"INFERENCE_DEVICE="+device,
		"INFERENCE_AUTH_TOKEN=",
		"INFERENCE_ALLOW_NO_AUTH=true",
	)
	cmd.Stdout = logWriter{logf}
	cmd.Stderr = logWriter{logf}
	setProcessGroup(cmd)
	port.Release()
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	proc := &Process{cmd: cmd, done: make(chan struct{})}
	go func() {
		err := cmd.Wait()
		proc.mu.Lock()
		proc.err = err
		proc.mu.Unlock()
		close(proc.done)
	}()
	go func() {
		select {
		case <-ctx.Done():
			proc.Stop()
		case <-proc.done:
		}
	}()
	return proc, nil
}

const (
	StageStarting = "starting"
	StageReady    = "ready"
)

func Bootstrap(ctx context.Context, p Paths, port *Reservation, logf func(string, ...any), stage func(string)) (*Process, error) {
	defer port.Release()
	stage(StageStarting)
	number := port.Port()
	proc, err := Start(ctx, p, port, logf)
	if err != nil {
		return nil, err
	}
	logf("inference worker starting on port %d", number)
	healthCtx, stopHealth := context.WithCancel(ctx)
	defer stopHealth()
	healthy := make(chan error, 1)
	go func() {
		healthy <- WaitHealthy(healthCtx, fmt.Sprintf("http://127.0.0.1:%d/health", number), 5*time.Minute)
	}()
	select {
	case err := <-healthy:
		if err != nil {
			proc.Stop()
			return nil, err
		}
	case <-proc.done:
		if err := proc.Wait(); err != nil {
			return nil, fmt.Errorf("inference worker exited before becoming healthy: %w", err)
		}
		return nil, errors.New("inference worker exited before becoming healthy")
	}
	logf("inference worker ready")
	stage(StageReady)
	return proc, nil
}

func WaitHealthy(ctx context.Context, url string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 2 * time.Second}
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		res, err := client.Get(url)
		if err == nil {
			res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("%s did not become healthy within %s", url, timeout)
}
