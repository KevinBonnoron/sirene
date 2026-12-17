package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/KevinBonnoron/sirene/apps/inference/engine"
	"github.com/KevinBonnoron/sirene/apps/inference/store"
)

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
func handler(c config, g *Generation, m *monitor, reg *registration) http.Handler {
	mux := http.NewServeMux()
	g.Register(mux)
	store.Register(mux, c.models, g)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"status": "ok", "device": c.device, "gpu_memory": m.gpuMemory(), "backends": g.Backends(), "loaded_models": len(g.Loaded()), "registration": reg.snapshot()})
	})
	status := g.status
	mux.HandleFunc("GET /backends", func(w http.ResponseWriter, r *http.Request) {
		list := make([]map[string]any, 0)
		for _, name := range g.Backends() {
			list = append(list, status(name))
		}
		writeJSON(w, map[string]any{"backends": list})
	})
	mux.HandleFunc("GET /backends/{name}/status", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		for _, v := range g.Backends() {
			if name == v {
				writeJSON(w, status(name))
				return
			}
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc("GET /stats", m.stats)
	mux.HandleFunc("GET /logs", m.logsHandler)
	mux.HandleFunc("GET /events", m.events)
	return authenticate(c.token, c.allowNoAuth, mux)
}
func run() error {
	c, err := loadConfig()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(c.models, 0755); err != nil {
		return fmt.Errorf("models directory: %w", err)
	}
	if err = os.MkdirAll(c.cache, 0755); err != nil {
		return fmt.Errorf("cache directory: %w", err)
	}
	g := NewGeneration(c.models, c.cache, c.device)
	defer g.Close()
	m := newMonitor(c, g)
	log.SetOutput(m)
	engine.SetDiagnosticSink(m.engineLine)
	reg := &registration{status: "disabled"}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	go m.run(ctx)
	go reg.run(ctx, c.token)
	server := &http.Server{
		Addr:              c.address(),
		Handler:           handler(c, g, m, reg),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Minute,
		IdleTimeout:       90 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	log.Printf("inference listening on %s (device=%s)", server.Addr, c.device)
	select {
	case err = <-done:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		shutdown, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		if err = server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			return err
		}
		err = <-done
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	return nil
}
func main() {
	if err := run(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
