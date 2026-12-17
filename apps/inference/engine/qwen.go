package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

type qwenProcess struct {
	cmd         *exec.Cmd
	release     func()
	diagnostics *diagnosticWriter
	done        chan struct{}
	err         error
	url         string
	alias       string
	model       string
	device      string
}

type qwenClientError struct {
	status  string
	message string
}

func (e *qwenClientError) Error() string {
	return fmt.Sprintf("qwen: server returned %s: %s", e.status, e.message)
}

func qwenRejected(err error) bool {
	var rejected *qwenClientError
	return errors.As(err, &rejected)
}

type qwenRuntime struct {
	process atomic.Pointer[qwenProcess]
	client  *http.Client
}

func init() {
	q := &qwenRuntime{client: &http.Client{Transport: &http.Transport{Proxy: nil}}}
	register("qwen_gguf", Runtime{Rate: 24000, Generate: q.generate, Resident: q.resident, Close: q.close})
}

func (p *qwenProcess) alive() bool {
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

func (q *qwenRuntime) resident() bool {
	p := q.process.Load()
	return p != nil && p.alive()
}

func qwenToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func (q *qwenRuntime) stop(p *qwenProcess) {
	if p == nil {
		return
	}
	q.process.CompareAndSwap(p, nil)
	p.release()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case <-p.done:
	case <-timer.C:
		_ = p.cmd.Process.Kill()
		<-p.done
	}
}

func (q *qwenRuntime) close() error {
	q.stop(q.process.Swap(nil))
	q.client.CloseIdleConnections()
	return nil
}

func (q *qwenRuntime) start(ctx context.Context, r Request) (*qwenProcess, error) {
	p := q.process.Load()
	if p != nil && p.alive() && p.model == r.ModelDir && p.device == r.Device {
		return p, nil
	}
	q.stop(p)
	binary, err := exec.LookPath("tts-server")
	if err != nil {
		return nil, fmt.Errorf("qwen: find tts-server: %w", err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("qwen: reserve port: %w", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	alias, err := qwenToken()
	if err != nil {
		return nil, err
	}
	device := "CPU"
	if r.Device == "cuda" {
		device = "CUDA0"
	}
	diagnostics := &diagnosticWriter{}
	diagnostics.protect(alias)
	cmd, release, err := startQwenProcess(binary, []string{"--model", filepath.Join(r.ModelDir, "talker.gguf"), "--codec", filepath.Join(r.ModelDir, "codec.gguf"), "--host", "127.0.0.1", "--port", fmt.Sprint(port), "--device", device, "--alias", alias}, diagnostics)
	if err != nil {
		return nil, fmt.Errorf("qwen: start tts-server: %w", err)
	}
	p = &qwenProcess{cmd: cmd, release: release, diagnostics: diagnostics, done: make(chan struct{}), url: fmt.Sprintf("http://127.0.0.1:%d", port), alias: alias, model: r.ModelDir, device: r.Device}
	go func() {
		p.err = cmd.Wait()
		release()
		diagnostics.Flush()
		close(p.done)
	}()
	q.process.Store(p)
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		probeCtx, cancel := context.WithTimeout(ctx, time.Second)
		req, _ := http.NewRequestWithContext(probeCtx, http.MethodGet, p.url+"/v1/models", nil)
		resp, probeErr := q.client.Do(req)
		if probeErr == nil {
			var models struct {
				Data []struct {
					ID string `json:"id"`
				} `json:"data"`
			}
			err = json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&models)
			resp.Body.Close()
			if err == nil && resp.StatusCode == http.StatusOK && len(models.Data) == 1 && models.Data[0].ID == alias {
				cancel()
				return p, nil
			}
		}
		cancel()
		select {
		case <-ctx.Done():
			q.stop(p)
			return nil, ctx.Err()
		case <-p.done:
			q.stop(p)
			return nil, fmt.Errorf("qwen: tts-server exited during startup: %v", p.err)
		case <-ticker.C:
		}
	}
}

func qwenLanguage(language string) string {
	lang, _, _ := strings.Cut(strings.ToLower(language), "-")
	switch lang {
	case "zh":
		return "Chinese"
	case "en":
		return "English"
	case "ja":
		return "Japanese"
	case "ko":
		return "Korean"
	case "de":
		return "German"
	case "fr":
		return "French"
	case "ru":
		return "Russian"
	case "pt":
		return "Portuguese"
	case "es":
		return "Spanish"
	case "it":
		return "Italian"
	case "":
		return "auto"
	default:
		return language
	}
}

func (q *qwenRuntime) request(ctx context.Context, method, url string, body any) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := q.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		message, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		resp.Body.Close()
		text := strings.TrimSpace(string(message))
		if resp.StatusCode >= 400 && resp.StatusCode < 500 {
			return nil, &qwenClientError{resp.Status, text}
		}
		return nil, fmt.Errorf("qwen: server returned %s: %s", resp.Status, text)
	}
	return resp, nil
}

func (q *qwenRuntime) generate(ctx context.Context, r Request, out io.Writer) (err error) {
	startCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	p, err := q.start(startCtx, r)
	cancel()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil && !qwenRejected(err) {
			q.stop(p)
		}
	}()
	p.diagnostics.protect(p.alias, r.Text, r.Transcript, r.Instruction)
	voice := r.Voice
	if r.Reference != "" {
		wav, readErr := os.ReadFile(r.Reference)
		if readErr != nil {
			return fmt.Errorf("qwen: read reference: %w", readErr)
		}
		voice, err = qwenToken()
		if err != nil {
			return err
		}
		resp, registerErr := q.request(ctx, http.MethodPost, p.url+"/v1/audio/voices", struct {
			Name string `json:"name"`
			WAV  []byte `json:"wav_b64"`
			Text string `json:"ref_text"`
		}{voice, wav, r.Transcript})
		if registerErr != nil {
			return fmt.Errorf("qwen: register reference: %w", registerErr)
		}
		resp.Body.Close()
		defer func() {
			if err != nil && !qwenRejected(err) {
				return
			}
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			resp, cleanupErr := q.request(cleanupCtx, http.MethodDelete, p.url+"/v1/audio/voices/"+voice, nil)
			if cleanupErr != nil {
				q.stop(p)
				if err == nil {
					err = fmt.Errorf("qwen: delete reference: %w", cleanupErr)
				}
				return
			}
			resp.Body.Close()
		}()
	}
	resp, err := q.request(ctx, http.MethodPost, p.url+"/v1/audio/speech", struct {
		Input        string `json:"input"`
		Voice        string `json:"voice,omitempty"`
		Language     string `json:"language"`
		Instructions string `json:"instructions,omitempty"`
		Format       string `json:"response_format"`
		Seed         *int64 `json:"seed,omitempty"`
	}{r.Text, voice, qwenLanguage(r.Language), r.Instruction, "pcm", r.Seed})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, err = io.Copy(out, resp.Body)
	if err != nil {
		return fmt.Errorf("qwen: stream audio: %w", err)
	}
	return nil
}
