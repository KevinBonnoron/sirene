package api

import "testing"

func testSessionAccess(t *testing.T, h *authzFixture) {
	newSession := func(t *testing.T, public bool) string {
		return h.seed(t, "sessions", map[string]any{"user": h.owner.id, "name": "Session", "public": public}).Id
	}
	private, public := newSession(t, false), newSession(t, true)
	pb, api := records("sessions"), "/api/sessions"
	h.each(t, func(t *testing.T, a actor) {
		own := a == h.owner
		for _, id := range []string{private, public} {
			h.list(t, a.jwt, pb, id, own)
			h.list(t, a.key, api, id, own)
			// Sharing opens the PocketBase view, not the personal history API.
			h.view(t, a.jwt, pb, id, own || id == public)
			h.view(t, a.key, api, id, own)
		}

		h.check(t, a.jwt, "POST", pb, map[string]any{"user": a.id, "name": "New"}, 200)
		h.check(t, a.key, "POST", api, map[string]any{"name": "New"}, 201)

		update, remove := 404, 404
		if own {
			update, remove = 200, 204
		}
		body := map[string]any{"name": "Renamed"}
		h.check(t, a.jwt, "PATCH", pb+"/"+public, body, update)
		h.check(t, a.key, "PATCH", api+"/"+public, body, update)
		share := map[string]any{"public": true}
		h.check(t, a.jwt, "PATCH", pb+"/"+newSession(t, false), share, update)
		h.check(t, a.key, "PATCH", api+"/"+newSession(t, false)+"/share", share, update)
		h.check(t, a.jwt, "DELETE", pb+"/"+newSession(t, true), nil, remove)
		h.check(t, a.key, "DELETE", api+"/"+newSession(t, true), nil, remove)
	})
}

func testGenerationAccess(t *testing.T, h *authzFixture) {
	voice := h.seed(t, "voices", map[string]any{"user": h.owner.id, "name": "Voice"})
	newGeneration := func(t *testing.T, public bool) string {
		return h.seed(t, "generations", map[string]any{
			"user": h.owner.id, "voice": voice.Id, "text": "Hello", "model": "test", "public": public,
		}).Id
	}
	private, public := newGeneration(t, false), newGeneration(t, true)
	pb, api := records("generations"), "/api/generations"
	h.each(t, func(t *testing.T, a actor) {
		own := a == h.owner
		// PocketBase also serves the per-server admin dashboard and shared audio.
		// Neither grants access to another user's Go history or deletion rights.
		for _, id := range []string{private, public} {
			h.list(t, a.jwt, pb, id, own || a == h.admin)
			h.list(t, a.key, api, id, own)
			h.view(t, a.jwt, pb, id, own || a == h.admin || id == public)
			h.view(t, a.key, api, id, own)
		}
		remove := 404
		if own {
			remove = 204
		}
		h.check(t, a.jwt, "DELETE", pb+"/"+newGeneration(t, true), nil, remove)
		h.check(t, a.key, "DELETE", api+"/"+newGeneration(t, true), nil, remove)
	})
}
