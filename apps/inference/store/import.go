package store

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"
)

var errSizeLimit = errors.New("size limit exceeded")

type storageError struct{ err error }

func (e storageError) Error() string { return e.err.Error() }
func (e storageError) Unwrap() error { return e.err }

type storageWriter struct{ io.Writer }

func (w storageWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if err != nil {
		err = storageError{err}
	}
	return n, err
}

func copyLimited(dst io.Writer, src io.Reader, limit int64) error {
	n, err := io.Copy(storageWriter{dst}, io.LimitReader(src, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return errSizeLimit
	}
	return nil
}

func isStorageFailure(err error) bool {
	var se storageError
	return errors.As(err, &se) || errors.Is(err, syscall.ENOSPC)
}

func uploadFailure(w http.ResponseWriter, err error, tooLarge string) {
	switch {
	case errors.Is(err, errSizeLimit):
		fail(w, http.StatusRequestEntityTooLarge, tooLarge)
	case errors.Is(err, syscall.ENOSPC):
		log.Printf("ERROR Model upload failed: %v", err)
		fail(w, http.StatusInsufficientStorage, "The inference server disk is full. Free disk space and try again.")
	case isStorageFailure(err):
		log.Printf("ERROR Model upload failed: %v", err)
		fail(w, http.StatusInternalServerError, "Could not store the upload. See inference server logs for details.")
	default:
		fail(w, http.StatusBadRequest, "Invalid multipart request")
	}
}

func extractEntry(f *zip.File, target string) error {
	if f.FileInfo().IsDir() {
		if err := os.MkdirAll(target, 0755); err != nil {
			return storageError{err}
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return storageError{err}
	}
	dst, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return storageError{err}
	}
	src, err := f.Open()
	if err == nil {
		err = copyLimited(dst, src, int64(f.UncompressedSize64))
		src.Close()
	}
	if e := dst.Close(); err == nil && e != nil {
		err = storageError{e}
	}
	return err
}
func (s *store) importArchive(w http.ResponseWriter, r *http.Request) {
	dest, ok := s.dir(w, r)
	if !ok {
		return
	}
	mr, err := r.MultipartReader()
	if err != nil {
		fail(w, 400, "Invalid multipart request")
		return
	}
	stage, err := s.stage()
	if err != nil {
		fail(w, 500, "Cannot create model directory")
		return
	}
	defer os.RemoveAll(stage)
	tmp, err := os.CreateTemp(s.root, ".archive-")
	if err != nil {
		fail(w, 500, "Cannot create archive")
		return
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	found := false
	for {
		part, e := mr.NextPart()
		if e == io.EOF {
			break
		}
		if e != nil {
			fail(w, 400, "Invalid multipart request")
			return
		}
		if part.FormName() == "archive" && !found {
			found = true
			if e = copyLimited(tmp, part, maxBytes); e != nil {
				uploadFailure(w, e, "Archive too large")
				return
			}
		}
		part.Close()
	}
	if !found {
		fail(w, 400, "Missing archive")
		return
	}
	st, err := tmp.Stat()
	if err != nil {
		fail(w, 500, "Cannot read archive")
		return
	}
	z, err := zip.NewReader(tmp, st.Size())
	if err != nil {
		fail(w, 400, "Archive is not a zip file")
		return
	}
	if len(z.File) > maxEntries {
		fail(w, 413, "Archive has too many entries")
		return
	}
	var total uint64
	seen := map[string]bool{}
	for _, f := range z.File {
		name := strings.TrimSuffix(f.Name, "/")
		rel, e := cleanPath(name)
		if e != nil || seen[rel] || (!f.FileInfo().IsDir() && !f.Mode().IsRegular()) {
			fail(w, 400, "Archive contains an invalid path")
			return
		}
		seen[rel] = true
		if f.UncompressedSize64 > uint64(maxBytes)-total {
			fail(w, 413, "Archive expands beyond the size limit")
			return
		}
		total += f.UncompressedSize64
		if err = extractEntry(f, filepath.Join(stage, rel)); err != nil {
			if isStorageFailure(err) {
				uploadFailure(w, err, "")
			} else {
				fail(w, 400, "Could not extract archive")
			}
			return
		}
	}
	files, err := hasFiles(stage)
	if err != nil {
		fail(w, 500, "Could not inspect archive")
		return
	}
	if !files {
		fail(w, 400, "Archive contains no files")
		return
	}
	if isZonos3(r.PathValue("id")) {
		if err = requireStaged(stage, zonos3Required); err != nil {
			fail(w, 400, "Archive is missing required ZONOS3 files")
			return
		}
	}
	if err = publish(stage, dest); err != nil {
		if errors.Is(err, os.ErrExist) {
			fail(w, 409, "Model directory already exists")
		} else {
			fail(w, 500, "Could not publish model")
		}
		return
	}
	reply(w, 200, map[string]string{"id": r.PathValue("id"), "message": "Model imported"})
}
func (s *store) piper(w http.ResponseWriter, r *http.Request) {
	mr, err := r.MultipartReader()
	if err != nil {
		fail(w, 400, "Invalid multipart request")
		return
	}
	stage, err := s.stage()
	if err != nil {
		fail(w, 500, "Cannot create model directory")
		return
	}
	defer os.RemoveAll(stage)
	var name, filename string
	var config []byte
	found := false
	for {
		part, e := mr.NextPart()
		if e == io.EOF {
			break
		}
		if e != nil {
			fail(w, 400, "Invalid multipart request")
			return
		}
		switch part.FormName() {
		case "name":
			b, e := io.ReadAll(io.LimitReader(part, 1025))
			if e != nil || len(b) > 1024 {
				fail(w, 400, "Invalid model name")
				return
			}
			name = string(b)
		case "config":
			config, e = io.ReadAll(io.LimitReader(part, 16<<20+1))
			if e != nil || len(config) > 16<<20 {
				fail(w, 413, "Config too large")
				return
			}
		case "onnx":
			if found {
				fail(w, 400, "Duplicate model file")
				return
			}
			found = true
			filename = filepath.Base(part.FileName())
			f, e := os.Create(filepath.Join(stage, "model"))
			if e != nil {
				fail(w, 500, "Cannot create model file")
				return
			}
			e = copyLimited(f, part, maxBytes)
			if closeErr := f.Close(); e == nil && closeErr != nil {
				e = storageError{closeErr}
			}
			if e != nil {
				uploadFailure(w, e, "Model file too large")
				return
			}
		}
		part.Close()
	}
	var c piperConfig
	if json.Unmarshal(config, &c) != nil {
		fail(w, 400, "Config file is not valid JSON")
		return
	}
	if c.Espeak == nil || len(c.Phoneme) == 0 {
		fail(w, 400, "Piper config requires espeak and a nonempty phoneme_id_map")
		return
	}
	parts := strings.Split(c.Espeak.Voice, "-")
	locale := strings.ToLower(parts[0])
	if len(parts) > 1 {
		locale += "_" + strings.ToUpper(parts[1])
	}
	if !localePattern.MatchString(locale) || len(parts) > 2 {
		fail(w, 400, "Config declares an unusable espeak voice")
		return
	}
	var slug strings.Builder
	for _, c := range strings.ToLower(strings.TrimSpace(name)) {
		if unicode.IsLetter(c) || unicode.IsNumber(c) || c == '_' {
			slug.WriteRune(c)
		} else {
			slug.WriteByte('_')
		}
	}
	speaker := slug.String()
	if speaker == "" || !found {
		fail(w, 400, "Invalid model name or missing model file")
		return
	}
	quality := "medium"
	if c.Audio.SampleRate > 0 && c.Audio.SampleRate <= 16000 {
		quality = "low"
	}
	id := "piper-" + locale + "-" + speaker + "-" + quality
	dest, e := Dir(s.root, id)
	if e != nil {
		fail(w, 400, "Invalid model name")
		return
	}
	if !strings.HasSuffix(filename, ".onnx") || filename == ".onnx" {
		filename = speaker + ".onnx"
	}
	if _, e = cleanPath(filename); e != nil {
		fail(w, 400, "Invalid filename")
		return
	}
	if e = os.Rename(filepath.Join(stage, "model"), filepath.Join(stage, filename)); e == nil {
		e = os.WriteFile(filepath.Join(stage, filename+".json"), config, 0644)
	}
	if e != nil {
		fail(w, 500, "Cannot write model")
		return
	}
	if e = publish(stage, dest); e != nil {
		if errors.Is(e, os.ErrExist) {
			fail(w, 409, "Model directory already exists")
		} else {
			fail(w, 500, "Could not publish model")
		}
		return
	}
	reply(w, 200, map[string]string{"id": id, "message": "Piper model imported"})
}

const (
	downloadHeaderTimeout = 30 * time.Second
	downloadReadTimeout   = 30 * time.Second
)

var downloadURLPattern = regexp.MustCompile(`(?i)https?://[^\s]+`)

type readTimeoutBody struct {
	io.ReadCloser
	cancel  context.CancelFunc
	timeout time.Duration
	timer   *time.Timer
}

func newReadTimeoutBody(body io.ReadCloser, cancel context.CancelFunc, timeout time.Duration) *readTimeoutBody {
	return &readTimeoutBody{ReadCloser: body, cancel: cancel, timeout: timeout}
}

func (b *readTimeoutBody) Read(p []byte) (int, error) {
	if b.timer == nil {
		b.timer = time.AfterFunc(b.timeout, b.cancel)
	} else {
		b.timer.Reset(b.timeout)
	}
	n, err := b.ReadCloser.Read(p)
	if !b.timer.Stop() && err == nil {
		err = fmt.Errorf("download stalled for %s: %w", b.timeout, context.DeadlineExceeded)
	}
	return n, err
}

func (b *readTimeoutBody) Close() error {
	b.cancel()
	return b.ReadCloser.Close()
}

func pullFailureCause(err error, token string) string {
	cause := downloadURLPattern.ReplaceAllString(err.Error(), "[URL redacted]")
	if token != "" {
		cause = strings.ReplaceAll(cause, token, "[token redacted]")
	}
	return cause
}

type downloadStatusError int

func (e downloadStatusError) Error() string {
	return fmt.Sprintf("Hugging Face returned HTTP %d while downloading", int(e))
}

func pullFailureMessage(err error) string {
	var status downloadStatusError
	switch {
	case errors.Is(err, errInstallationChanged):
		return "Model installation changed during download. Try again."
	case errors.Is(err, errIncompleteModel):
		return "Model pull failed: downloaded files are incomplete. Try again."
	case errors.Is(err, syscall.ENOSPC):
		return "Model pull failed: disk is full. Free disk space and try again."
	case errors.Is(err, os.ErrExist):
		return "Model directory already exists"
	case errors.As(err, &status):
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			return fmt.Sprintf("Hugging Face returned HTTP %d. Check your token's read permissions and accept the model's license on huggingface.co.", status)
		}
		return status.Error() + "."
	default:
		return "Model pull failed. See inference server logs for details."
	}
}

type pullRequest struct {
	ModelID string `json:"model_id"`
	Files   []struct {
		URL  string `json:"url"`
		Path string `json:"path"`
	} `json:"files"`
	Total int64  `json:"total_size"`
	Token string `json:"hf_token"`
}

func (s *store) pull(w http.ResponseWriter, r *http.Request) {
	var req pullRequest
	if json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req) != nil {
		fail(w, 400, "Invalid request")
		return
	}
	dest, err := Dir(s.root, req.ModelID)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	if len(req.Files) == 0 || len(req.Files) > maxEntries || strings.ContainsAny(req.Token, "\r\n") {
		fail(w, 400, "Invalid download request")
		return
	}
	seen := map[string]bool{}
	for _, f := range req.Files {
		p, e := cleanPath(f.Path)
		if e != nil || seen[p] || !validURL(f.URL) {
			fail(w, 400, "Invalid download URL or path")
			return
		}
		seen[p] = true
	}
	var upgrade *zonos3Install
	if isZonos3(req.ModelID) {
		inspected, err := s.snapshotZonos3(dest)
		if err == nil && len(inspected.missing) > 0 {
			for _, name := range inspected.missing {
				if !seen[filepath.FromSlash(name)] {
					fail(w, 400, "Missing ZONOS3 encoder: "+name)
					return
				}
			}
			upgrade = &inspected
			req.Total = max(0, req.Total-inspected.size)
		} else {
			for _, name := range zonos3Required {
				if !seen[filepath.FromSlash(name)] {
					fail(w, 400, "Missing ZONOS3 file: "+name)
					return
				}
			}
		}
	}
	stage, err := s.stage()
	if err != nil {
		log.Printf("ERROR Model pull %q failed: %s", req.ModelID, pullFailureCause(err, req.Token))
		fail(w, 500, pullFailureMessage(err))
		return
	}
	defer os.RemoveAll(stage)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	flusher, _ := w.(http.Flusher)
	emit := func(v any) {
		b, _ := json.Marshal(v)
		fmt.Fprintf(w, "data: %s\n\n", b)
		if flusher != nil {
			flusher.Flush()
		}
	}
	emit(map[string]any{"status": "downloading", "progress": 0})
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = downloadHeaderTimeout
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		u := next.URL
		host := strings.ToLower(u.Hostname())
		if u.Scheme != "https" || u.User != nil || u.Port() != "" || !(host == "huggingface.co" || strings.HasSuffix(host, ".huggingface.co") || strings.HasSuffix(host, ".hf.co")) {
			return errors.New("invalid redirect")
		}
		if host != "huggingface.co" {
			next.Header.Del("Authorization")
		}
		return nil
	}}
	var downloaded int64
	last := -1
	buf := make([]byte, 64<<10)
	for _, f := range req.Files {
		if upgrade != nil && !slices.Contains(upgrade.missing, f.Path) {
			continue
		}
		target := filepath.Join(stage, filepath.FromSlash(f.Path))
		if err = os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			break
		}
		requestContext, cancel := context.WithCancel(r.Context())
		var request *http.Request
		request, err = http.NewRequestWithContext(requestContext, "GET", f.URL, nil)
		if err != nil {
			cancel()
			break
		}
		if req.Token != "" {
			request.Header.Set("Authorization", "Bearer "+req.Token)
		}
		var response *http.Response
		response, err = client.Do(request)
		if err != nil {
			cancel()
			break
		}
		if response.StatusCode != 200 {
			response.Body.Close()
			cancel()
			err = downloadStatusError(response.StatusCode)
			break
		}
		response.Body = newReadTimeoutBody(response.Body, cancel, downloadReadTimeout)
		var out *os.File
		out, err = os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if err != nil {
			response.Body.Close()
			break
		}
		for {
			n, e := response.Body.Read(buf)
			if n > 0 {
				_, err = out.Write(buf[:n])
				if err != nil {
					break
				}
				downloaded += int64(n)
				progress := 0
				if req.Total > 0 {
					progress = int(float64(downloaded) * 100 / float64(req.Total))
					if progress > 99 {
						progress = 99
					}
				}
				if progress != last {
					last = progress
					emit(map[string]any{"status": "downloading", "progress": progress, "file": f.Path, "downloaded": downloaded, "total": req.Total})
				}
			}
			if e == io.EOF {
				break
			}
			if e != nil {
				err = e
				break
			}
		}
		response.Body.Close()
		if e := out.Close(); err == nil {
			err = e
		}
		if err != nil {
			break
		}
	}
	if err == nil {
		switch {
		case upgrade != nil:
			err = publishZonos3Upgrade(stage, dest, *upgrade)
		case isZonos3(req.ModelID):
			if err = requireStaged(stage, zonos3Required); err == nil {
				err = publish(stage, dest)
			}
		default:
			err = publish(stage, dest)
		}
	}
	if err != nil {
		log.Printf("ERROR Model pull %q failed: %s", req.ModelID, pullFailureCause(err, req.Token))
		emit(map[string]any{"status": "error", "message": pullFailureMessage(err)})
		return
	}
	emit(map[string]any{"status": "complete", "progress": 100, "downloaded": downloaded, "total": req.Total})
}
