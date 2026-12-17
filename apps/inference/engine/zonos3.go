package engine

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
)

func init() {
	register("zonos3", Runtime{Rate: 44100, Generate: generateZonos3})
}

func generateZonos3(ctx context.Context, req Request, out io.Writer) error {
	dir, err := os.MkdirTemp("", "sirene-zonos3-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	wav := filepath.Join(dir, "output.wav")
	args := []string{filepath.Join(req.ModelDir, "gguf", "backbone-ptq.gguf"), "--tts", req.Text, wav}
	if req.Device == "cuda" {
		args = append(args, "--gpu")
	} else {
		args = append(args, "--cpu")
	}
	if req.Reference != "" {
		scale := 1.5
		if req.CFGScale != nil {
			scale = *req.CFGScale
		}
		args = append(args, "--clone", req.Reference, "--speaker-mode", "reference", "--cfg-scale", strconv.FormatFloat(scale, 'f', -1, 64))
	}
	if req.Seed != nil {
		args = append(args, "--seed", strconv.FormatInt(*req.Seed, 10))
	}
	if err := runCLI(exec.CommandContext(ctx, "zonos3-cli", args...), req.Text); err != nil {
		return err
	}
	return decodeWAV(ctx, wav, 44100, out)
}
