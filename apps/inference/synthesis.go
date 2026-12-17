package main

import (
	"context"
	"fmt"
	"io"
	"math"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"github.com/KevinBonnoron/sirene/apps/inference/engine"
)

var tags = regexp.MustCompile(`(?is)<prosody\b([^>]*)>(.*?)</prosody>|\[\s*(pause|long pause)\s*\]`)
var rateAttr = regexp.MustCompile(`(?i)\brate=["']([^"']+)["']`)
var toneAttr = regexp.MustCompile(`(?i)\btone=["']([^"']+)["']`)

var toneInstructions = map[string]string{
	"angry":       "Speak in an angry, furious tone.",
	"sad":         "Speak in a sad, sorrowful tone.",
	"happy":       "Speak in a happy, cheerful tone.",
	"excited":     "Speak in an excited, enthusiastic tone.",
	"embarrassed": "Speak in an embarrassed, flustered tone.",
	"whispering":  "Speak in a soft whisper.",
	"soft":        "Speak in a soft, gentle tone.",
	"breathy":     "Speak in a breathy, airy tone.",
}

func parseSpeed(value string, fallback float64) float64 {
	v := strings.TrimSpace(strings.ToLower(value))
	switch v {
	case "x-slow":
		return .5
	case "slow":
		return .75
	case "medium":
		return 1
	case "fast":
		return 1.25
	case "x-fast":
		return 1.5
	}
	n, err := strconv.ParseFloat(strings.TrimSuffix(v, "%"), 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return fallback
	}
	if strings.HasSuffix(v, "%") {
		n /= 100
		if v[0] == '-' || v[0] == '+' {
			n++
		}
	}
	return min(5, max(.1, n))
}

func synthesize(ctx context.Context, rt engine.Runtime, req engine.Request, speed, pitch float64, out io.Writer) error {
	speak := func(text, attrs string) error {
		part := req
		part.Text = strings.TrimSpace(text)
		if part.Text == "" {
			return nil
		}
		rate := speed
		if match := rateAttr.FindStringSubmatch(attrs); match != nil {
			rate = parseSpeed(match[1], speed)
		}
		if match := toneAttr.FindStringSubmatch(attrs); match != nil {
			tone := match[1]
			if instruction, ok := toneInstructions[strings.ToLower(tone)]; ok {
				tone = instruction
			}
			part.Instruction = tone
		}
		if part.Gender != "" {
			part.Instruction = strings.TrimSpace(part.Gender + " voice. " + part.Instruction)
		}
		if rate == 1 && pitch == 0 {
			return rt.Generate(ctx, part, out)
		}
		return withEffects(ctx, rt, part, rate, pitch, out)
	}
	text := req.Text
	for {
		m := tags.FindStringSubmatchIndex(text)
		if m == nil {
			return speak(text, "")
		}
		if err := speak(text[:m[0]], ""); err != nil {
			return err
		}
		if m[6] != -1 {
			size := rt.Rate
			if strings.EqualFold(text[m[6]:m[7]], "long pause") {
				size *= 2
			}
			if _, err := out.Write(make([]byte, size)); err != nil {
				return err
			}
		} else if err := speak(text[m[4]:m[5]], text[m[2]:m[3]]); err != nil {
			return err
		}
		text = text[m[1]:]
	}
}

func withEffects(ctx context.Context, rt engine.Runtime, req engine.Request, speed, pitch float64, out io.Writer) error {
	rate := rt.Rate
	shifted := int(math.Round(float64(rate) * math.Exp2(pitch/12)))
	filters := []string{}
	if shifted != rate {
		filters = append(filters, fmt.Sprintf("asetrate=%d,aresample=%d", shifted, rate))
	}
	tempo := speed * float64(rate) / float64(shifted)
	for tempo < .5 {
		filters = append(filters, "atempo=0.5")
		tempo *= 2
	}
	for tempo > 2 {
		filters = append(filters, "atempo=2")
		tempo /= 2
	}
	filters = append(filters, fmt.Sprintf("atempo=%g", tempo))
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error", "-f", "s16le", "-ar", strconv.Itoa(rate), "-ac", "1", "-i", "pipe:0", "-af", strings.Join(filters, ","), "-f", "s16le", "pipe:1")
	cmd.Stdout = out
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	genErr := rt.Generate(ctx, req, in)
	_ = in.Close()
	err = cmd.Wait()
	if genErr != nil {
		return genErr
	}
	return err
}
