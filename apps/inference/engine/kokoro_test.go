package engine

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestKokoroVoiceFallback(t *testing.T) {
	dir := t.TempDir()
	voices := filepath.Join(dir, "voices")
	if err := os.Mkdir(voices, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"af_heart.bin", "ff_siwis.bin"} {
		if err := os.WriteFile(filepath.Join(voices, name), make([]byte, 256*4), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(voices, "notes.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	k := kokoroRuntime{path: dir, voices: make(map[string][]float32)}

	voice, err := k.voice("", "es")
	if err != nil {
		t.Fatalf("automatic fallback failed: %v", err)
	}
	if len(voice) != 256 {
		t.Fatalf("fallback voice has %d values, want 256", len(voice))
	}
	if _, ok := k.voices["af_heart"]; !ok {
		t.Fatal("automatic selection did not cache the installed fallback")
	}
	if _, err = k.voice("", "fr"); err != nil {
		t.Fatalf("installed default failed: %v", err)
	}
	if _, ok := k.voices["ff_siwis"]; !ok {
		t.Fatal("automatic selection did not prefer the installed language default")
	}
	if _, err = k.voice("ef_dora", "es"); err == nil {
		t.Fatal("explicit missing voice unexpectedly succeeded")
	}
}

func TestKokoroTextChunks(t *testing.T) {
	tests := []struct {
		text string
		want []string
	}{
		{"3.14", []string{"3.14"}},
		{"Pi is 3.14. Next.", []string{"Pi is 3.14.", " Next."}},
		{"Dr. Smith left. Next sentence!", []string{"Dr. Smith left.", " Next sentence!"}},
		{"Mme. Martin paie 3.50 €. Merci.", []string{"Mme. Martin paie 3.50 €.", " Merci."}},
		{"Use e.g. this example. Then stop.", []string{"Use e.g. this example.", " Then stop."}},
		{"The U.S. policy changed. Another sentence?", []string{"The U.S. policy changed.", " Another sentence?"}},
		{"One! Two? Three; four", []string{"One!", " Two?", " Three;", " four"}},
		{"你好。今天天气很好。", []string{"你好。", "今天天气很好。"}},
		{"本当？はい！次；終わり", []string{"本当？", "はい！", "次；", "終わり"}},
	}
	for _, test := range tests {
		t.Run(test.text, func(t *testing.T) {
			if got := kokoroTextChunks(test.text); !slices.Equal(got, test.want) {
				t.Fatalf("kokoroTextChunks(%q) = %#v, want %#v", test.text, got, test.want)
			}
		})
	}
}

func TestKokoroFullWidthPauses(t *testing.T) {
	if _, err := exec.LookPath("espeak-ng"); err != nil {
		t.Skip("requires espeak-ng")
	}
	vocab := map[string]int64{".": 1, "!": 2, "?": 3, ";": 4}
	var tokens []int64
	for _, chunk := range kokoroTextChunks("你好。今天！好吗？天气；很好") {
		phones, err := kokoroPhonemes(t.Context(), chunk, "zh")
		if err != nil {
			t.Fatal(err)
		}
		tokens = append(tokens, kokoroTokens(phones, vocab)...)
	}
	if !slices.Equal(tokens, []int64{1, 2, 3, 4}) {
		t.Fatalf("pause tokens: %v", tokens)
	}
}

func TestKokoroMandarinPhones(t *testing.T) {
	tests := []struct {
		name      string
		phones    string
		mnemonics string
		want      string
	}{
		{"first old IPA", "mˈɑ5", "m'A55_|", "mˈɑ→"},
		{"second old IPA", "mˈɑɜ", "m'A35_|", "mˈɑ↗"},
		{"third old IPA", "mˈɑ2", "m'A21_|", "mˈɑ↓"},
		{"fourth old IPA", "mˈɑ5", "m'A51_|", "mˈɑ↘"},
		{"neutral old IPA", "mɑ1", "mA11_|", "mɑ"},
		{"first tone letters", "mˈɑ˥˥", "", "mˈɑ→"},
		{"second tone letters", "mˈɑ˧˥", "", "mˈɑ↗"},
		{"third tone letters", "mˈɑ˨˩˦", "", "mˈɑ↓"},
		{"fourth tone letters", "mˈɑ˥˩", "", "mˈɑ↘"},
		{"neutral tone letters", "mɑ˨˨", "", "mɑ"},
		{"neutral sandhi", "ɕˈi2 χua4n", "S;'i21_| Xua44n_|", "ɕˈi↓ χuan"},
		{"multiple syllables", "niɜχˈɑu2", "ni35X'Au214_|", "ni↗χˈɑu↓"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := kokoroMandarinPhones(test.phones, test.mnemonics)
			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Fatalf("got %q, want %q", got, test.want)
			}
		})
	}
}

func TestKokoroEnglishESpeak(t *testing.T) {
	if _, err := exec.LookPath("espeak-ng"); err != nil {
		t.Skip("requires espeak-ng")
	}
	phones, err := kokoroPhonemes(t.Context(), "church judge her", "en-us")
	if err != nil {
		t.Fatal(err)
	}
	for _, unsupported := range []string{"tʃ", "dʒ", "ɝ"} {
		if strings.Contains(phones, unsupported) {
			t.Errorf("English phonemes %q still contain %q", phones, unsupported)
		}
	}
	for _, replacement := range []string{"ʧ", "ʤ"} {
		if !strings.Contains(phones, replacement) {
			t.Errorf("English phonemes %q do not contain %q", phones, replacement)
		}
	}
}

func TestKokoroMandarinESpeak(t *testing.T) {
	if _, err := exec.LookPath("espeak-ng"); err != nil {
		t.Skip("requires espeak-ng")
	}
	vocab := map[string]int64{"m": 55, "a": 43, "ˈ": 156, "ɑ": 69, "→": 171, "↗": 172, "↓": 169, "↘": 173}
	for _, test := range []struct {
		text string
		tone int64
	}{
		{"妈", 171}, {"麻", 172}, {"马", 169}, {"骂", 173}, {"吗", 0},
	} {
		phones, err := kokoroPhonemes(t.Context(), test.text, "zh")
		if err != nil {
			t.Fatalf("phonemizing %q: %v", test.text, err)
		}
		tokens := kokoroTokens(phones, vocab)
		want := []int64{55, 43}
		if test.tone != 0 {
			want = append(want, test.tone)
		}
		if !slices.Equal(tokens, want) {
			t.Errorf("%q phonemes %q produced tokens %v, want %v", test.text, phones, tokens, want)
		}
	}
}
