package httpx

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

func TestClientRetriesOn5xxThenSucceeds(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Internal-Token") != "tok" {
			t.Errorf("missing internal token header")
		}
		if calls.Add(1) == 1 {
			WriteError(w, http.StatusServiceUnavailable, "unavailable", "cold start")
			return
		}
		WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}))
	defer srv.Close()

	c := NewClient("test", srv.URL, "tok", 2*time.Second, 2, nil)
	c.baseDelay = time.Millisecond
	var out struct {
		Status string `json:"status"`
	}
	if err := c.DoJSON(context.Background(), http.MethodGet, "/thing", nil, &out); err != nil {
		t.Fatalf("DoJSON: %v", err)
	}
	if out.Status != "ok" || calls.Load() != 2 {
		t.Fatalf("status=%q calls=%d", out.Status, calls.Load())
	}
}

func TestClientDoesNotRetry4xx(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		WriteError(w, http.StatusConflict, "asset_not_ready", "asset is not ready")
	}))
	defer srv.Close()

	c := NewClient("test", srv.URL, "", 2*time.Second, 3, nil)
	c.baseDelay = time.Millisecond
	err := c.DoJSON(context.Background(), http.MethodPost, "/x", map[string]string{"a": "b"}, nil)
	if StatusOf(err) != http.StatusConflict || CodeOf(err) != "asset_not_ready" {
		t.Fatalf("unexpected error: %v (status=%d code=%q)", err, StatusOf(err), CodeOf(err))
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", calls.Load())
	}
}

func TestClientOpensCircuitAfterFailures(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		WriteError(w, http.StatusInternalServerError, "boom", "boom")
	}))
	defer srv.Close()

	br := NewBreaker(2, time.Minute)
	c := NewClient("test", srv.URL, "", 2*time.Second, 0, br)
	c.baseDelay = time.Millisecond
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if err := c.DoJSON(ctx, http.MethodGet, "/x", nil, nil); err == nil {
			t.Fatal("expected error")
		}
	}
	err := c.DoJSON(ctx, http.MethodGet, "/x", nil, nil)
	if !errors.Is(err, ErrCircuitOpen) {
		t.Fatalf("expected ErrCircuitOpen, got %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("server calls = %d, want 2 (third must be blocked)", calls.Load())
	}
}

func TestClientPropagatesTraceparent(t *testing.T) {
	tp := sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.AlwaysSample()))
	defer func() { _ = tp.Shutdown(context.Background()) }()
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.TraceContext{})

	var gotTraceparent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTraceparent = r.Header.Get("Traceparent")
		WriteJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))
	defer srv.Close()

	c := NewClient("test", srv.URL, "", 2*time.Second, 0, nil)
	var out map[string]bool
	if err := c.DoJSON(context.Background(), http.MethodGet, "/x", nil, &out); err != nil {
		t.Fatalf("DoJSON: %v", err)
	}
	if gotTraceparent == "" {
		t.Fatal("expected traceparent header to be propagated")
	}
	if !out["ok"] {
		t.Fatalf("unexpected body: %v", out)
	}
}

func TestDecodeJSONStrict(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/", jsonReader(`{"a":1,"extra":2}`))
	req.Header.Set("Content-Type", "application/json")
	var dst struct {
		A int `json:"a"`
	}
	if err := DecodeJSON(req, &dst, 1024); !errors.Is(err, ErrInvalidJSON) {
		t.Fatalf("unknown field: err = %v, want ErrInvalidJSON", err)
	}

	req = httptest.NewRequest(http.MethodPost, "/", jsonReader(`{"a":1}`))
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	if err := DecodeJSON(req, &dst, 1024); err != nil || dst.A != 1 {
		t.Fatalf("valid body: err=%v dst=%+v", err, dst)
	}

	req = httptest.NewRequest(http.MethodPost, "/", jsonReader(`{"a":1}`))
	req.Header.Set("Content-Type", "text/plain")
	if err := DecodeJSON(req, &dst, 1024); !errors.Is(err, ErrInvalidJSON) {
		t.Fatalf("bad content type: err = %v", err)
	}
}

func jsonReader(s string) io.ReadCloser { return io.NopCloser(strings.NewReader(s)) }
