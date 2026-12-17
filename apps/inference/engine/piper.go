package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	ort "github.com/yalue/onnxruntime_go"
	"golang.org/x/text/unicode/norm"
)

type piperConfig struct {
	Audio struct {
		SampleRate int `json:"sample_rate"`
	} `json:"audio"`
	Espeak struct {
		Voice string `json:"voice"`
	} `json:"espeak"`
	PhonemeType  string             `json:"phoneme_type"`
	PhonemeIDMap map[string][]int64 `json:"phoneme_id_map"`
	Inference    struct {
		NoiseScale  *float32 `json:"noise_scale"`
		LengthScale *float32 `json:"length_scale"`
		NoiseW      *float32 `json:"noise_w"`
	} `json:"inference"`
	NumSpeakers  int              `json:"num_speakers"`
	SpeakerIDMap map[string]int64 `json:"speaker_id_map"`
}
type piperRuntime struct {
	path, device string
	config       piperConfig
	session      *onnxSession
}

func (p *piperRuntime) close() error {
	if p.session == nil {
		return nil
	}
	err := p.session.session.Destroy()
	p.session = nil
	p.path = ""
	return err
}
func (p *piperRuntime) load(dir, device string) error {
	if p.session != nil && p.path == dir && p.device == device {
		return nil
	}
	if err := p.close(); err != nil {
		return err
	}
	var model string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(strings.ToLower(path), ".onnx") && model == "" {
			model = path
		}
		return nil
	})
	if err != nil {
		return err
	}
	if model == "" {
		return fmt.Errorf("no Piper ONNX model in %s", dir)
	}
	b, err := os.ReadFile(model + ".json")
	if err != nil {
		return err
	}
	var c piperConfig
	if err = json.Unmarshal(b, &c); err != nil {
		return err
	}
	if c.Audio.SampleRate == 0 {
		c.Audio.SampleRate = 22050
	}
	if c.Espeak.Voice == "" {
		c.Espeak.Voice = "en-us"
	}
	if len(c.PhonemeIDMap) == 0 {
		return fmt.Errorf("Piper config has no phoneme ID map")
	}
	s, err := openONNX(model, device)
	if err != nil {
		return err
	}
	p.path, p.device, p.config, p.session = dir, device, c, s
	return nil
}
func piperFloat(p *float32, fallback float32) float32 {
	if p != nil {
		return *p
	}
	return fallback
}
func (p *piperRuntime) generate(ctx context.Context, r Request, w io.Writer) error {
	if err := p.load(r.ModelDir, r.Device); err != nil {
		return err
	}
	c := p.config
	text := r.Text
	if c.PhonemeType == "text" {
		text = norm.NFD.String(strings.ToLower(text))
	} else {
		var err error
		text, err = phonemize(ctx, text, c.Espeak.Voice, "--ipa")
		if err != nil {
			return err
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		ids := append([]int64(nil), c.PhonemeIDMap["^"]...)
		for _, ch := range line {
			v, ok := c.PhonemeIDMap[string(ch)]
			if ok {
				ids = append(ids, v...)
				ids = append(ids, c.PhonemeIDMap["_"]...)
			}
		}
		ids = append(ids, c.PhonemeIDMap["$"]...)
		if len(ids) == 0 {
			continue
		}
		input, err := ort.NewTensor(ort.NewShape(1, int64(len(ids))), ids)
		if err != nil {
			return err
		}
		length, err := ort.NewTensor(ort.NewShape(1), []int64{int64(len(ids))})
		if err != nil {
			input.Destroy()
			return err
		}
		noise := piperFloat(c.Inference.NoiseScale, 0.667)
		if r.NoiseScale != nil {
			noise = float32(*r.NoiseScale)
		}
		scales, err := ort.NewTensor(ort.NewShape(3), []float32{noise, piperFloat(c.Inference.LengthScale, 1), piperFloat(c.Inference.NoiseW, 0.8)})
		if err != nil {
			input.Destroy()
			length.Destroy()
			return err
		}
		values := map[string]ort.Value{"input": input, "input_lengths": length, "scales": scales}
		var sid *ort.Tensor[int64]
		if c.NumSpeakers > 1 {
			id := c.SpeakerIDMap[r.Voice]
			if parsed, e := strconv.ParseInt(r.Voice, 10, 64); e == nil {
				if parsed < 0 || parsed >= int64(c.NumSpeakers) {
					input.Destroy()
					length.Destroy()
					scales.Destroy()
					return fmt.Errorf("invalid Piper speaker ID %d", parsed)
				}
				id = parsed
			}
			sid, err = ort.NewTensor(ort.NewShape(1), []int64{id})
			if err == nil {
				values["sid"] = sid
			}
		}
		var audio []float32
		if err == nil {
			audio, err = p.session.run(values)
		}
		input.Destroy()
		length.Destroy()
		scales.Destroy()
		if sid != nil {
			sid.Destroy()
		}
		if err != nil {
			return err
		}
		if err = writePCM(w, audio, c.Audio.SampleRate, 22050); err != nil {
			return err
		}
	}
	return nil
}
func init() {
	p := &piperRuntime{}
	register("piper", Runtime{Rate: 22050, Generate: p.generate, Resident: func() bool { return p.session != nil }, Close: p.close})
}
