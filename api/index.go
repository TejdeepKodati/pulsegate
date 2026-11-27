package handler

import (
	"net/http"
	"sync"

	"github.com/TejdeepKodati/pulsegate/internal/proxy"
)

var (
	once       sync.Once
	appHandler http.Handler
)

func initHandler() {
	once.Do(func() {
		engine := proxy.NewDefaultEngine()
		appHandler = proxy.NewHandler(engine, "")
	})
}

// Handler is the Vercel Go Serverless entrypoint routing /api/* through the PulseGate engine.
func Handler(w http.ResponseWriter, r *http.Request) {
	initHandler()
	appHandler.ServeHTTP(w, r)
}
