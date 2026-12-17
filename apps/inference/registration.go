package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"
)

type registration struct {
	mu          sync.RWMutex
	status, err string
}

func (r *registration) set(status, err string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.status, r.err = status, err
}

type registrationStatus struct {
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

func (r *registration) snapshot() registrationStatus {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return registrationStatus{r.status, r.err}
}

func registrationDetail(message, token, auth string) string {
	for _, secret := range []string{token, auth} {
		if secret != "" {
			message = strings.ReplaceAll(message, secret, "[redacted]")
		}
	}
	var out strings.Builder
	for _, ch := range message {
		if out.Len() >= 512 {
			break
		}
		if unicode.IsControl(ch) || unicode.IsSpace(ch) {
			ch = ' '
		}
		out.WriteRune(ch)
	}
	return strings.TrimSpace(out.String())
}

func (r *registration) run(ctx context.Context, auth string) {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("SIRENE_URL")), "/")
	token := strings.TrimSpace(os.Getenv("SIRENE_REGISTRATION_TOKEN"))
	if base == "" || token == "" {
		return
	}
	public := strings.TrimRight(strings.TrimSpace(os.Getenv("INFERENCE_PUBLIC_URL")), "/")
	if public == "" {
		if domain := strings.TrimSpace(os.Getenv("RAILWAY_PUBLIC_DOMAIN")); domain != "" {
			public = "https://" + domain
		} else if pod := strings.TrimSpace(os.Getenv("RUNPOD_POD_ID")); pod != "" {
			public = "https://" + pod + "-8000.proxy.runpod.net"
		}
	}
	if public == "" {
		r.set("failed", "INFERENCE_PUBLIC_URL is not set")
		return
	}
	host, _ := os.Hostname()
	name := envDefault("INFERENCE_NAME", envDefault("RAILWAY_SERVICE_NAME", host))
	payload, _ := json.Marshal(map[string]string{"name": name, "url": public, "authToken": auth})
	r.set("pending", "")
	client := &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			origin := via[0].URL
			if len(via) >= 10 || next.Method != http.MethodPost || next.URL.User != nil ||
				next.URL.Scheme != origin.Scheme || !strings.EqualFold(next.URL.Host, origin.Host) {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
	delays := []time.Duration{2, 4, 8, 16, 32}
	var message, detail string
	for attempt := 0; attempt <= len(delays); attempt++ {
		message, detail = "Sirene server unreachable", ""
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/inference-servers/register", bytes.NewReader(payload))
		if err != nil {
			message = "Invalid Sirene registration URL"
			break
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
		stop := false
		if err == nil {
			var body map[string]any
			decodeErr := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&body)
			res.Body.Close()
			if (res.StatusCode == 200 || res.StatusCode == 201) && decodeErr == nil && body != nil {
				r.set("registered", "")
				log.Printf("registered with Sirene")
				return
			}
			message = fmt.Sprintf("HTTP %d", res.StatusCode)
			if res.StatusCode == 200 || res.StatusCode == 201 {
				message = "unexpected response from Sirene"
			}
			if s, ok := body["message"].(string); ok {
				detail = registrationDetail(s, token, auth)
			}
			stop = res.StatusCode/100 == 3 || res.StatusCode == 400 || res.StatusCode == 401 || res.StatusCode == 403 || res.StatusCode == 404 || res.StatusCode == 405
		}
		if ctx.Err() != nil {
			return
		}
		if stop || attempt == len(delays) {
			break
		}
		timer := time.NewTimer(delays[attempt] * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
	r.set("failed", message)
	if detail != "" {
		message += ": " + detail
	}
	log.Printf("ERROR registration failed: %s", message)
}
