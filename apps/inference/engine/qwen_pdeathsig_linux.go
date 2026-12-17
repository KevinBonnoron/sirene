package engine

import (
	"io"
	"os/exec"
	"runtime"
	"sync"
	"syscall"
	"time"
)

func startQwenProcess(binary string, args []string, out io.Writer) (*exec.Cmd, func(), error) {
	cmd := exec.Command(binary, args...)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 2 * time.Second
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	started := make(chan error)
	stop := make(chan struct{})
	go func() {
		// Linux ties Pdeathsig to the thread that forks, not to the worker process.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		err := cmd.Start()
		started <- err
		if err == nil {
			<-stop
			_ = cmd.Process.Kill()
		}
	}()
	if err := <-started; err != nil {
		return nil, nil, err
	}
	return cmd, sync.OnceFunc(func() { close(stop) }), nil
}
