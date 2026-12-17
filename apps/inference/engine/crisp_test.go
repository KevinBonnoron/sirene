package engine

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestVoxtralVoicesMatchCatalog(t *testing.T) {
	data, err := os.ReadFile("../../server/internal/catalog/models.json")
	if err != nil {
		t.Fatal(err)
	}
	var models []struct {
		ID           string `json:"id"`
		PresetVoices []struct {
			ID string `json:"id"`
		} `json:"presetVoices"`
	}
	if err := json.Unmarshal(data, &models); err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, m := range models {
		if m.ID == "voxtral-4b-tts-native" {
			for _, v := range m.PresetVoices {
				want = append(want, v.ID)
			}
		}
	}
	var got []string
	for v := range voxtralVoices {
		got = append(got, v)
	}
	slices.Sort(want)
	slices.Sort(got)
	if len(want) == 0 || !slices.Equal(got, want) {
		t.Fatalf("voxtral voices %q, catalog %q", got, want)
	}
}

func TestVoxtralRejectsUnsafeVoicesBeforeNativeCall(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	generate := crispGenerate("voxtral-tts")
	for _, voice := range []string{"../casual_female", "/etc/passwd", "casual_female/../x", `..\x`, "CASUAL_FEMALE", " casual_female", "casual_female\n", "--help", "default", "nope"} {
		err := generate(context.Background(), Request{ModelDir: t.TempDir(), Text: "hi", Voice: voice}, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "unknown preset voice") {
			t.Errorf("voice %q: %v", voice, err)
		}
	}
	for _, voice := range []string{"", "casual_female", "ar_male"} {
		err := generate(context.Background(), Request{ModelDir: t.TempDir(), Text: "hi", Voice: voice}, io.Discard)
		if err == nil || strings.Contains(err.Error(), "unknown preset voice") {
			t.Errorf("voice %q should reach the native call: %v", voice, err)
		}
	}
}
