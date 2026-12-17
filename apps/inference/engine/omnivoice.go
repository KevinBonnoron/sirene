package engine

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

func init() {
	register("omnivoice", Runtime{Rate: 24000, Generate: generateOmniVoice})
}

func generateOmniVoice(ctx context.Context, req Request, out io.Writer) error {
	dir, err := os.MkdirTemp("", "sirene-omnivoice-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	wav := filepath.Join(dir, "output.wav")
	device := "CPU"
	if req.Device == "cuda" {
		device = "CUDA0"
	}
	args := []string{"--model", filepath.Join(req.ModelDir, "omnivoice-base-Q8_0.gguf"), "--codec", filepath.Join(req.ModelDir, "omnivoice-tokenizer-F32.gguf"), "--device", device, "-o", wav}
	if req.Language != "" && req.Language != "auto" {
		lang, _, _ := strings.Cut(req.Language, "-")
		args = append(args, "--lang", lang)
	}
	if req.Reference != "" {
		if strings.TrimSpace(req.Transcript) == "" {
			return fmt.Errorf("omnivoice requires a transcript for voice cloning")
		}
		transcript := filepath.Join(dir, "reference.txt")
		if err := os.WriteFile(transcript, []byte(req.Transcript), 0600); err != nil {
			return err
		}
		args = append(args, "--ref-wav", req.Reference, "--ref-text", transcript)
	}
	if req.Instruction != "" {
		args = append(args, "--instruct", req.Instruction)
	}
	if req.Seed != nil {
		args = append(args, "--seed", strconv.FormatInt(*req.Seed, 10))
	}
	cmd := exec.CommandContext(ctx, "omnivoice-tts", args...)
	cmd.Stdin = strings.NewReader(req.Text)
	if err := runCLI(cmd, req.Text, req.Transcript, req.Instruction); err != nil {
		return err
	}
	return decodeWAV(ctx, wav, 24000, out)
}
