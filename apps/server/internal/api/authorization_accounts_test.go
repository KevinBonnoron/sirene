package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"testing"

	"github.com/KevinBonnoron/sirene/apps/server/internal/auth"
)

func testUserAccess(t *testing.T, h *authzFixture) {
	users := records("users")
	h.each(t, func(t *testing.T, a actor) {
		// Only PocketBase has an account directory. /me always identifies the caller.
		canRead := a == h.owner || a == h.admin
		row := h.list(t, a.jwt, users, h.owner.id, canRead)
		if canRead && row.Email != "owner@example.com" {
			t.Error("users.manageRule: owner email missing from directory")
		}
		h.view(t, a.jwt, users, h.owner.id, canRead)
		var me accessRecord
		data := h.check(t, a.key, "GET", "/api/me", nil, 200)
		if err := json.Unmarshal(data, &me); err != nil || me.ID != a.id {
			t.Fatalf("/me returned the wrong account: %s", data)
		}

		status := 404
		if canRead {
			status = 200
		}
		h.check(t, a.jwt, "PATCH", users+"/"+h.owner.id, map[string]any{"name": "Renamed"}, status)
		h.check(t, a.jwt, "PATCH", users+"/"+h.owner.id, map[string]any{"role": "admin"}, 404)
	})

	t.Run("disabled", func(t *testing.T) {
		u := h.account(t, "disabled")
		h.check(t, h.admin.jwt, "PATCH", users+"/"+u.id, map[string]any{"disabled": true}, 200)
		h.check(t, "", "POST", "/api/collections/users/auth-with-password", map[string]any{"identity": "disabled@example.com", "password": "test-password"}, 403)
		h.check(t, "", "POST", "/api/auth/login", map[string]any{"email": "disabled@example.com", "password": "test-password"}, 403)
		h.check(t, u.key, "GET", "/api/me", nil, 403)
	})

	t.Run("delete", func(t *testing.T) {
		// PocketBase permits self-deletion, not administrative deletion. Only Go
		// removes dependent records in order before deleting someone else's account.
		self := h.account(t, "self")
		h.check(t, self.key, "DELETE", "/api/users/"+self.id, nil, 403)
		h.check(t, self.jwt, "DELETE", users+"/"+self.id, nil, 204)
		h.check(t, h.admin.key, "DELETE", "/api/users/"+h.admin.id, nil, 400)

		target := h.account(t, "target")
		voice := h.seed(t, "voices", map[string]any{"user": target.id, "name": "Private"})
		gen := h.seed(t, "generations", map[string]any{"user": target.id, "voice": voice.Id, "text": "Hello", "model": "test"})
		session := h.seed(t, "sessions", map[string]any{"user": target.id, "generations": []string{gen.Id}})
		h.check(t, h.other.jwt, "DELETE", users+"/"+target.id, nil, 404)
		h.check(t, h.other.key, "DELETE", "/api/users/"+target.id, nil, 403)
		h.check(t, h.admin.jwt, "DELETE", users+"/"+target.id, nil, 404)
		h.check(t, h.admin.key, "DELETE", "/api/users/"+target.id, nil, 200)
		for name, id := range map[string]string{"users": target.id, "voices": voice.Id, "generations": gen.Id, "sessions": session.Id} {
			if _, err := h.app.FindRecordById(name, id); !errors.Is(err, sql.ErrNoRows) {
				t.Errorf("expected %s/%s to be gone, got %v", name, id, err)
			}
		}
	})
}

func testKeyAccess(t *testing.T, h *authzFixture) {
	h.each(t, func(t *testing.T, a actor) {
		// Only a browser session can mint or manage keys. Go returns the secret once.
		body := map[string]any{"name": "Integration"}
		h.check(t, a.jwt, "POST", records("api_keys"), body, 403)
		h.check(t, a.key, "GET", "/api/api-keys", nil, 403)
		h.check(t, a.jwt, "POST", "/api/api-keys", body, 201)

		key, err := auth.NewAPIKeys(h.app).Create(h.owner.id, "Target", nil)
		if err != nil {
			t.Fatal(err)
		}
		own := a == h.owner
		h.list(t, a.jwt, records("api_keys"), key.ID, own)
		h.list(t, a.jwt, "/api/api-keys", key.ID, own)

		status := 404
		if own {
			status = 204
		}
		// Go revokes in place for audit history; PocketBase deletes the row.
		h.check(t, a.jwt, "DELETE", "/api/api-keys/"+key.ID, nil, status)
		h.check(t, a.jwt, "DELETE", records("api_keys")+"/"+key.ID, nil, status)
	})
}

func testInvitationAccess(t *testing.T, h *authzFixture) {
	invite, err := auth.NewInvites(h.app).Create(h.admin.id, "invited@example.com")
	if err != nil {
		t.Fatal(err)
	}
	h.each(t, func(t *testing.T, a actor) {
		// The invitee follows a secret link without directory access. Only the
		// Go issuer can create an invitation and return its unhashed token.
		h.list(t, a.jwt, records("invitations"), invite.ID, a == h.admin)
		h.view(t, a.jwt, records("invitations"), invite.ID, a == h.admin)
		h.check(t, a.key, "GET", "/api/invitations/"+invite.Token, nil, 200)
		body := map[string]any{"email": "next@example.com"}
		h.check(t, a.jwt, "POST", records("invitations"), body, 403)
		status := 403
		if a == h.admin {
			status = 201
		}
		h.check(t, a.key, "POST", "/api/invitations", body, status)
	})
}
