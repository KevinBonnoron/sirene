package engine

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

func runCLI(cmd *exec.Cmd, private ...string) error {
	diagnostics := &diagnosticWriter{}
	diagnostics.protect(private...)
	cmd.Stderr = diagnostics
	if cmd.WaitDelay == 0 {
		cmd.WaitDelay = 2 * time.Second
	}
	err := cmd.Run()
	diagnostics.Flush()
	if err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(cmd.Path), err)
	}
	return nil
}

func decodeWAV(ctx context.Context, wav string, rate int, out io.Writer) error {
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error", "-i", wav, "-f", "s16le", "-ac", "1", "-ar", strconv.Itoa(rate), "pipe:1")
	cmd.Stdout = out
	return runCLI(cmd)
}
