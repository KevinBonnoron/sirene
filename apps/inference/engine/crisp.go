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

// Keep in sync with presetVoices of voxtral-4b-tts-native in apps/server/internal/catalog/models.json.
var voxtralVoices = map[string]struct{}{
	"casual_female": {}, "casual_male": {}, "neutral_female": {}, "neutral_male": {}, "cheerful_female": {},
	"fr_female": {}, "fr_male": {}, "de_female": {}, "de_male": {}, "es_female": {}, "es_male": {},
	"it_female": {}, "it_male": {}, "pt_female": {}, "pt_male": {}, "nl_female": {}, "nl_male": {},
	"hi_female": {}, "hi_male": {}, "ar_male": {},
}

func init() {
	register("chatterbox_native", Runtime{Rate: 24000, Generate: crispGenerate("chatterbox")})
	register("cosyvoice_native", Runtime{Rate: 24000, Generate: crispGenerate("cosyvoice3-tts")})
	register("voxtral_native", Runtime{Rate: 24000, Generate: crispGenerate("voxtral-tts")})
}

func crispGenerate(backend string) func(context.Context, Request, io.Writer) error {
	return func(ctx context.Context, req Request, out io.Writer) error {
		var model string
		var args []string
		switch backend {
		case "chatterbox", "cosyvoice3-tts":
			if req.Reference == "" {
				return fmt.Errorf("%s requires a reference recording", backend)
			}
			if os.Getenv("INFERENCE_REFERENCE_RIGHTS_CONFIRMED") != "true" {
				return fmt.Errorf("voice cloning requires consent: set INFERENCE_REFERENCE_RIGHTS_CONFIRMED=true to confirm you have rights to use the reference voice")
			}
			args = append(args, "--voice", req.Reference, "--i-have-rights")
			if backend == "chatterbox" {
				model = "chatterbox-v3-t3-q8_0.gguf"
				args = append(args, "--codec-model", filepath.Join(req.ModelDir, "chatterbox-v3-s3gen-q8_0.gguf"))
			} else {
				if req.Transcript == "" {
					return fmt.Errorf("cosyvoice native requires an exact transcript of the reference recording")
				}
				model = "cosyvoice3-llm-q4_k.gguf"
				args = append(args, "--codec-model", filepath.Join(req.ModelDir, "cosyvoice3-flow-q8_0.gguf"), "--ref-text", req.Transcript)
			}
		case "voxtral-tts":
			if req.Reference != "" {
				return fmt.Errorf("voxtral native supports preset voices only")
			}
			model = "voxtral-4b-tts-q4_k.gguf"
			if req.Voice != "" {
				if _, ok := voxtralVoices[req.Voice]; !ok {
					return fmt.Errorf("voxtral native: unknown preset voice %q", req.Voice)
				}
				args = append(args, "--voice", req.Voice)
			}
		}
		dir, err := os.MkdirTemp("", "sirene-crisp-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		wav := filepath.Join(dir, "output.wav")
		args = append(args, "--backend", backend, "-m", filepath.Join(req.ModelDir, model), "--cache-dir", req.ModelDir, "--tts", req.Text, "--tts-output", wav)
		if req.Device == "cpu" {
			args = append(args, "--no-gpu")
		} else if req.Device == "cuda" {
			args = append(args, "--gpu-backend", "cuda")
		}
		if req.Language != "" {
			args = append(args, "-l", strings.SplitN(req.Language, "-", 2)[0])
		}
		if req.Seed != nil {
			args = append(args, "--seed", strconv.FormatInt(*req.Seed, 10))
		}
		if err := runCLI(exec.CommandContext(ctx, "crispasr", args...), req.Text, req.Transcript); err != nil {
			return err
		}
		return decodeWAV(ctx, wav, 24000, out)
	}
}
