package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestWebSocketExcludesOrdinaryHTTPDeadline(t *testing.T) {
	timed := requestTimeout(5 * time.Millisecond)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
			t.Error("socket inherited short HTTP timeout")
		case <-time.After(20 * time.Millisecond):
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	out := httptest.NewRecorder()
	timed.ServeHTTP(out, httptest.NewRequest("GET", "/api/v1/ws", nil))
	if out.Code != 204 {
		t.Fatalf("socket response: %d", out.Code)
	}
}

func TestOrdinaryRequestsRetainDeadlineAndSocketRetainsCancellation(t *testing.T) {
	timed := requestTimeout(time.Millisecond)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	out := httptest.NewRecorder()
	timed.ServeHTTP(out, httptest.NewRequest("GET", "/api/v1/me", nil))
	if out.Code != 504 {
		t.Fatalf("ordinary request lost timeout: %d", out.Code)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	h := requestTimeout(time.Hour)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Context().Err() != context.Canceled {
			t.Fatal("client cancellation was lost")
		}
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/v1/ws", nil).WithContext(ctx))
}
