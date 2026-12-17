package store

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

func writeZonos3Files(t *testing.T, root string, content map[string]string) {
	t.Helper()
	for name, data := range content {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func legacyZonos3(t *testing.T, root string, with ...string) string {
	t.Helper()
	dest := filepath.Join(root, zonos3ID)
	files := map[string]string{}
	for _, name := range append(append([]string{}, zonos3Core...), with...) {
		files[name] = "original"
	}
	writeZonos3Files(t, dest, files)
	return dest
}

func inspected(t *testing.T, dest string) zonos3Install {
	t.Helper()
	publishMu.RLock()
	defer publishMu.RUnlock()
	in, err := inspectZonos3(dest)
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func TestZonos3UpgradeOneMissingEncoder(t *testing.T) {
	root := t.TempDir()
	dest := legacyZonos3(t, root, "gguf/zac-encoder.gguf")
	in := inspected(t, dest)
	if len(in.missing) != 1 || in.missing[0] != "gguf/ssl-teacher.gguf" {
		t.Fatalf("unexpected missing files: %v", in.missing)
	}
	stage := filepath.Join(root, ".stage")
	writeZonos3Files(t, stage, map[string]string{"gguf/ssl-teacher.gguf": "new"})
	if err := publishZonos3Upgrade(stage, dest, in); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dest, "gguf", "ssl-teacher.gguf")); err != nil || string(b) != "new" {
		t.Fatalf("encoder not published: %q, %v", b, err)
	}
}

func TestZonos3UpgradeRejectsEmptyOrMissingStagedEncoder(t *testing.T) {
	root := t.TempDir()
	dest := legacyZonos3(t, root)
	in := inspected(t, dest)
	stage := filepath.Join(root, ".stage")
	writeZonos3Files(t, stage, map[string]string{"gguf/zac-encoder.gguf": "new", "gguf/ssl-teacher.gguf": ""})
	err := publishZonos3Upgrade(stage, dest, in)
	if !errors.Is(err, errIncompleteModel) {
		t.Fatalf("expected incomplete model error, got %v", err)
	}
	for _, name := range zonos3Encoders {
		if _, err := os.Lstat(filepath.Join(dest, filepath.FromSlash(name))); !os.IsNotExist(err) {
			t.Fatalf("%s was published after failed validation: %v", name, err)
		}
	}
	if err := os.Remove(filepath.Join(stage, "gguf", "ssl-teacher.gguf")); err != nil {
		t.Fatal(err)
	}
	if err := publishZonos3Upgrade(stage, dest, in); !errors.Is(err, errIncompleteModel) {
		t.Fatalf("expected incomplete model error for absent file, got %v", err)
	}
	if again := inspected(t, dest); len(again.missing) != 2 {
		t.Fatalf("installation changed: %v", again.missing)
	}
}

func TestZonos3UpgradeRejectsReplacedInstallation(t *testing.T) {
	root := t.TempDir()
	dest := legacyZonos3(t, root)
	in := inspected(t, dest)
	if err := os.RemoveAll(dest); err != nil {
		t.Fatal(err)
	}
	replacement := map[string]string{}
	for _, name := range zonos3Core {
		replacement[name] = "replacement installation"
	}
	writeZonos3Files(t, dest, replacement)
	stage := filepath.Join(root, ".stage")
	writeZonos3Files(t, stage, map[string]string{"gguf/zac-encoder.gguf": "new", "gguf/ssl-teacher.gguf": "new"})
	if err := publishZonos3Upgrade(stage, dest, in); !errors.Is(err, errInstallationChanged) {
		t.Fatalf("expected changed installation, got %v", err)
	}
	for _, name := range zonos3Encoders {
		if _, err := os.Lstat(filepath.Join(dest, filepath.FromSlash(name))); !os.IsNotExist(err) {
			t.Fatalf("%s linked into replaced installation: %v", name, err)
		}
	}
}

func TestZonos3UpgradeRejectsDeletedInstallation(t *testing.T) {
	root := t.TempDir()
	dest := legacyZonos3(t, root)
	in := inspected(t, dest)
	if err := os.RemoveAll(dest); err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(root, ".stage")
	writeZonos3Files(t, stage, map[string]string{"gguf/zac-encoder.gguf": "new", "gguf/ssl-teacher.gguf": "new"})
	if err := publishZonos3Upgrade(stage, dest, in); !errors.Is(err, errInstallationChanged) {
		t.Fatalf("expected changed installation, got %v", err)
	}
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		t.Fatalf("deleted installation was recreated: %v", err)
	}
}

