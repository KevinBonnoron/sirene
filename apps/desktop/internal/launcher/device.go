package launcher

import (
	"context"
	"os/exec"
	"time"
)

// Long enough for a driver that is present, short enough not to stall the launch when one
// is installed but wedged.
const probeTimeout = 3 * time.Second

func DetectDevice(ctx context.Context, lookPath func(string) (string, error), run func(context.Context, string) error) string {
	if _, err := lookPath("nvidia-smi"); err != nil {
		return "cpu"
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	// Being on PATH proves a package was installed, not that a card answers.
	if err := run(ctx, "nvidia-smi"); err != nil {
		return "cpu"
	}
	return "cuda"
}

func detectDevice(ctx context.Context) string {
	return DetectDevice(ctx, exec.LookPath, func(ctx context.Context, name string) error {
		return exec.CommandContext(ctx, name, "-L").Run()
	})
}
