package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type config struct {
	host, port, models, cache, device, token string
	allowNoAuth                              bool
}

func loadConfig() (config, error) {
	c := config{host: envDefault("INFERENCE_HOST", "0.0.0.0"), port: envDefault("INFERENCE_PORT", envDefault("PORT", "8000")), models: envDefault("INFERENCE_MODELS_PATH", "data/models"), cache: envDefault("INFERENCE_CACHE_DIR", "data/cache/prompts"), device: strings.ToLower(envDefault("INFERENCE_DEVICE", "auto")), token: strings.TrimSpace(os.Getenv("INFERENCE_AUTH_TOKEN"))}
	if value := strings.TrimSpace(os.Getenv("INFERENCE_ALLOW_NO_AUTH")); value != "" {
		var err error
		c.allowNoAuth, err = strconv.ParseBool(value)
		if err != nil {
			return c, fmt.Errorf("invalid INFERENCE_ALLOW_NO_AUTH %q", value)
		}
	}
	if c.token == "" && !c.allowNoAuth {
		return c, errors.New("INFERENCE_AUTH_TOKEN is required unless INFERENCE_ALLOW_NO_AUTH=true")
	}
	port, err := strconv.Atoi(c.port)
	if err != nil || port < 1 || port > 65535 {
		return c, fmt.Errorf("invalid inference port %q", c.port)
	}
	switch c.device {
	case "auto":
		c.device = "cpu"
		if cmd, err := exec.LookPath("nvidia-smi"); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			if exec.CommandContext(ctx, cmd, "-L").Run() == nil {
				c.device = "cuda"
			}
			cancel()
		}
	case "cpu", "cuda":
	default:
		return c, fmt.Errorf("invalid INFERENCE_DEVICE %q", c.device)
	}
	if c.models, err = filepath.Abs(c.models); err != nil {
		return c, err
	}
	if c.cache, err = filepath.Abs(c.cache); err != nil {
		return c, err
	}
	return c, nil
}
func envDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
func (c config) address() string { return net.JoinHostPort(c.host, c.port) }
func authenticate(token string, allowNoAuth bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (token == "" && allowNoAuth) || ((r.Method == http.MethodGet || r.Method == http.MethodHead) && strings.TrimRight(r.URL.Path, "/") == "/health") {
			next.ServeHTTP(w, r)
			return
		}
		parts := strings.Fields(r.Header.Get("Authorization"))
		if token == "" || len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || subtle.ConstantTimeCompare([]byte(parts[1]), []byte(token)) != 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("{\"detail\":\"Unauthorized\"}\n"))
			return
		}
		next.ServeHTTP(w, r)
	})
}
