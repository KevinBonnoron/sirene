package store

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

const maxBytes int64 = 8 << 30
const maxEntries = 512

const (
	maxIDRunes      = 128
	maxPiperIDRunes = 255
)

var idPattern = regexp.MustCompile(`^[\pL\pN_-][\pL\pN._-]*$`)
var localePattern = regexp.MustCompile(`^[a-z]{2,3}(_[A-Z]{2,3})?$`)
var publishMu sync.RWMutex

// Hold the publication lock until generation marks the model busy, so deletion cannot race a new request.
func Acquire(root, id string) (string, func(), error) {
	publishMu.RLock()
	dir, err := Dir(root, id)
	if err != nil {
		publishMu.RUnlock()
		return "", nil, err
	}
	return dir, publishMu.RUnlock, nil
}

func validID(id string) bool {
	limit := maxIDRunes
	if strings.HasPrefix(id, "piper-") {
		limit = maxPiperIDRunes
	}
	return utf8.RuneCountInString(id) <= limit && idPattern.MatchString(id)
}

func Dir(root, id string) (string, error) {
	if !validID(id) {
		return "", errors.New("Invalid model id")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	p := filepath.Join(root, id)
	if info, err := os.Lstat(p); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("Invalid model directory")
	} else if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	return p, nil
}

type modelManager interface {
	Unload(backend, id string) error
	BeforeDelete(os.FileInfo) error
}

type store struct {
	root    string
	models  modelManager
	inspect func(string) (zonos3Install, error)
}

func Register(mux *http.ServeMux, root string, models modelManager) {
	s := &store{root: root, models: models, inspect: inspectZonos3}
	mux.HandleFunc("GET /models", s.list)
	mux.HandleFunc("POST /models/pull", s.pull)
	mux.HandleFunc("POST /models/piper/import", s.piper)
	mux.HandleFunc("POST /models/unload", s.unloadModel)
	mux.HandleFunc("POST /models/{id}/import", s.importArchive)
	mux.HandleFunc("GET /models/{id}/export", s.export)
	mux.HandleFunc("DELETE /models/{id}", s.delete)
}
func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, status int, msg string) {
	reply(w, status, map[string]string{"detail": msg})
}
func (s *store) dir(w http.ResponseWriter, r *http.Request) (string, bool) {
	p, e := Dir(s.root, r.PathValue("id"))
	if e != nil {
		fail(w, 400, e.Error())
		return "", false
	}
	return p, true
}
func (s *store) stage() (string, error) {
	if err := os.MkdirAll(s.root, 0755); err != nil {
		return "", err
	}
	return os.MkdirTemp(s.root, ".import-")
}
func publish(stage, dest string) error {
	publishMu.Lock()
	defer publishMu.Unlock()
	info, err := os.Lstat(dest)
	if err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return os.ErrExist
		}
		files, err := hasFiles(dest)
		if err != nil {
			return err
		}
		if files {
			return os.ErrExist
		}
		if err = os.RemoveAll(dest); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	return os.Rename(stage, dest)
}

const zonos3ID = "zonos3-mini-gguf"

func isZonos3(id string) bool { return strings.EqualFold(id, zonos3ID) }

var (
	zonos3Core     = []string{"gguf/backbone-ptq.gguf", "gguf/spk-encoder.gguf", "gguf/zac-keep2.gguf"}
	zonos3Encoders = []string{"gguf/zac-encoder.gguf", "gguf/ssl-teacher.gguf"}
	zonos3Required = slices.Concat(zonos3Core, zonos3Encoders)

	errInstallationChanged = errors.New("model installation changed")
	errIncompleteModel     = errors.New("model files are incomplete")
)

type zonos3Install struct {
	missing []string
	size    int64
	dirs    []os.FileInfo
	files   map[string]os.FileInfo
}

func (current zonos3Install) preserves(previous zonos3Install) bool {
	if len(current.dirs) != len(previous.dirs) {
		return false
	}
	for i := range previous.dirs {
		if !os.SameFile(current.dirs[i], previous.dirs[i]) {
			return false
		}
	}
	for name, before := range previous.files {
		after, ok := current.files[name]
		if !ok || !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
			return false
		}
	}
	return true
}

// Identities come from open handles because on Windows os.SameFile would otherwise resolve both sides through the path later.
func statHandle(p string) (os.FileInfo, error) {
	info, err := os.Lstat(p)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return nil, os.ErrExist
	}
	if runtime.GOOS != "windows" {
		return info, nil
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.Stat()
}

func (s *store) snapshotZonos3(root string) (zonos3Install, error) {
	publishMu.RLock()
	defer publishMu.RUnlock()
	return s.inspect(root)
}

func inspectZonos3(root string) (zonos3Install, error) {
	var in zonos3Install
	for _, dir := range []string{root, filepath.Join(root, "gguf")} {
		info, err := statHandle(dir)
		if err != nil {
			return in, err
		}
		if !info.IsDir() {
			return in, os.ErrExist
		}
		in.dirs = append(in.dirs, info)
	}
	in.files = map[string]os.FileInfo{}
	for _, name := range zonos3Required {
		info, err := statHandle(filepath.Join(root, filepath.FromSlash(name)))
		if os.IsNotExist(err) && slices.Contains(zonos3Encoders, name) {
			in.missing = append(in.missing, name)
			continue
		}
		if err != nil {
			return in, err
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return in, os.ErrExist
		}
		in.files[name] = info
		in.size += info.Size()
	}
	return in, nil
}

