package engine

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"

	ort "github.com/yalue/onnxruntime_go"
)

var onnxMu sync.Mutex

func onnxInit() error {
	onnxMu.Lock()
	defer onnxMu.Unlock()
	if ort.IsInitialized() {
		return nil
	}
	path := os.Getenv("ONNXRUNTIME_LIBRARY_PATH")
	if path == "" {
		switch runtime.GOOS {
		case "windows":
			path = "onnxruntime.dll"
		case "darwin":
			path = "libonnxruntime.dylib"
		default:
			path = "libonnxruntime.so"
		}
	}
	ort.SetSharedLibraryPath(path)
	return ort.InitializeEnvironment()
}

type onnxSession struct {
	session *ort.DynamicAdvancedSession
	inputs  []string
}

func openONNX(path, device string) (*onnxSession, error) {
	if err := onnxInit(); err != nil {
		return nil, fmt.Errorf("initialize ONNX Runtime: %w", err)
	}
	inputs, outputs, err := ort.GetInputOutputInfo(path)
	if err != nil {
		return nil, err
	}
	if len(outputs) == 0 {
		return nil, fmt.Errorf("ONNX model has no outputs")
	}
	in := make([]string, len(inputs))
	out := []string{outputs[0].Name}
	for i := range inputs {
		in[i] = inputs[i].Name
	}
	options, err := ort.NewSessionOptions()
	if err != nil {
		return nil, err
	}
	defer options.Destroy()
	if device == "cuda" {
		cuda, err := ort.NewCUDAProviderOptions()
		if err != nil {
			return nil, fmt.Errorf("CUDA provider: %w", err)
		}
		defer cuda.Destroy()
		if err := options.AppendExecutionProviderCUDA(cuda); err != nil {
			return nil, fmt.Errorf("CUDA provider: %w", err)
		}
	}
	session, err := ort.NewDynamicAdvancedSession(path, in, out, options)
	if err != nil {
		return nil, err
	}
	return &onnxSession{session, in}, nil
}
func (s *onnxSession) run(values map[string]ort.Value) ([]float32, error) {
	inputs := make([]ort.Value, len(s.inputs))
	for i, n := range s.inputs {
		v, ok := values[n]
		if !ok {
			return nil, fmt.Errorf("unsupported ONNX input %q", n)
		}
		inputs[i] = v
	}
	outputsInfo := make([]ort.Value, 1)
	if err := s.session.Run(inputs, outputsInfo); err != nil {
		return nil, err
	}
	defer outputsInfo[0].Destroy()
	t, ok := outputsInfo[0].(*ort.Tensor[float32])
	if !ok {
		return nil, fmt.Errorf("unexpected ONNX output type %T", outputsInfo[0])
	}
	return append([]float32(nil), t.GetData()...), nil
}
func phonemize(ctx context.Context, text, voice, format string) (string, error) {
	cmd := exec.CommandContext(ctx, "espeak-ng", format, "-q", "-v", voice, "--", text)
	out, err := cmd.Output()
	if err != nil {
		if e, ok := err.(*exec.ExitError); ok {
			return "", fmt.Errorf("espeak-ng: %s: %w", strings.TrimSpace(string(e.Stderr)), err)
		}
		return "", fmt.Errorf("espeak-ng: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}
func writePCM(w io.Writer, samples []float32, from, to int) error {
	if from <= 0 || to <= 0 {
		return fmt.Errorf("invalid sample rate %d", from)
	}
	count := len(samples) * to / from
	b := make([]byte, count*2)
	for i := range count {
		pos := float64(i) * float64(from) / float64(to)
		j := int(pos)
		v := samples[j]
		if j+1 < len(samples) {
			v += (samples[j+1] - v) * float32(pos-float64(j))
		}
		v = float32(math.Max(-1, math.Min(1, float64(v))))
		binary.LittleEndian.PutUint16(b[i*2:], uint16(int16(v*32767)))
	}
	n, err := w.Write(b)
	if err == nil && n != len(b) {
		return io.ErrShortWrite
	}
	return err
}
