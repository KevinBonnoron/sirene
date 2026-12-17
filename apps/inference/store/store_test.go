package store

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestDirRejectsTraversalAndSymlinks(t *testing.T) {
	root := t.TempDir()
	for _, id := range []string{"", ".", "..", "../outside", ".hidden", "a/b", `a\b`} {
		if _, err := Dir(root, id); err == nil {
			t.Errorf("accepted %q", id)
		}
	}
	t.Run("symlink", func(t *testing.T) {
		symlinkOrSkip(t, t.TempDir(), filepath.Join(root, "link"))
		if _, err := Dir(root, "link"); err == nil {
			t.Fatal("accepted symlink")
		}
	})
}

func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		const windowsPrivilegeNotHeld = syscall.Errno(1314)
		if os.IsPermission(err) || errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.ENOSYS) || errors.Is(err, windowsPrivilegeNotHeld) {
			t.Skipf("symlinks unavailable: %v", err)
		}
		t.Fatal(err)
	}
}
func TestArchiveTraversalIsNotPublished(t *testing.T) {
	root := t.TempDir()
	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	f, err := zw.Create("../escape")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.Write([]byte("bad"))
	if err = zw.Close(); err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("archive", "model.zip")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(archive.Bytes())
	_ = mw.Close()
	mux := http.NewServeMux()
	Register(mux, root, nil)
	req := httptest.NewRequest("POST", "/models/model/import", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 400 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if _, err = os.Stat(filepath.Join(root, "model")); !os.IsNotExist(err) {
		t.Fatal("partial model published")
	}
}
func TestPullRejectsUntrustedLocations(t *testing.T) {
	mux := http.NewServeMux()
	root := t.TempDir()
	Register(mux, root, nil)
	for _, tc := range []struct{ url, path string }{{"https://evil.example/a/b/resolve/main/file", "model"}, {"https://huggingface.co/a/b/resolve/main/file", "../escape"}, {"https://huggingface.co.evil.example/a/b/resolve/main/file", "model"}, {"http://huggingface.co/a/b/resolve/main/file", "model"}} {
		body := fmt.Sprintf(`{"model_id":"model","files":[{"url":%q,"path":%q}]}`, tc.url, tc.path)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("POST", "/models/pull", strings.NewReader(body)))
		if rec.Code != 400 {
			t.Errorf("%s %s: %d", tc.url, tc.path, rec.Code)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "model")); !os.IsNotExist(err) {
		t.Fatal("partial model published")
	}
}
func TestPublishDoesNotReplaceExistingModel(t *testing.T) {
	root := t.TempDir()
	dest := filepath.Join(root, "model")
	stage := filepath.Join(root, ".stage")
	if err := os.Mkdir(dest, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(stage, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "original"), []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "new"), []byte("new"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := publish(stage, dest); !os.IsExist(err) {
		t.Fatalf("expected conflict, got %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(dest, "original")); err != nil || string(b) != "old" {
		t.Fatal("existing model changed")
	}
}

func TestZonos3LegacyInstallationUpgrade(t *testing.T) {
	root := t.TempDir()
	dest := filepath.Join(root, "zonos3-mini-gguf")
	stage := filepath.Join(root, ".stage")
	for _, dir := range []string{dest, stage} {
		if err := os.MkdirAll(filepath.Join(dir, "gguf"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	legacy := []string{"backbone-ptq.gguf", "spk-encoder.gguf", "zac-keep2.gguf"}
	for _, name := range legacy {
		if err := os.WriteFile(filepath.Join(dest, "gguf", name), []byte("original"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	extra := filepath.Join(dest, "gguf", "user-file")
	if err := os.WriteFile(extra, []byte("keep"), 0644); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	Register(mux, root, nil)
	installed := func() bool {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", "/models", nil))
		var response struct {
			Installed []string `json:"installed"`
		}
		if rec.Code != 200 {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		for _, id := range response.Installed {
			if id == "zonos3-mini-gguf" {
				return true
			}
		}
		return false
	}
	if installed() {
		t.Fatal("legacy installation reported ready")
	}
	missing := []string{"gguf/zac-encoder.gguf", "gguf/ssl-teacher.gguf"}
	for _, name := range missing {
		if err := os.WriteFile(filepath.Join(stage, name), []byte("new"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	publishMu.RLock()
	snapshot, err := inspectZonos3(dest)
	publishMu.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(snapshot.missing, missing) {
		t.Fatalf("unexpected missing files: %v", snapshot.missing)
	}
	if err := publishZonos3Upgrade(stage, dest, snapshot); err != nil {
		t.Fatal(err)
	}
	if !installed() {
		t.Fatal("completed installation not reported ready")
	}
	for _, name := range legacy {
		b, err := os.ReadFile(filepath.Join(dest, "gguf", name))
		if err != nil || string(b) != "original" {
			t.Fatalf("existing file %s changed: %q, %v", name, b, err)
		}
	}
	if b, err := os.ReadFile(extra); err != nil || string(b) != "keep" {
		t.Fatalf("unrelated file changed: %q, %v", b, err)
	}
	if err := publishZonos3Upgrade(stage, dest, snapshot); !os.IsExist(err) {
		t.Fatalf("expected conflict on repeated upgrade, got %v", err)
	}
}

func TestHasFilesReportsInspectionFailure(t *testing.T) {
	found, err := hasFiles(filepath.Join(t.TempDir(), "missing"))
	if err == nil || found {
		t.Fatalf("hasFiles returned found=%v, err=%v", found, err)
	}
}

func TestUnicodeModelID(t *testing.T) {
	root := t.TempDir()
	id := "modèle-é"
	if err := os.Mkdir(filepath.Join(root, id), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, id, "model"), []byte("data"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Dir(root, id); err != nil {
		t.Fatalf("legacy Unicode ID rejected: %v", err)
	}
	mux := http.NewServeMux()
	Register(mux, root, nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/models", nil))
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var response struct {
		Installed []string `json:"installed"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Installed) != 1 || response.Installed[0] != id {
		t.Fatalf("Unicode model not listed: %v", response.Installed)
	}
}

func TestPiperPhonemeMapMustBeNonempty(t *testing.T) {
	for _, tc := range []struct {
		name       string
		phonemeMap string
		wantStatus int
	}{
		{name: "empty", phonemeMap: `{}`, wantStatus: 400},
		{name: "populated", phonemeMap: `{"a":[1]}`, wantStatus: 200},
	} {
		t.Run("import_"+tc.name, func(t *testing.T) {
			root := t.TempDir()
			var body bytes.Buffer
			mw := multipart.NewWriter(&body)
			if err := mw.WriteField("name", "Élodie"); err != nil {
				t.Fatal(err)
			}
			if err := mw.WriteField("config", `{"espeak":{"voice":"en-us"},"phoneme_id_map":`+tc.phonemeMap+`,"audio":{"sample_rate":22050}}`); err != nil {
				t.Fatal(err)
			}
			part, err := mw.CreateFormFile("onnx", "model.onnx")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = part.Write([]byte("model")); err != nil {
				t.Fatal(err)
			}
			if err = mw.Close(); err != nil {
				t.Fatal(err)
			}
			mux := http.NewServeMux()
			Register(mux, root, nil)
			req := httptest.NewRequest("POST", "/models/piper/import", &body)
			req.Header.Set("Content-Type", mw.FormDataContentType())
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d: %s", rec.Code, tc.wantStatus, rec.Body.String())
			}
		})

		t.Run("list_"+tc.name, func(t *testing.T) {
			root := t.TempDir()
			id := "piper-en_US-élodie-medium"
			if err := os.Mkdir(filepath.Join(root, id), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, id, "model.onnx"), []byte("model"), 0644); err != nil {
				t.Fatal(err)
			}
			config := `{"espeak":{"voice":"en-us"},"phoneme_id_map":` + tc.phonemeMap + `}`
			if err := os.WriteFile(filepath.Join(root, id, "model.onnx.json"), []byte(config), 0644); err != nil {
				t.Fatal(err)
			}
			mux := http.NewServeMux()
			Register(mux, root, nil)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest("GET", "/models", nil))
			var response struct {
				Custom []struct{ ID, Name string } `json:"custom"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			want := tc.wantStatus == 200
			hasCustom := len(response.Custom) != 0
			if hasCustom != want || hasCustom && (response.Custom[0].ID != id || response.Custom[0].Name != "Piper EN Élodie") {
				t.Fatalf("custom models %+v, phoneme map %s", response.Custom, tc.phonemeMap)
			}
		})
	}
}

type blockingExportWriter struct {
	header  http.Header
	buffer  bytes.Buffer
	started chan struct{}
	resume  chan struct{}
	once    sync.Once
}

func (w *blockingExportWriter) Header() http.Header { return w.header }
func (w *blockingExportWriter) WriteHeader(int)     {}
func (w *blockingExportWriter) Write(p []byte) (int, error) {
	w.once.Do(func() {
		close(w.started)
		<-w.resume
	})
	return w.buffer.Write(p)
}

func TestExportStreamsSnapshotWithoutBlockingPublication(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "model")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.onnx"), make([]byte, 5<<20), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "model.json"), []byte("original"), 0644); err != nil {
		t.Fatal(err)
	}
	w := &blockingExportWriter{header: make(http.Header), started: make(chan struct{}), resume: make(chan struct{})}
	req := httptest.NewRequest("GET", "/models/model/export", nil)
	req.SetPathValue("id", "model")
	done := make(chan struct{})
	go func() {
		(&store{root: root}).export(w, req)
		close(done)
	}()
	resume := sync.OnceFunc(func() { close(w.resume) })
	defer resume()
	select {
	case <-w.started:
	case <-done:
		t.Fatal("export returned without writing")
	case <-time.After(5 * time.Second):
		t.Fatal("export never started")
	}
	if !publishMu.TryLock() {
		t.Fatal("a stalled network write blocks publication")
	}
	publishMu.Unlock()
	if runtime.GOOS != "windows" {
		if err := os.Rename(dir, filepath.Join(root, "previous")); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "model.json"), []byte("replacement"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	resume()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("export did not complete")
	}
	z, err := zip.NewReader(bytes.NewReader(w.buffer.Bytes()), int64(w.buffer.Len()))
	if err != nil {
		t.Fatal(err)
	}
	f, err := z.Open("model.json")
	if err != nil {
		t.Fatal(err)
	}
	contents, err := io.ReadAll(f)
	f.Close()
	if err != nil || string(contents) != "original" {
		t.Fatalf("archive contents %q, err %v", contents, err)
	}
}

type recordingManager struct{ deletes int }

func (m *recordingManager) Unload(string, string) error { return nil }
func (m *recordingManager) BeforeDelete(os.FileInfo) error {
	m.deletes++
	return nil
}

func TestDeleteIsBusyWhileExporting(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "model")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.onnx"), make([]byte, 5<<20), 0644); err != nil {
		t.Fatal(err)
	}
	w := &blockingExportWriter{header: make(http.Header), started: make(chan struct{}), resume: make(chan struct{})}
	req := httptest.NewRequest("GET", "/models/model/export", nil)
	req.SetPathValue("id", "model")
	done := make(chan struct{})
	go func() {
		(&store{root: root}).export(w, req)
		close(done)
	}()
	resume := sync.OnceFunc(func() { close(w.resume) })
	defer resume()
	select {
	case <-w.started:
	case <-done:
		t.Fatal("export returned without writing")
	case <-time.After(5 * time.Second):
		t.Fatal("export never started")
	}
	manager := &recordingManager{}
	mux := http.NewServeMux()
	Register(mux, root, manager)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("DELETE", "/models/model", nil))
	if rec.Code != 409 || manager.deletes != 0 {
		t.Fatalf("delete during export: status %d, %d unloads: %s", rec.Code, manager.deletes, rec.Body.String())
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("model removed during export: %v", err)
	}
	resume()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("export did not complete")
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("DELETE", "/models/model", nil))
	if rec.Code != 200 || manager.deletes != 1 {
		t.Fatalf("delete after export: status %d, %d unloads: %s", rec.Code, manager.deletes, rec.Body.String())
	}
}

func TestExportRejectsSymlinksBeforeStreaming(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "model")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "model.onnx"), []byte("model"), 0644); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, "model.onnx", filepath.Join(dir, "model.onnx.json"))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/models/model/export", nil)
	req.SetPathValue("id", "model")
	(&store{root: root}).export(rec, req)
	if rec.Code != 422 || rec.Header().Get("Content-Type") != "application/json" || bytes.HasPrefix(rec.Body.Bytes(), []byte("PK")) {
		t.Fatalf("status %d, content type %q: %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	if exportBusy(mustStat(t, dir)) {
		t.Fatal("rejected export left the model busy")
	}
}

func mustStat(t *testing.T, p string) os.FileInfo {
	t.Helper()
	info, err := os.Lstat(p)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func TestLongPiperIDs(t *testing.T) {
	root := t.TempDir()
	id := "piper-en_US-" + strings.Repeat("a", 200) + "-medium"
	config := `{"espeak":{"voice":"en-us"},"phoneme_id_map":{"a":[1]}}`
	if err := os.Mkdir(filepath.Join(root, id), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, id, "model.onnx"), []byte("model"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, id, "model.onnx.json"), []byte(config), 0644); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	Register(mux, root, nil)
	listed := func() []string {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", "/models", nil))
		var response struct {
			Custom []struct{ ID string } `json:"custom"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, c := range response.Custom {
			ids = append(ids, c.ID)
		}
		return ids
	}
	if got := listed(); !slices.Equal(got, []string{id}) {
		t.Fatalf("long Piper ID not listed: %v", got)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("DELETE", "/models/"+id, nil))
	if rec.Code != 200 {
		t.Fatalf("delete status %d: %s", rec.Code, rec.Body.String())
	}
	body, contentType := multipartArchive(t, map[string]string{"model.onnx": "model", "model.onnx.json": config})
	req := httptest.NewRequest("POST", "/models/"+id+"/import", body)
	req.Header.Set("Content-Type", contentType)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 200 || len(listed()) != 1 {
		t.Fatalf("re-import status %d: %s", rec.Code, rec.Body.String())
	}

	var upload bytes.Buffer
	mw := multipart.NewWriter(&upload)
	_ = mw.WriteField("name", strings.Repeat("b", 200))
	_ = mw.WriteField("config", config)
	part, err := mw.CreateFormFile("onnx", "model.onnx")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("model"))
	_ = mw.Close()
	req = httptest.NewRequest("POST", "/models/piper/import", &upload)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 200 || len(listed()) != 2 {
		t.Fatalf("Piper import status %d: %s", rec.Code, rec.Body.String())
	}

	for _, tooLong := range []string{"piper-" + strings.Repeat("a", 250), strings.Repeat("a", 129)} {
		if _, err := Dir(root, tooLong); err == nil {
			t.Errorf("accepted %d-byte ID", len(tooLong))
		}
	}
}

type failingExportWriter struct{ http.ResponseWriter }

func (w failingExportWriter) Write([]byte) (int, error) {
	return 1, errors.New("write failed")
}

func TestExportAbortsPartialArchive(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "model"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "model", "model.onnx"), []byte("model"), 0644); err != nil {
		t.Fatal(err)
	}
	w := failingExportWriter{httptest.NewRecorder()}
	req := httptest.NewRequest("GET", "/models/model/export", nil)
	req.SetPathValue("id", "model")
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		(&store{root: root}).export(w, req)
	}()
	if recovered != http.ErrAbortHandler {
		t.Fatalf("panic %v, want http.ErrAbortHandler", recovered)
	}
	if !publishMu.TryLock() {
		t.Fatal("publication lock still held after aborted export")
	}
	publishMu.Unlock()
}

func TestReadTimeoutBodyCancelsStalledRead(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := server.Client().Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	body := newReadTimeoutBody(response.Body, cancel, 25*time.Millisecond)
	defer body.Close()
	if _, err = body.Read(make([]byte, 1)); !errors.Is(err, context.Canceled) {
		t.Fatal("stalled read did not time out")
	}
}

func TestPullFailureDiskFull(t *testing.T) {
	err := &os.PathError{Op: "write", Path: "/private/model", Err: syscall.ENOSPC}
	if got := pullFailureMessage(err); !strings.Contains(got, "disk is full") || strings.Contains(got, err.Path) {
		t.Fatalf("unexpected error message: %s", got)
	}
}

func TestPullFailureMessageForHTTPStatus(t *testing.T) {
	const token = "hf_secret"
	for _, tc := range []struct {
		status int
		want   string
	}{
		{401, "token"},
		{403, "token"},
		{404, "HTTP 404"},
		{503, "HTTP 503"},
	} {
		err := fmt.Errorf("%w (Bearer %s)", downloadStatusError(tc.status), token)
		got := pullFailureMessage(err)
		if !strings.Contains(got, tc.want) || strings.Contains(got, token) {
			t.Errorf("status %d: unexpected message %q", tc.status, got)
		}
	}
}

func TestPullFailureCauseRedactsSecrets(t *testing.T) {
	err := errors.New(`Get "HTTPS://signed.example/model?signature=signed-secret": bearer-secret`)
	cause := pullFailureCause(err, "bearer-secret")
	if strings.Contains(cause, "signed.example") || strings.Contains(cause, "signed-secret") || strings.Contains(cause, "bearer-secret") {
		t.Fatalf("unsafe failure cause: %s", cause)
	}
}