func TestZonos3UpgradeRejectsReplacementWithSameSizeAndTime(t *testing.T) {
	root := t.TempDir()
	dest := legacyZonos3(t, root)
	in := inspected(t, dest)
	previous := filepath.Join(root, "previous")
	if err := os.Rename(dest, previous); err != nil {
		t.Fatal(err)
	}
	replacement := map[string]string{}
	for _, name := range zonos3Core {
		replacement[name] = "original"
	}
	writeZonos3Files(t, dest, replacement)
	for _, name := range zonos3Core {
		st, err := os.Stat(filepath.Join(previous, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		if err = os.Chtimes(filepath.Join(dest, filepath.FromSlash(name)), st.ModTime(), st.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
	stage := filepath.Join(root, ".stage")
	writeZonos3Files(t, stage, map[string]string{"gguf/zac-encoder.gguf": "new", "gguf/ssl-teacher.gguf": "new"})
	if err := publishZonos3Upgrade(stage, dest, in); !errors.Is(err, errInstallationChanged) {
		t.Fatalf("expected changed installation, got %v", err)
	}
	for _, name := range zonos3Encoders {
		if _, err := os.Lstat(filepath.Join(dest, filepath.FromSlash(name))); !os.IsNotExist(err) {
			t.Fatalf("%s linked into replaced installation: %v", name, err)
		}
	}
}

func TestZonos3ListInspectsUnderPublicationLock(t *testing.T) {
	root := t.TempDir()
	legacyZonos3(t, root, "gguf/zac-encoder.gguf", "gguf/ssl-teacher.gguf")
	inspected := false
	s := &store{root: root, inspect: func(dir string) (zonos3Install, error) {
		inspected = true
		if publishMu.TryLock() {
			publishMu.Unlock()
			t.Fatal("list inspected ZONOS3 without the publication lock")
		}
		return inspectZonos3(dir)
	}}
	rec := httptest.NewRecorder()
	s.list(rec, httptest.NewRequest("GET", "/models", nil))
	if !inspected || !strings.Contains(rec.Body.String(), zonos3ID) {
		t.Fatalf("complete installation not inspected and listed: %s", rec.Body.String())
	}
	if !publishMu.TryLock() {
		t.Fatal("publication lock still held after list")
	}
	publishMu.Unlock()
}

func TestZonos3CaseVariantsAreValidated(t *testing.T) {
	const variant = "ZONOS3-Mini-GGUF"
	root := t.TempDir()
	mux := http.NewServeMux()
	Register(mux, root, nil)
	body, contentType := multipartArchive(t, map[string]string{"gguf/backbone-ptq.gguf": "data"})
	req := httptest.NewRequest("POST", "/models/"+variant+"/import", body)
	req.Header.Set("Content-Type", contentType)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 400 {
		t.Fatalf("incomplete import status %d: %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Lstat(filepath.Join(root, variant)); !os.IsNotExist(err) {
		t.Fatalf("incomplete archive was published: %v", err)
	}
	pull := `{"model_id":"` + variant + `","files":[{"url":"https://huggingface.co/a/b/resolve/main/f","path":"gguf/backbone-ptq.gguf"}]}`
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("POST", "/models/pull", strings.NewReader(pull)))
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "ZONOS3") {
		t.Fatalf("incomplete pull status %d: %s", rec.Code, rec.Body.String())
	}
	writeZonos3Files(t, filepath.Join(root, variant), map[string]string{"gguf/backbone-ptq.gguf": "data"})
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/models", nil))
	if strings.Contains(rec.Body.String(), variant) {
		t.Fatalf("incomplete installation listed: %s", rec.Body.String())
	}
}

func multipartArchive(t *testing.T, files map[string]string) (*bytes.Buffer, string) {
	t.Helper()
	var archive bytes.Buffer
	z := zip.NewWriter(&archive)
	for name, data := range files {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(w, data); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("archive", "model.zip")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write(archive.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err = mw.Close(); err != nil {
		t.Fatal(err)
	}
	return &body, mw.FormDataContentType()
}

func TestZonos3ArchiveImportRequiresEveryFile(t *testing.T) {
	root := t.TempDir()
	mux := http.NewServeMux()
	Register(mux, root, nil)
	do := func(files map[string]string) *httptest.ResponseRecorder {
		body, contentType := multipartArchive(t, files)
		req := httptest.NewRequest("POST", "/models/"+zonos3ID+"/import", body)
		req.Header.Set("Content-Type", contentType)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}
	files := map[string]string{}
	for _, name := range zonos3Required {
		files[name] = "data"
	}
	for _, broken := range []func(map[string]string){
		func(f map[string]string) { delete(f, "gguf/ssl-teacher.gguf") },
		func(f map[string]string) { f["gguf/zac-encoder.gguf"] = "" },
	} {
		partial := map[string]string{}
		for k, v := range files {
			partial[k] = v
		}
		broken(partial)
		if rec := do(partial); rec.Code != 400 {
			t.Fatalf("incomplete archive status %d: %s", rec.Code, rec.Body.String())
		}
		if _, err := os.Lstat(filepath.Join(root, zonos3ID)); !os.IsNotExist(err) {
			t.Fatalf("incomplete archive was published: %v", err)
		}
	}
	if rec := do(files); rec.Code != 200 {
		t.Fatalf("complete archive status %d: %s", rec.Code, rec.Body.String())
	}
}

type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }

func TestUploadFailureSeparatesSizeLimitFromStorage(t *testing.T) {
	src := func() io.Reader { return strings.NewReader("0123456789") }
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"size", copyLimited(io.Discard, src(), 4), 413},
		{"disk full", copyLimited(failingWriter{&os.PathError{Op: "write", Err: syscall.ENOSPC}}, src(), 100), 507},
		{"write", copyLimited(failingWriter{errors.New("i/o error")}, src(), 100), 500},
		{"close", storageError{errors.New("close failed")}, 500},
		{"read", copyLimited(io.Discard, io.MultiReader(strings.NewReader("ab"), failingReader{}), 100), 400},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		uploadFailure(rec, c.err, "too large")
		if rec.Code != c.want {
			t.Errorf("%s: status %d, want %d (%v)", c.name, rec.Code, c.want, c.err)
		}
	}
	if err := copyLimited(io.Discard, src(), 10); err != nil {
		t.Fatalf("upload at the limit rejected: %v", err)
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

func TestReadTimeoutBodyIgnoresTimeBetweenReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		r, w := io.Pipe()
		defer r.Close()
		defer w.Close()
		body := newReadTimeoutBody(r, cancel, time.Second)
		go func() {
			for range 2 {
				time.Sleep(750 * time.Millisecond)
				if _, err := w.Write([]byte("a")); err != nil {
					return
				}
			}
			<-ctx.Done()
			w.CloseWithError(ctx.Err())
		}()
		var buf [1]byte
		for range 2 {
			if _, err := body.Read(buf[:]); err != nil || ctx.Err() != nil {
				t.Fatalf("old timeout interrupted an active download: %v, %v", err, ctx.Err())
			}
		}
		time.Sleep(2 * time.Second)
		if ctx.Err() != nil {
			t.Fatal("context canceled while no read was pending")
		}
		if _, err := body.Read(buf[:]); !errors.Is(err, context.Canceled) {
			t.Fatalf("stalled read was not canceled: %v", err)
		}
	})
}
