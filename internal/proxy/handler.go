package proxy

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/TejdeepKodati/pulsegate/internal/security"
)

type hmacVerifyRequest struct {
	Action          string `json:"action"` // "sign" or "verify"
	Secret          string `json:"secret"`
	Method          string `json:"method"`
	Path            string `json:"path"`
	Body            string `json:"body"`
	Signature       string `json:"signature"`
	Timestamp       string `json:"timestamp"`
	ReplayWindowSec int64  `json:"replayWindowSec"`
}

// NewHandler constructs the unified HTTP router shared by standalone and serverless entrypoints.
func NewHandler(engine *Engine, staticDir string) http.Handler {
	var fileServer http.Handler
	if staticDir != "" {
		if info, err := os.Stat(staticDir); err == nil && info.IsDir() {
			fileServer = http.FileServer(http.Dir(staticDir))
		}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setCORSHeaders(w)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		path := r.URL.Path
		switch {
		case path == "/health" || path == "/api/health":
			if r.Method != http.MethodGet {
				writeMethodNotAllowed(w, http.MethodGet)
				return
			}
			now := time.Now()
			writeJSON(w, http.StatusOK, map[string]any{
				"status":        "ok",
				"service":       "pulsegate",
				"version":       EngineVersion,
				"uptimeSeconds": int64(now.Sub(engine.startedAt).Seconds()),
				"timestamp":     now.UTC(),
			})

		case path == "/metrics" || path == "/api/metrics":
			if r.Method != http.MethodGet {
				writeMethodNotAllowed(w, http.MethodGet)
				return
			}
			w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, engine.PrometheusMetrics(time.Now()))

		case path == "/api/state":
			if r.Method != http.MethodGet {
				writeMethodNotAllowed(w, http.MethodGet)
				return
			}
			writeJSON(w, http.StatusOK, engine.Snapshot(time.Now()))

		case path == "/api/simulate":
			if r.Method != http.MethodPost {
				writeMethodNotAllowed(w, http.MethodPost)
				return
			}
			var req SimulateRequest
			if err := decodeJSONBody(r, &req); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			res := engine.SimulateBurst(r.Context(), req)
			writeJSON(w, http.StatusOK, res)

		case path == "/api/policy":
			if r.Method == http.MethodGet {
				writeJSON(w, http.StatusOK, engine.Snapshot(time.Now()).Policy)
				return
			}
			if r.Method != http.MethodPost {
				writeMethodNotAllowed(w, http.MethodPost)
				return
			}
			var patch PolicyPatch
			if err := decodeJSONBody(r, &patch); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			engine.ApplyPolicy(patch, time.Now())
			writeJSON(w, http.StatusOK, engine.Snapshot(time.Now()))

		case path == "/api/upstream/toggle":
			if r.Method != http.MethodPost {
				writeMethodNotAllowed(w, http.MethodPost)
				return
			}
			var req UpstreamToggleRequest
			if err := decodeJSONBody(r, &req); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			snap, ok := engine.ToggleUpstream(r.Context(), req)
			if !ok {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown_node_or_action"})
				return
			}
			writeJSON(w, http.StatusOK, snap)

		case path == "/api/hmac/verify":
			if r.Method != http.MethodPost {
				writeMethodNotAllowed(w, http.MethodPost)
				return
			}
			var req hmacVerifyRequest
			if err := decodeJSONBody(r, &req); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			handleHMAC(w, req)

		case path == "/api/reset":
			if r.Method != http.MethodPost {
				writeMethodNotAllowed(w, http.MethodPost)
				return
			}
			writeJSON(w, http.StatusOK, engine.Reset())

		case strings.HasPrefix(path, "/proxy"):
			engine.ServeReverseProxy(w, r)

		case strings.HasPrefix(path, "/api/"):
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "endpoint_not_found"})

		default:
			if fileServer == nil {
				writeJSON(w, http.StatusOK, map[string]any{
					"service": "pulsegate",
					"status":  "ok",
					"message": "PulseGate control-plane engine running. Build frontend/dist to serve UI.",
				})
				return
			}
			serveSPA(w, r, staticDir, fileServer)
		}
	})
}

func handleHMAC(w http.ResponseWriter, req hmacVerifyRequest) {
	now := time.Now().UTC()
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodPost
	}
	path := strings.TrimSpace(req.Path)
	if path == "" {
		path = "/proxy/v1/orders"
	}
	winSec := req.ReplayWindowSec
	if winSec <= 0 {
		winSec = security.DefaultReplayWindowSec
	}

	if strings.EqualFold(req.Action, "sign") {
		sig, ts := security.SignRequest(req.Secret, method, path, []byte(req.Body), now)
		hdrs := http.Header{}
		hdrs.Set("Authorization", "Bearer "+req.Secret)
		hdrs.Set(security.HeaderSignature, sig)
		hdrs.Set(security.HeaderTimestamp, ts)
		hdrs.Set("X-Pulse-Method", method)
		hdrs.Set("X-Pulse-Path", path)

		writeJSON(w, http.StatusOK, map[string]any{
			"action":          "sign",
			"signature":       sig,
			"timestamp":       ts,
			"canonicalString": security.BuildCanonicalPayload(ts, method, path, []byte(req.Body)),
			"redactedHeaders": security.RedactHeaders(hdrs),
			"redactedBody":    security.RedactSecrets(req.Body),
		})
		return
	}

	res := security.VerifyRequest(
		req.Secret,
		method,
		path,
		[]byte(req.Body),
		req.Signature,
		req.Timestamp,
		time.Duration(winSec)*time.Second,
		now,
	)

	hdrs := http.Header{}
	hdrs.Set(security.HeaderSignature, req.Signature)
	hdrs.Set(security.HeaderTimestamp, req.Timestamp)
	hdrs.Set("X-Pulse-Method", method)
	hdrs.Set("X-Pulse-Path", path)
	if req.Secret != "" {
		hdrs.Set("X-Api-Key", req.Secret)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"action":          "verify",
		"valid":           res.Valid,
		"reason":          res.Reason,
		"timestampSkew":   res.TimestampSkew,
		"replayWindowSec": res.ReplayWindowSec,
		"canonicalDigest": res.CanonicalDigest,
		"maskedExpected":  res.MaskedExpected,
		"redactedHeaders": security.RedactHeaders(hdrs),
		"redactedBody":    security.RedactSecrets(req.Body),
	})
}

func serveSPA(w http.ResponseWriter, r *http.Request, staticDir string, fileServer http.Handler) {
	cleaned := filepath.Clean(strings.TrimPrefix(r.URL.Path, "/"))
	if cleaned == "." || cleaned == "" {
		cleaned = "index.html"
	}
	candidate := filepath.Join(staticDir, cleaned)
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
		fileServer.ServeHTTP(w, r)
		return
	}
	// Fallback to index.html for SPA routes.
	indexPath := filepath.Join(staticDir, "index.html")
	if _, err := os.Stat(indexPath); err == nil {
		http.ServeFile(w, r, indexPath)
		return
	}
	http.NotFound(w, r)
}

func decodeJSONBody(r *http.Request, dst any) error {
	if r.Body == nil {
		return nil
	}
	defer r.Body.Close()
	data, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil
	}
	return json.Unmarshal(data, dst)
}

func setCORSHeaders(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Pulse-Signature, X-Pulse-Timestamp, X-Pulse-Client-Key")
}

func writeMethodNotAllowed(w http.ResponseWriter, allowed string) {
	w.Header().Set("Allow", allowed)
	writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
