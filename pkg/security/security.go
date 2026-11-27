package security

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	HeaderSignature        = "X-Pulse-Signature"
	HeaderTimestamp        = "X-Pulse-Timestamp"
	DefaultReplayWindowSec = 300
	RedactedMarker         = "[REDACTED]"
)

// VerifyResult contains the outcome of verifying an HMAC-SHA256 signed request.
type VerifyResult struct {
	Valid           bool   `json:"valid"`
	Reason          string `json:"reason"`
	TimestampSkew   int64  `json:"timestampSkewSec"`
	ReplayWindowSec int64  `json:"replayWindowSec"`
	CanonicalDigest string `json:"canonicalDigest"`
	MaskedExpected  string `json:"maskedExpected"`
}

var sensitiveHeaderNames = map[string]bool{
	"authorization":       true,
	"proxy-authorization": true,
	"x-pulse-signature":   true,
	"x-api-key":           true,
	"x-auth-token":        true,
	"cookie":              true,
	"set-cookie":          true,
}

var (
	jsonSecretPattern = regexp.MustCompile(`(?i)("?(?:secret|token|password|passwd|api_?key|authorization|x-pulse-signature)"?\s*:\s*)"([^"]*)"`)
	kvSecretPattern   = regexp.MustCompile(`(?i)\b(secret|token|password|api_?key|authorization|signature)=([^\s&]+)`)
	bearerPattern     = regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+[A-Za-z0-9\-._~+/]+=*`)
)

// BuildCanonicalPayload constructs the canonical string signed by HMAC-SHA256.
func BuildCanonicalPayload(timestampStr, method, path string, body []byte) string {
	m := strings.ToUpper(strings.TrimSpace(method))
	if m == "" {
		m = http.MethodGet
	}
	p := strings.TrimSpace(path)
	if p == "" {
		p = "/"
	}
	return timestampStr + "." + m + "." + p + "." + string(body)
}

// SignRequest computes the HMAC-SHA256 signature and timestamp string for a request.
func SignRequest(secret, method, path string, body []byte, ts time.Time) (signature string, timestampStr string) {
	tsStr := strconv.FormatInt(ts.Unix(), 10)
	canonical := BuildCanonicalPayload(tsStr, method, path, body)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(canonical))
	return hex.EncodeToString(mac.Sum(nil)), tsStr
}

// VerifyRequest validates X-Pulse-Signature and X-Pulse-Timestamp with replay protection.
func VerifyRequest(secret, method, path string, body []byte, signature, timestampStr string, replayWindow time.Duration, now time.Time) VerifyResult {
	if replayWindow <= 0 {
		replayWindow = DefaultReplayWindowSec * time.Second
	}
	winSec := int64(replayWindow.Seconds())

	if strings.TrimSpace(secret) == "" {
		return VerifyResult{Valid: false, Reason: "missing_secret", ReplayWindowSec: winSec}
	}
	sigTrimmed := strings.TrimSpace(signature)
	if sigTrimmed == "" {
		return VerifyResult{Valid: false, Reason: "missing_signature", ReplayWindowSec: winSec}
	}
	tsTrimmed := strings.TrimSpace(timestampStr)
	if tsTrimmed == "" {
		return VerifyResult{Valid: false, Reason: "missing_timestamp", ReplayWindowSec: winSec}
	}

	reqTS, err := parseTimestamp(tsTrimmed)
	if err != nil {
		return VerifyResult{Valid: false, Reason: "invalid_timestamp", ReplayWindowSec: winSec}
	}

	skew := now.Unix() - reqTS.Unix()
	absSkew := skew
	if absSkew < 0 {
		absSkew = -absSkew
	}
	if absSkew > winSec {
		return VerifyResult{
			Valid:           false,
			Reason:          "replay_window_exceeded",
			TimestampSkew:   skew,
			ReplayWindowSec: winSec,
		}
	}

	// Normalize optional v1= prefix if supplied.
	sigHex := strings.TrimPrefix(strings.ToLower(sigTrimmed), "v1=")
	providedBytes, err := hex.DecodeString(sigHex)
	if err != nil || len(providedBytes) != sha256.Size {
		return VerifyResult{
			Valid:           false,
			Reason:          "malformed_signature_hex",
			TimestampSkew:   skew,
			ReplayWindowSec: winSec,
		}
	}

	canonical := BuildCanonicalPayload(tsTrimmed, method, path, body)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(canonical))
	expectedBytes := mac.Sum(nil)
	expectedHex := hex.EncodeToString(expectedBytes)

	canonicalHash := sha256.Sum256([]byte(canonical))
	digestPrefix := hex.EncodeToString(canonicalHash[:6])

	masked := expectedHex[:6] + "..." + RedactedMarker
	if !hmac.Equal(expectedBytes, providedBytes) {
		return VerifyResult{
			Valid:           false,
			Reason:          "signature_mismatch",
			TimestampSkew:   skew,
			ReplayWindowSec: winSec,
			CanonicalDigest: digestPrefix,
			MaskedExpected:  masked,
		}
	}

	return VerifyResult{
		Valid:           true,
		Reason:          "verified",
		TimestampSkew:   skew,
		ReplayWindowSec: winSec,
		CanonicalDigest: digestPrefix,
		MaskedExpected:  masked,
	}
}

func parseTimestamp(raw string) (time.Time, error) {
	if unixSec, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return time.Unix(unixSec, 0).UTC(), nil
	}
	return time.Parse(time.RFC3339, raw)
}

// RedactHeaders clones headers and replaces sensitive credential values with [REDACTED].
func RedactHeaders(h http.Header) map[string]string {
	out := make(map[string]string, len(h))
	for k, vals := range h {
		lower := strings.ToLower(k)
		if sensitiveHeaderNames[lower] {
			out[k] = RedactedMarker
			continue
		}
		out[k] = RedactSecrets(strings.Join(vals, ", "))
	}
	return out
}

// RedactSecrets masks credentials, bearer tokens, and secret keys inside structured log lines.
func RedactSecrets(raw string) string {
	if raw == "" {
		return ""
	}
	res := jsonSecretPattern.ReplaceAllString(raw, `$1"`+RedactedMarker+`"`)
	res = kvSecretPattern.ReplaceAllString(res, `$1=`+RedactedMarker)
	res = bearerPattern.ReplaceAllString(res, `$1 `+RedactedMarker)
	return res
}

// RedactLogFields returns a copy of key/value log fields with sensitive entries redacted.
func RedactLogFields(fields map[string]string) map[string]string {
	out := make(map[string]string, len(fields))
	for k, v := range fields {
		lower := strings.ToLower(k)
		if sensitiveHeaderNames[lower] ||
			strings.Contains(lower, "secret") ||
			strings.Contains(lower, "token") ||
			strings.Contains(lower, "password") ||
			strings.Contains(lower, "signature") {
			out[k] = RedactedMarker
		} else {
			out[k] = RedactSecrets(v)
		}
	}
	return out
}
