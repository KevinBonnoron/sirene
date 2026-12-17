package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tests"
	"github.com/pocketbase/pocketbase/tools/types"

	"github.com/KevinBonnoron/sirene/apps/server/internal/auth"
	"github.com/KevinBonnoron/sirene/apps/server/internal/generation"
	"github.com/KevinBonnoron/sirene/apps/server/internal/hooks"
	"github.com/KevinBonnoron/sirene/apps/server/internal/infsrv"
	"github.com/KevinBonnoron/sirene/apps/server/internal/sessions"
	"github.com/KevinBonnoron/sirene/apps/server/internal/settings"
	"github.com/KevinBonnoron/sirene/apps/server/internal/voices"
	_ "github.com/KevinBonnoron/sirene/apps/server/migrations"
)

type actor struct{ id, jwt, key string }

type authzFixture struct {
	app                 core.App
	mux                 http.Handler
	owner, other, admin actor
}

func TestAuthorization(t *testing.T) {
	app, err := tests.NewTestApp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Cleanup)
	hooks.Register(app)
	router, err := apis.NewRouter(app)
	if err != nil {
		t.Fatal(err)
	}
	voiceSvc := voices.New(app)
	Register(&core.ServeEvent{App: app, Router: router}, &Deps{
		Keys:       auth.NewAPIKeys(app),
		Invites:    auth.NewInvites(app),
		Voices:     voiceSvc,
		Generation: generation.New(app, nil, nil, voiceSvc),
		Sessions:   sessions.New(app),
		Settings:   settings.New(app),
		Servers:    infsrv.New(app, ""),
	})
	mux, err := router.BuildMux()
	if err != nil {
		t.Fatal(err)
	}
	h := &authzFixture{app: app, mux: mux}
	// The create hook makes the first account the only admin.
	h.admin = h.account(t, "admin")
	h.owner = h.account(t, "owner")
	h.other = h.account(t, "other")

	t.Run("voices", func(t *testing.T) { testVoiceAccess(t, h) })
	t.Run("sessions", func(t *testing.T) { testSessionAccess(t, h) })
	t.Run("generations", func(t *testing.T) { testGenerationAccess(t, h) })
	t.Run("users", func(t *testing.T) { testUserAccess(t, h) })
	t.Run("api_keys", func(t *testing.T) { testKeyAccess(t, h) })
	t.Run("settings", func(t *testing.T) { testSettingAccess(t, h) })
	t.Run("inference_servers", func(t *testing.T) { testServerAccess(t, h) })
	t.Run("invitations", func(t *testing.T) { testInvitationAccess(t, h) })
}

func (h *authzFixture) seed(t *testing.T, name string, fields map[string]any) *core.Record {
	t.Helper()
	col, err := h.app.FindCollectionByNameOrId(name)
	if err != nil {
		t.Fatal(err)
	}
	r := core.NewRecord(col)
	r.Load(fields)
	if err := h.app.Save(r); err != nil {
		t.Fatalf("seed %s: %v", name, err)
	}
	return r
}

func (h *authzFixture) account(t *testing.T, name string) actor {
	t.Helper()
	user := h.seed(t, "users", map[string]any{"email": name + "@example.com", "password": "test-password"})
	jwt, err := user.NewAuthToken()
	if err != nil {
		t.Fatal(err)
	}
	key := auth.GenerateSecret()
	h.seed(t, "api_keys", map[string]any{
		"user": user.Id, "name": name, "hash": auth.HashSecret(key), "prefix": key[:len(auth.KeyPrefix)+8],
		"lastUsedAt": types.NowDateTime(), // Keep asynchronous usage writes out of fixture teardown.
	})
	return actor{id: user.Id, jwt: jwt, key: key}
}

func (h *authzFixture) each(t *testing.T, check func(*testing.T, actor)) {
	t.Run("owner", func(t *testing.T) { check(t, h.owner) })
	t.Run("other", func(t *testing.T) { check(t, h.other) })
	t.Run("admin", func(t *testing.T) { check(t, h.admin) })
}

func records(collection string) string { return "/api/collections/" + collection + "/records" }

type formBody struct {
	contentType string
	data        []byte
}

func (h *authzFixture) check(t *testing.T, token, method, path string, body any, want int) []byte {
	t.Helper()
	var payload formBody
	switch b := body.(type) {
	case nil:
	case formBody:
		payload = b
	default:
		data, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		payload = formBody{"application/json", data}
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(payload.data))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if payload.contentType != "" {
		req.Header.Set("Content-Type", payload.contentType)
	}
	res := httptest.NewRecorder()
	h.mux.ServeHTTP(res, req)
	if res.Code != want {
		t.Fatalf("%s %s: got %d, want %d: %s", method, path, res.Code, want, res.Body)
	}
	return res.Body.Bytes()
}

type accessRecord struct{ ID, Email, Key string }

func (h *authzFixture) list(t *testing.T, token, path, id string, visible bool) accessRecord {
	t.Helper()
	data := h.check(t, token, "GET", path, nil, 200)
	var page struct{ Items []accessRecord }
	var dest any = &page.Items
	if strings.HasPrefix(path, "/api/collections/") {
		dest = &page
	}
	if err := json.Unmarshal(data, dest); err != nil || page.Items == nil {
		t.Fatalf("GET %s: invalid list: %s", path, data)
	}
	for _, item := range page.Items {
		if item.ID == id || (path == "/api/app-settings" && item.Key == id) {
			if !visible {
				t.Fatalf("GET %s: unexpectedly listed %s", path, id)
			}
			return item
		}
	}
	if visible {
		t.Fatalf("GET %s: missing %s", path, id)
	}
	return accessRecord{}
}

func (h *authzFixture) view(t *testing.T, token, path, id string, allowed bool) {
	t.Helper()
	if !allowed {
		h.check(t, token, "GET", path+"/"+id, nil, 404)
		return
	}
	data := h.check(t, token, "GET", path+"/"+id, nil, 200)
	var item accessRecord
	if err := json.Unmarshal(data, &item); err != nil || item.ID != id {
		t.Fatalf("GET %s/%s: wrong record: %s", path, id, data)
	}
}
