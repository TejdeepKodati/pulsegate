package security

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestHMACSignAndVerify(t *testing.T) {
	secret := "pg_test_secret_12345"
	now := time.Unix(1700000000, 0)
	body := []byte(`{"orderId":"ord-881","amount":499}`)

	sig, ts := SignRequest(secret, "POST", "/proxy/v1/orders", body, now)

	res := VerifyRequest(secret, "POST", "/proxy/v1/orders", body, sig, ts, 300*time.Second, now.Add(25*time.Second))
	if !res.Valid || res.Reason != "verified" {
		t.Fatalf("expected valid HMAC verification, got %+v", res)
	}

	// Prefix v1= should also validate cleanly.
	resPrefixed := VerifyRequest(secret, "POST", "/proxy/v1/orders", body, "v1="+sig, ts, 300*time.Second, now)
	if !resPrefixed.Valid {
		t.Fatalf("expected v1= prefixed signature to pass, got %+v", resPrefixed)
	}

	// Tampered body must be rejected.
	tampered := VerifyRequest(secret, "POST", "/proxy/v1/orders", []byte(`{"orderId":"ord-881","amount":999}`), sig, ts, 300*time.Second, now)
	if tampered.Valid || tampered.Reason != "signature_mismatch" {
		t.Fatalf("expected signature_mismatch on tampered body, got %+v", tampered)
	}
}

func TestHMACReplayWindowProtection(t *testing.T) {
	secret := "pg_test_secret_12345"
	now := time.Unix(1700001000, 0)
	body := []byte(`{"ping":1}`)

	oldTS := now.Add(-350 * time.Second)
	sig, ts := SignRequest(secret, "POST", "/api/simulate", body, oldTS)

	res := VerifyRequest(secret, "POST", "/api/simulate", body, sig, ts, 300*time.Second, now)
	if res.Valid || res.Reason != "replay_window_exceeded" {
		t.Fatalf("expected replay_window_exceeded, got %+v", res)
	}
}

func TestSecretRedaction(t *testing.T) {
	h := http.Header{}
	h.Set("Authorization", "Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig")
	h.Set("X-Pulse-Signature", "deadbeefcafebabe")
	h.Set("Content-Type", "application/json")

	redactedH := RedactHeaders(h)
	if redactedH["Authorization"] != RedactedMarker {
		t.Fatalf("expected Authorization redacted, got %q", redactedH["Authorization"])
	}
	if redactedH["X-Pulse-Signature"] != RedactedMarker {
		t.Fatalf("expected X-Pulse-Signature redacted, got %q", redactedH["X-Pulse-Signature"])
	}
	if redactedH["Content-Type"] != "application/json" {
		t.Fatalf("expected Content-Type preserved, got %q", redactedH["Content-Type"])
	}

	rawLog := `{"secret":"super_secret_val","user":"ops"} token=abc12345 Bearer mytokenxyz`
	sanitized := RedactSecrets(rawLog)
	if strings.Contains(sanitized, "super_secret_val") || strings.Contains(sanitized, "abc12345") || strings.Contains(sanitized, "mytokenxyz") {
		t.Fatalf("secret leaked in sanitized output: %s", sanitized)
	}
}

func BenchmarkHMACVerify(b *testing.B) {
	secret := "pg_bench_secret_key"
	now := time.Unix(1700000000, 0)
	body := []byte(`{"route":"/v1/telemetry","batch":30}`)
	sig, ts := SignRequest(secret, "POST", "/proxy/v1/telemetry", body, now)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		res := VerifyRequest(secret, "POST", "/proxy/v1/telemetry", body, sig, ts, 300*time.Second, now)
		if !res.Valid {
			b.Fatal("unexpected verify failure")
		}
	}
}