func requireStaged(stage string, names []string) error {
	for _, name := range names {
		info, err := os.Lstat(filepath.Join(stage, filepath.FromSlash(name)))
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return fmt.Errorf("%w: %s", errIncompleteModel, name)
		}
	}
	return nil
}

func publishZonos3Upgrade(stage, dest string, inspected zonos3Install) error {
	if err := requireStaged(stage, inspected.missing); err != nil {
		return err
	}
	publishMu.Lock()
	defer publishMu.Unlock()
	current, err := inspectZonos3(dest)
	if os.IsNotExist(err) {
		return errInstallationChanged
	}
	if err != nil {
		return err
	}
	if !current.preserves(inspected) {
		return errInstallationChanged
	}
	if !slices.Equal(inspected.missing, current.missing) {
		return os.ErrExist
	}
	names := inspected.missing
	for i, name := range names {
		if err := os.Link(filepath.Join(stage, filepath.FromSlash(name)), filepath.Join(dest, filepath.FromSlash(name))); err != nil {
			for _, published := range names[:i] {
				_ = os.Remove(filepath.Join(dest, filepath.FromSlash(published)))
			}
			return err
		}
	}
	return nil
}

func hasFiles(root string) (bool, error) {
	found := false
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if p != root && !d.IsDir() {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found, err
}
func cleanPath(name string) (string, error) {
	if !filepath.IsLocal(name) || strings.ContainsAny(name, `:\`) || path.Clean(name) != name || name == "." {
		return "", errors.New("invalid path")
	}
	return filepath.FromSlash(name), nil
}

type piperConfig struct {
	Espeak *struct {
		Voice string `json:"voice"`
	} `json:"espeak"`
	Phoneme map[string][]int64 `json:"phoneme_id_map"`
	Audio   struct {
		SampleRate int `json:"sample_rate"`
	} `json:"audio"`
	NumSpeakers int            `json:"num_speakers"`
	SpeakerMap  map[string]int `json:"speaker_id_map"`
}

func (s *store) list(w http.ResponseWriter, r *http.Request) {
	installed := []string{}
	custom := []any{}
	entries, err := os.ReadDir(s.root)
	if err != nil && !os.IsNotExist(err) {
		fail(w, 500, "Cannot read model store")
		return
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || !validID(e.Name()) {
			continue
		}
		root := filepath.Join(s.root, e.Name())
		if isZonos3(e.Name()) {
			in, err := s.snapshotZonos3(root)
			if err == nil && len(in.missing) == 0 {
				installed = append(installed, e.Name())
			}
			continue
		}
		files, err := hasFiles(root)
		if err != nil || !files {
			continue
		}
		installed = append(installed, e.Name())
		var onnx string
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.Type().IsRegular() && strings.HasSuffix(d.Name(), ".onnx") {
				onnx = p
				return filepath.SkipAll
			}
			return nil
		})
		if onnx == "" {
			continue
		}
		b, err := os.ReadFile(onnx + ".json")
		if err != nil {
			continue
		}
		var c piperConfig
		if json.Unmarshal(b, &c) != nil || c.Espeak == nil || len(c.Phoneme) == 0 {
			continue
		}
		st, err := os.Stat(onnx)
		if err != nil {
			continue
		}
		rel, _ := filepath.Rel(root, onnx)
		parts := strings.Split(strings.TrimPrefix(e.Name(), "piper-"), "-")
		locale := strings.ToUpper(strings.Split(parts[0], "_")[0])
		speaker := "Custom"
		if len(parts) > 1 && parts[1] != "" {
			_, size := utf8.DecodeRuneInString(parts[1])
			speaker = strings.ToUpper(parts[1][:size]) + strings.ToLower(parts[1][size:])
		}
		voices := []map[string]string{}
		if c.NumSpeakers > 1 && len(c.SpeakerMap) > 0 {
			keys := make([]string, 0, len(c.SpeakerMap))
			for k := range c.SpeakerMap {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				voices = append(voices, map[string]string{"id": k, "label": k})
			}
		} else {
			voices = append(voices, map[string]string{"id": "default", "label": speaker})
		}
		custom = append(custom, map[string]any{"id": e.Name(), "name": "Piper " + locale + " " + speaker, "backend": "piper", "backendDisplayName": "Piper", "backendDescription": "Fast and lightweight offline TTS with a wide range of languages.", "description": "Piper - custom voice (" + c.Espeak.Voice + ").", "repo": "", "files": []string{filepath.ToSlash(rel), filepath.ToSlash(rel) + ".json"}, "size": st.Size(), "types": []string{"preset"}, "presetVoices": voices})
	}
	reply(w, 200, map[string]any{"installed": installed, "custom": custom})
}
func (s *store) unloadModel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Backend   string `json:"backend"`
		ModelPath string `json:"model_path"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		fail(w, 400, "Invalid request")
		return
	}
	err := os.ErrNotExist
	if s.models != nil {
		err = s.models.Unload(req.Backend, req.ModelPath)
	}
	if errors.Is(err, os.ErrNotExist) {
		fail(w, 404, "Model not currently loaded")
		return
	}
	if err != nil {
		fail(w, 409, err.Error())
		return
	}
	reply(w, 200, map[string]string{"message": fmt.Sprintf("Unloaded %s model from %s", req.Backend, req.ModelPath)})
}
func (s *store) delete(w http.ResponseWriter, r *http.Request) {
	p, ok := s.dir(w, r)
	if !ok {
		return
	}
	publishMu.Lock()
	defer publishMu.Unlock()
	info, err := os.Lstat(p)
	if os.IsNotExist(err) {
		fail(w, 404, "Model not found")
		return
	}
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		fail(w, 400, "Invalid model directory")
		return
	}
	if exportBusy(info) {
		fail(w, 409, "Model is being exported. Try again when the export finishes.")
		return
	}
	if s.models != nil {
		if err = s.models.BeforeDelete(info); err != nil {
			fail(w, 409, err.Error())
			return
		}
	}
	if os.RemoveAll(p) != nil {
		fail(w, 500, "Could not delete model")
		return
	}
	reply(w, 200, map[string]string{"message": fmt.Sprintf("Model %q deleted", r.PathValue("id"))})
}

