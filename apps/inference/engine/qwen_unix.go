//go:build !windows && !linux

package engine

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

const qwenSupervisorEnv = "SIRENE_QWEN_SUPERVISOR"

// macOS has no parent-death signal. EOF on the worker's pipe survives even SIGKILL.
func init() {
	if os.Getenv(qwenSupervisorEnv) == "1" && len(os.Args) > 2 && os.Args[1] == "--supervise-qwen" {
		os.Exit(superviseQwen(os.Args[2:]))
	}
}

func superviseQwen(args []string) int {
	os.Unsetenv(qwenSupervisorEnv)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "qwen supervisor: %v\n", err)
		return 127
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	orphaned := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		close(orphaned)
	}()
	select {
	case err := <-done:
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() > 0 {
			return exit.ExitCode()
		}
		if err != nil {
			return 1
		}
		return 0
	case <-orphaned:
	case <-signals:
	}
	_ = cmd.Process.Kill()
	<-done
	return 1
}

func startQwenProcess(binary string, args []string, out io.Writer) (*exec.Cmd, func(), error) {
	self, err := os.Executable()
	if err != nil {
		return nil, nil, fmt.Errorf("locate worker: %w", err)
	}
	cmd := exec.Command(self, append([]string{"--supervise-qwen", binary}, args...)...)
	cmd.Env = append(os.Environ(), qwenSupervisorEnv+"=1")
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 2 * time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	return cmd, sync.OnceFunc(func() { _ = stdin.Close() }), nil
}
