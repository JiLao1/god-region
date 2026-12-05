// Package httpapi exposes the REST surface described by the data and interface
// contract. Handlers stay thin: they decode, delegate to a service, and map
// domain errors onto the documented status codes.
package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5/middleware"
)

// apiError is the documented error envelope.
type apiError struct {
	Code      string         `json:"code"`
	Message   string         `json:"message"`
	Details   map[string]any `json:"details,omitempty"`
	Retryable bool           `json:"retryable"`
}

// envelope is the documented success shape.
type envelope struct {
	Data       any    `json:"data"`
	ServerTime string `json:"server_time"`
}

func writeData(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(envelope{
		Data:       data,
		ServerTime: time.Now().UTC().Format("2006-01-02T15:04:05Z"),
	})
}

// writeError emits the documented error envelope. requestID comes from the
// request context so a reported failure can be correlated with the logs.
func writeError(w http.ResponseWriter, r *http.Request, status int, code, message string, details map[string]any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": apiError{
			Code:      code,
			Message:   message,
			Details:   details,
			Retryable: status >= 500 || status == http.StatusTooManyRequests,
		},
		"request_id": middleware.GetReqID(r.Context()),
	})
}

// maxBodyBytes bounds request bodies. It matches the interface contract's
// per-kind limits with headroom for JSON framing.
const maxBodyBytes = 1 << 20 // 1 MiB for JSON payloads

// decodeJSON reads a JSON body with a size cap.
//
// DisallowUnknownFields is deliberately NOT used: adding a field to the client
// must not break an older server, which the contract requires.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		return err
	}
	// Reject trailing content so a malformed request is not silently accepted.
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return errors.New("请求体包含多余内容")
	}
	return nil
}

// bearerToken extracts the access token from the Authorization header.
// Tokens are never accepted from a query string, since those end up in logs.
func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if len(h) <= len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return ""
	}
	return strings.TrimSpace(h[len(prefix):])
}

// parseVersionHeader reads an If-Match style version header.
func parseVersionHeader(r *http.Request) (int, bool, error) {
	raw := strings.TrimSpace(r.Header.Get("If-Match"))
	if raw == "" {
		return 0, false, nil
	}
	raw = strings.Trim(raw, `"`)
	if raw == "*" {
		return 0, false, nil
	}
	var v int
	if _, err := fmtSscan(raw, &v); err != nil {
		return 0, false, errors.New("版本号格式无效")
	}
	return v, true, nil
}

func logErr(r *http.Request, err error) {
	// Log the request id and error class only: message bodies and credentials
	// must never reach the log.
	log.Printf("request_id=%s error=%v", middleware.GetReqID(r.Context()), err)
}
