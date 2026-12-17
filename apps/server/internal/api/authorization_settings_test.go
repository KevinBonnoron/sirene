package api

import "testing"

func testSettingAccess(t *testing.T, h *authzFixture) {
	h.each(t, func(t *testing.T, a actor) {
		key := "provider_" + a.id
		setting := h.seed(t, "settings", map[string]any{"user": h.owner.id, "key": key, "value": "original"})
		own := a == h.owner
		h.list(t, a.jwt, records("settings"), setting.Id, own)
		h.list(t, a.key, "/api/app-settings", key, own)

		// Go addresses a key in the caller's namespace, not a row ID. A successful
		// upsert or delete by another user must leave the owner's value intact.
		body := map[string]any{"key": key, "value": "changed"}
		update, remove := 404, 404
		if own {
			update, remove = 200, 204
		}
		path := records("settings") + "/" + setting.Id
		h.check(t, a.jwt, "PATCH", path, map[string]any{"value": "edited"}, update)
		h.check(t, a.key, "PUT", "/api/app-settings", body, 200)
		want := "original"
		if own {
			want = "changed"
		}
		r, err := h.app.FindRecordById("settings", setting.Id)
		if err != nil || r.GetString("value") != want {
			t.Fatalf("expected owner's setting to be %q after PUT: %v", want, err)
		}
		h.check(t, a.key, "DELETE", "/api/app-settings/"+key, nil, 200)
		h.view(t, h.owner.jwt, records("settings"), setting.Id, !own)
		second := h.seed(t, "settings", map[string]any{"user": h.owner.id, "key": key + "_second", "value": "original"})
		h.check(t, a.jwt, "DELETE", records("settings")+"/"+second.Id, nil, remove)
	})
}

func testServerAccess(t *testing.T, h *authzFixture) {
	srv := h.seed(t, "inference_servers", map[string]any{
		"name": "Worker", "url": "https://worker.example.com", "lastHealth": map[string]any{"status": "offline"},
	})
	h.each(t, func(t *testing.T, a actor) {
		// The model picker reads server availability through PocketBase. Fleet
		// administration, including its Go list, is restricted to the admin.
		h.list(t, a.jwt, records("inference_servers"), srv.Id, true)
		if a == h.admin {
			h.list(t, a.key, "/api/inference-servers", srv.Id, true)
		} else {
			h.check(t, a.key, "GET", "/api/inference-servers", nil, 403)
		}
		body := map[string]any{"name": "Renamed"}
		h.check(t, a.jwt, "PATCH", records("inference_servers")+"/"+srv.Id, body, 403)
		status := 403
		if a == h.admin {
			status = 200
		}
		h.check(t, a.key, "PATCH", "/api/inference-servers/"+srv.Id, body, status)
	})
}
