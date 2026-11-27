package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/TejdeepKodati/pulsegate/internal/balancer"
	"github.com/TejdeepKodati/pulsegate/internal/proxy"
)

func main() {
	port := strings.TrimSpace(os.Getenv("PORT"))
	if port == "" {
		port = "8081"
	}
	staticDir := strings.TrimSpace(os.Getenv("STATIC_DIR"))
	if staticDir == "" {
		staticDir = "frontend/dist"
	}

	nodes := parseUpstreamEnv(os.Getenv("PULSEGATE_UPSTREAMS"))
	engine := proxy.NewEngine(proxy.EngineOptions{
		Nodes:      nodes,
		SeedWarmup: true,
	})

	handler := proxy.NewHandler(engine, staticDir)
	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	go func() {
		log.Printf("pulsegate server listening on :%s (staticDir=%s)", port, staticDir)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server failed: %v", err)
		}
	}()

	<-stop
	log.Println("shutting down pulsegate...")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("graceful shutdown error: %v", err)
	}
}

func parseUpstreamEnv(raw string) []balancer.NodeConfig {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return proxy.DefaultNodes()
	}
	parts := strings.Split(raw, ",")
	nodes := make([]balancer.NodeConfig, 0, len(parts))
	for i, part := range parts {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 || kv[0] == "" || kv[1] == "" {
			continue
		}
		nodes = append(nodes, balancer.NodeConfig{
			ID:            strings.TrimSpace(kv[0]),
			Region:        "custom",
			TargetURL:     strings.TrimSpace(kv[1]),
			Weight:        50 - i*10,
			BaseLatencyMs: float64(20 + i*12),
			FaultRate:     0.01,
		})
	}
	if len(nodes) == 0 {
		return proxy.DefaultNodes()
	}
	return nodes
}
