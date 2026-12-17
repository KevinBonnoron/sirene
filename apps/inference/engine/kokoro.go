package engine

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	ort "github.com/yalue/onnxruntime_go"
)

type kokoroRuntime struct {
	path, device string
	session      *onnxSession
	vocab        map[string]int64
	voices       map[string][]float32
}

func (k *kokoroRuntime) close() error {
	if k.session == nil {
		return nil
	}
	err := k.session.session.Destroy()
	k.session = nil
	k.path = ""
	k.vocab = nil
	k.voices = nil
	return err
}
func (k *kokoroRuntime) load(dir, device string) error {
	if k.session != nil && k.path == dir && k.device == device {
		return nil
	}
	if err := k.close(); err != nil {
		return err
	}
	b, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		return err
	}
	var c struct {
		Vocab map[string]int64 `json:"vocab"`
	}
	if err = json.Unmarshal(b, &c); err != nil {
		return err
	}
	if len(c.Vocab) == 0 {
		return fmt.Errorf("Kokoro config has no vocabulary")
	}
	s, err := openONNX(filepath.Join(dir, "onnx", "model.onnx"), device)
	if err != nil {
		return err
	}
	k.path, k.device, k.vocab, k.session, k.voices = dir, device, c.Vocab, s, make(map[string][]float32)
	return nil
}

var kokoroDefaults = map[string]string{"en": "af_heart", "en-us": "af_heart", "en-gb": "bf_emma", "fr": "ff_siwis", "ja": "jf_alpha", "zh": "zf_xiaoni", "hi": "hf_alpha", "it": "if_sara", "pt": "pf_dora", "es": "ef_dora", "de": "ef_dora"}

func (k *kokoroRuntime) voice(name, language string) ([]float32, error) {
	automatic := name == ""
	if !automatic {
		name = strings.TrimSuffix(filepath.Base(name), ".bin")
	} else {
		lang := strings.ToLower(language)
		name = kokoroDefaults[lang]
		if name == "" {
			name = kokoroDefaults[strings.Split(lang, "-")[0]]
		}
		if name == "" {
			name = "af_heart"
		}
	}
	v, err := k.loadVoice(name)
	if err == nil || !automatic || !errors.Is(err, os.ErrNotExist) {
		return v, err
	}
	entries, readErr := os.ReadDir(filepath.Join(k.path, "voices"))
	if readErr != nil {
		return nil, readErr
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".bin" {
			continue
		}
		fallback := strings.TrimSuffix(entry.Name(), ".bin")
		if fallback != name {
			return k.loadVoice(fallback)
		}
	}
	return nil, err
}

func (k *kokoroRuntime) loadVoice(name string) ([]float32, error) {
	if v, ok := k.voices[name]; ok {
		return v, nil
	}
	if strings.ContainsAny(name, `/\\`) || name == "." || name == ".." {
		return nil, fmt.Errorf("invalid Kokoro voice %q", name)
	}
	b, err := os.ReadFile(filepath.Join(k.path, "voices", name+".bin"))
	if err != nil {
		return nil, fmt.Errorf("Kokoro voice %q: %w", name, err)
	}
	if len(b) == 0 || len(b)%(256*4) != 0 {
		return nil, fmt.Errorf("invalid Kokoro voice %q", name)
	}
	v := make([]float32, len(b)/4)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	k.voices[name] = v
	return v, nil
}
func kokoroLanguage(lang string) string {
	lang = strings.ToLower(lang)
	if lang == "en-gb" {
		return "en-gb"
	}
	switch strings.Split(lang, "-")[0] {
	case "fr":
		return "fr-fr"
	case "pt":
		return "pt-br"
	case "es", "de", "it", "hi", "ja", "zh":
		return strings.Split(lang, "-")[0]
	default:
		return "en-us"
	}
}

var kokoroAbbreviations = map[string]bool{
	"approx.": true, "ca.": true, "cf.": true, "co.": true, "dept.": true,
	"dr.": true, "e.g.": true, "eq.": true, "est.": true, "etc.": true,
	"fig.": true, "i.e.": true, "inc.": true, "jr.": true, "ltd.": true,
	"m.": true, "mme.": true, "mlle.": true,
	"mr.": true, "mrs.": true, "ms.": true, "mt.": true, "no.": true,
	"prof.": true, "sec.": true, "sr.": true, "st.": true, "vs.": true,
}

func kokoroPause(ch rune) string {
	switch ch {
	case '.', '。':
		return "."
	case '!', '！':
		return "!"
	case '?', '？':
		return "?"
	case ';', '；':
		return ";"
	}
	return ""
}

func kokoroTextChunks(text string) []string {
	var chunks []string
	start := 0
	for i, ch := range text {
		if ch != '\n' && kokoroPause(ch) == "" {
			continue
		}
		end := i + utf8.RuneLen(ch)
		if ch == '.' && end < len(text) {
			next, _ := utf8.DecodeRuneInString(text[end:])
			if !unicode.IsSpace(next) || kokoroAbbreviation(text[start:i]) {
				continue
			}
		}
		chunks = append(chunks, text[start:end])
		start = end
	}
	if start < len(text) {
		chunks = append(chunks, text[start:])
	}
	return chunks
}

