package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAuthenticationOptIn(t *testing.T) {
	for _, tc := range []struct {
		name, token, allow       string
		configOK                 bool
		unauthStatus, authStatus int
	}{
		{"closed", "", "", false, 401, 401},
		{"explicit opt in", "", "true", true, 204, 204},
		{"false is closed", "", "false", false, 401, 401},
		{"token takes precedence", "secret", "true", true, 401, 204},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("INFERENCE_AUTH_TOKEN", tc.token)
			t.Setenv("INFERENCE_ALLOW_NO_AUTH", tc.allow)
			t.Setenv("INFERENCE_DEVICE", "cpu")
			t.Setenv("INFERENCE_PORT", "8000")
			cfg, err := loadConfig()
			if (err == nil) != tc.configOK {
				t.Fatalf("loadConfig error = %v", err)
			}
			next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
			h := authenticate(cfg.token, cfg.allowNoAuth, next)
			for _, v := range []struct {
				path, method, header string
				want                 int
			}{
				{"/models", "GET", "", tc.unauthStatus},
				{"/models", "GET", "Bearer wrong", tc.unauthStatus},
				{"/models", "GET", "Bearer secret", tc.authStatus},
				{"/health", "GET", "", 204},
				{"/health", "POST", "", tc.unauthStatus},
			} {
				req := httptest.NewRequest(v.method, v.path, nil)
				req.Header.Set("Authorization", v.header)
				w := httptest.NewRecorder()
				h.ServeHTTP(w, req)
				if w.Code != v.want {
					t.Errorf("%s %s: got %d want %d", v.method, v.path, w.Code, v.want)
				}
			}
		})
	}
}
