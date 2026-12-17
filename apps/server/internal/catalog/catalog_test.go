package catalog

import (
	"encoding/json"
	"testing"
)

func TestQwenPrecisions(t *testing.T) {
	pairs := make(map[string]map[string]Model)
	for _, m := range Models {
		if m.Backend != "qwen_gguf" {
			continue
		}
		if pairs[m.Variant] == nil {
			pairs[m.Variant] = make(map[string]Model)
		}
		pairs[m.Variant][m.Precision] = m
	}
	for _, mode := range []string{"qwen3-tts-1.7B", "qwen3-tts-1.7B-voice-design", "qwen3-tts-1.7B-custom-voice", "qwen3-tts-0.6B", "qwen3-tts-0.6B-custom-voice"} {
		a, b := pairs[mode]["Q8_0"], pairs[mode]["BF16"]
		if a.ID == "" || b.ID == "" || a.ID == b.ID || a.Size >= b.Size || b.Recommended || len(a.Files) != 2 || len(b.Files) != 2 || a.Files[0].RemotePath == b.Files[0].RemotePath || a.Files[1] != b.Files[1] {
			t.Fatalf("unusable precision pair for %s", mode)
		}
	}
}

func TestCatalogLoadsAndRoundTrips(t *testing.T) {
	seen := map[string]bool{}
	for _, m := range Models {
		if seen[m.ID] {
			t.Fatalf("duplicate id %s", m.ID)
		}
		seen[m.ID] = true
	}
	out, err := json.Marshal(Models)
	if err != nil {
		t.Fatal(err)
	}
	var want, got []any
	if err := json.Unmarshal(modelsJSON, &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	w, _ := json.Marshal(want)
	g, _ := json.Marshal(got)
	if string(w) != string(g) {
		t.Fatal("catalog does not round-trip byte-identically through the Go structs")
	}
}
