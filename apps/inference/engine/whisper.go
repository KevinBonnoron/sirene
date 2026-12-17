package engine

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func init() { register("whisper", Runtime{Transcribe: transcribe}) }

func transcribe(ctx context.Context, dir, device, wav string) (string, string, error) {
	args := []string{"-m", filepath.Join(dir, "model.bin"), "-l", "auto", "-oj", "-of", wav, "-f", wav}
	if device == "cpu" {
		args = append(args, "-ng")
	}
	cmd := exec.CommandContext(ctx, "crispasr", args...)
	if err := runCLI(cmd); err != nil {
		return "", "", err
	}
	raw, err := os.ReadFile(wav + ".json")
	if err != nil {
		return "", "", err
	}
	var res struct {
		Result struct {
			Language string `json:"language"`
		} `json:"result"`
		Transcription []struct {
			Text string `json:"text"`
		} `json:"transcription"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", "", err
	}
	var text strings.Builder
	for _, seg := range res.Transcription {
		text.WriteString(seg.Text)
	}
	return strings.TrimSpace(text.String()), res.Result.Language, nil
}