type exportResponseWriter struct {
	http.ResponseWriter
	id      string
	started bool
}

func (w *exportResponseWriter) Write(p []byte) (int, error) {
	if !w.started {
		w.started = true
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="piper-%s.zip"`, w.id))
	}
	return w.ResponseWriter.Write(p)
}

type exportFile struct {
	name string
	file *os.File
}

var errUnsafeExport = errors.New("model contains links or special files")

// An open handle blocks deletion on Windows, so delete reports a model with an active export as busy instead of unloading it first.
var exports struct {
	sync.Mutex
	dirs []os.FileInfo
}

func exportBusy(dir os.FileInfo) bool {
	exports.Lock()
	defer exports.Unlock()
	return slices.ContainsFunc(exports.dirs, func(active os.FileInfo) bool { return os.SameFile(active, dir) })
}

type exportSnapshot struct {
	dir   os.FileInfo
	files []exportFile
}

func (e *exportSnapshot) Close() {
	for _, f := range e.files {
		f.file.Close()
	}
	exports.Lock()
	defer exports.Unlock()
	if i := slices.Index(exports.dirs, e.dir); i >= 0 {
		exports.dirs = slices.Delete(exports.dirs, i, i+1)
	}
}

func openExport(dir string) (*exportSnapshot, error) {
	publishMu.RLock()
	defer publishMu.RUnlock()
	info, err := statHandle(dir)
	if err != nil || !info.IsDir() {
		return nil, os.ErrNotExist
	}
	snapshot := &exportSnapshot{dir: info}
	exports.Lock()
	exports.dirs = append(exports.dirs, info)
	exports.Unlock()
	// Open handles pin one installation without holding the publication lock during network writes.
	err = filepath.WalkDir(dir, func(name string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return errUnsafeExport
		}
		if len(snapshot.files) == maxEntries {
			return errors.New("too many model files to export")
		}
		rel, err := filepath.Rel(dir, name)
		if err != nil {
			return err
		}
		f, err := os.Open(name)
		if err != nil {
			return err
		}
		snapshot.files = append(snapshot.files, exportFile{filepath.ToSlash(rel), f})
		if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
			return errUnsafeExport
		}
		return nil
	})
	if err != nil {
		snapshot.Close()
		return nil, err
	}
	return snapshot, nil
}

func (s *store) export(w http.ResponseWriter, r *http.Request) {
	p, ok := s.dir(w, r)
	if !ok {
		return
	}
	snapshot, err := openExport(p)
	switch {
	case errors.Is(err, os.ErrNotExist):
		fail(w, 404, "Model not found")
		return
	case errors.Is(err, errUnsafeExport):
		fail(w, 422, "Model contains links or special files and cannot be exported")
		return
	case err != nil:
		fail(w, 500, "Could not open model for export")
		return
	}
	defer snapshot.Close()
	ew := &exportResponseWriter{ResponseWriter: w, id: r.PathValue("id")}
	z := zip.NewWriter(ew)
	for _, f := range snapshot.files {
		var dst io.Writer
		dst, err = z.Create(f.name)
		if err == nil {
			_, err = io.Copy(dst, f.file)
		}
		if err != nil {
			break
		}
	}
	if err == nil {
		err = z.Close()
	}
	if err != nil {
		if ew.started {
			panic(http.ErrAbortHandler)
		}
		fail(w, 500, "Could not export model")
	}
}

func validURL(raw string) bool {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.Host != "huggingface.co" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	return len(parts) >= 5 && parts[0] != "" && parts[1] != "" && parts[2] == "resolve" && parts[3] != "" && parts[4] != "" && !strings.Contains(u.Path, "..")
}