func kokoroAbbreviation(prefix string) bool {
	start := strings.LastIndexAny(prefix, " \t\r\n") + 1
	word := strings.ToLower(prefix[start:] + ".")
	if kokoroAbbreviations[word] {
		return true
	}
	if strings.Count(word, ".") < 2 {
		return false
	}
	for _, ch := range word {
		if ch != '.' && !unicode.IsLetter(ch) {
			return false
		}
	}
	return true
}

var mandarinTone = regexp.MustCompile(`[˥˦˧˨˩]+|[1-5ɜ]`)
var mandarinContour = regexp.MustCompile(`[1-5]{2,3}`)

func kokoroMandarinPhones(phones, mnemonics string) (string, error) {
	var err error
	converted := mandarinTone.ReplaceAllStringFunc(phones, func(marker string) string {
		if mnemonics != "" {
			loc := mandarinContour.FindStringIndex(mnemonics)
			if loc == nil {
				err = fmt.Errorf("missing eSpeak Mandarin tone contour")
				return ""
			}
			marker, mnemonics = mnemonics[loc[0]:loc[1]], mnemonics[loc[1]:]
		}
		switch marker {
		case "55", "˥˥", "˥":
			return "→"
		case "24", "35", "˨˦", "˧˥":
			return "↗"
		case "21", "213", "214", "˨˩", "˨˩˧", "˨˩˦", "˧˩˧":
			return "↓"
		case "51", "53", "˥˩", "˥˧":
			return "↘"
		case "11", "22", "33", "44", "˩˩", "˨˨", "˧˧", "˦˦", "˧":
			return ""
		default:
			err = fmt.Errorf("unsupported eSpeak Mandarin tone contour %q", marker)
			return ""
		}
	})
	return converted, err
}

var englishPhones = strings.NewReplacer("tʃ", "ʧ", "dʒ", "ʤ", "ɝ", "ɚ")
var mandarinPhones = strings.NewReplacer("ˈ", "", "ˌ", "", "ɑ", "a")

func kokoroPhonemes(ctx context.Context, text, language string) (string, error) {
	phones, err := phonemize(ctx, text, language, "--ipa")
	if err != nil {
		return "", err
	}
	phones = strings.ReplaceAll(phones, "\n", " ")
	if language == "zh" {
		var contours string
		// Older eSpeak versions emit the same IPA marker for tones one and four.
		if strings.ContainsAny(phones, "12345ɜ") {
			contours, err = phonemize(ctx, text, language, "-x")
			if err != nil {
				return "", err
			}
		}
		phones, err = kokoroMandarinPhones(mandarinPhones.Replace(phones), contours)
		if err != nil {
			return "", err
		}
	} else if strings.HasPrefix(language, "en") {
		phones = englishPhones.Replace(phones)
	}
	last, _ := utf8.DecodeLastRuneInString(strings.TrimSpace(text))
	return phones + kokoroPause(last), nil
}

func kokoroTokens(phones string, vocab map[string]int64) []int64 {
	tokens := make([]int64, 0, len(phones))
	for _, ch := range phones {
		if id, ok := vocab[string(ch)]; ok {
			tokens = append(tokens, id)
		} else if unicode.IsSpace(ch) {
			if id, ok := vocab[" "]; ok {
				tokens = append(tokens, id)
			}
		}
	}
	return tokens
}

func (k *kokoroRuntime) generate(ctx context.Context, r Request, w io.Writer) error {
	if err := k.load(r.ModelDir, r.Device); err != nil {
		return err
	}
	voice, err := k.voice(r.Voice, r.Language)
	if err != nil {
		return err
	}
	language := kokoroLanguage(r.Language)
	for _, chunk := range kokoroTextChunks(r.Text) {
		phones, err := kokoroPhonemes(ctx, chunk, language)
		if err != nil {
			return err
		}
		for part := range slices.Chunk(kokoroTokens(phones, k.vocab), 510) {
			ids := make([]int64, len(part)+2)
			copy(ids[1:], part)
			input, err := ort.NewTensor(ort.NewShape(1, int64(len(ids))), ids)
			if err != nil {
				return err
			}
			idx := min(len(part), len(voice)/256-1)
			style, err := ort.NewTensor(ort.NewShape(1, 256), voice[idx*256:(idx+1)*256])
			if err != nil {
				input.Destroy()
				return err
			}
			speed, err := ort.NewTensor(ort.NewShape(1), []float32{1})
			if err != nil {
				input.Destroy()
				style.Destroy()
				return err
			}
			values := map[string]ort.Value{"input_ids": input, "tokens": input, "style": style, "speed": speed}
			if len(k.session.inputs) > 0 {
				values[k.session.inputs[0]] = input
			}
			audio, err := k.session.run(values)
			input.Destroy()
			style.Destroy()
			speed.Destroy()
			if err != nil {
				return err
			}
			if err = writePCM(w, audio, 24000, 24000); err != nil {
				return err
			}
		}
	}
	return nil
}
func init() {
	k := &kokoroRuntime{}
	register("kokoro", Runtime{Rate: 24000, Generate: k.generate, Resident: func() bool { return k.session != nil }, Close: k.close})
}
