package engine

import (
	"context"
	"io"
	"maps"
	"slices"
)

type Request struct {
	ModelDir    string
	Device      string
	Text        string
	Language    string
	Voice       string
	Reference   string
	Transcript  string
	Instruction string
	Gender      string
	Seed        *int64
	NoiseScale  *float64
	CFGScale    *float64
}

// Generate writes mono signed PCM16 little-endian at Rate Hz as it becomes available.
type Runtime struct {
	Rate       int
	Generate   func(context.Context, Request, io.Writer) error
	Transcribe func(ctx context.Context, modelDir, device, wav string) (text, language string, err error)
	Resident   func() bool
	Close      func() error
}

var runtimes = map[string]Runtime{}

func register(name string, runtime Runtime) {
	if _, ok := runtimes[name]; ok {
		panic("duplicate backend: " + name)
	}
	runtimes[name] = runtime
}

func Names() []string { return slices.Sorted(maps.Keys(runtimes)) }

func Lookup(name string) (Runtime, bool) {
	r, ok := runtimes[name]
	return r, ok
}
