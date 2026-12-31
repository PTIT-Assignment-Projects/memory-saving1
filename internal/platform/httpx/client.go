package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

var ErrCircuitOpen = errors.New("circuit breaker open")

// HTTPError là lỗi có cấu trúc trả về từ service nội bộ.
type HTTPError struct {
	Status  int
	Code    string
	Message string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("upstream status %d (%s): %s", e.Status, e.Code, e.Message)
}

func StatusOf(err error) int {
	var he *HTTPError
	if errors.As(err, &he) {
		return he.Status
	}
	return 0
}

func CodeOf(err error) string {
	var he *HTTPError
	if errors.As(err, &he) {
		return he.Code
	}
	return ""
}

func MessageOf(err error) string {
	var he *HTTPError
	if errors.As(err, &he) {
		return he.Message
	}
	return ""
}

// Client gọi JSON tới service nội bộ. Mọi call đều phải idempotent ở phía server
// (ID do client sinh hoặc khóa tự nhiên) để retry an toàn.
type Client struct {
	name       string
	baseURL    string
	token      string
	httpClient *http.Client
	breaker    *Breaker
	retries    int
	baseDelay  time.Duration
	tracer     trace.Tracer
}

func NewClient(name, baseURL, token string, timeout time.Duration, retries int, breaker *Breaker) *Client {
	if retries < 0 {
		retries = 0
	}
	if breaker == nil {
		breaker = NewBreaker(5, 10*time.Second)
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.MaxIdleConns = 4
	tr.MaxIdleConnsPerHost = 2
	tr.IdleConnTimeout = 30 * time.Second
	return &Client{
		name:       name,
		baseURL:    strings.TrimRight(baseURL, "/"),
		token:      token,
		httpClient: &http.Client{Timeout: timeout, Transport: tr},
		breaker:    breaker,
		retries:    retries,
		baseDelay:  100 * time.Millisecond,
		tracer:     otel.Tracer("kyuc/httpclient"),
	}
}

// DoJSON gửi method tới path, retry với backoff lũy tiến khi lỗi mạng/5xx/429.
func (c *Client) DoJSON(ctx context.Context, method, path string, in, out any) error {
	var body []byte
	var err error
	if in != nil {
		body, err = json.Marshal(in)
		if err != nil {
			return fmt.Errorf("marshal %s request: %w", c.name, err)
		}
	}

	ctx, span := c.tracer.Start(ctx, "HTTP "+method+" "+c.name, trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("http.request.method", method),
			attribute.String("url.path", path),
			attribute.String("server.address", c.baseURL),
		))
	defer span.End()

	attempts := 0
	for attempt := 0; attempt <= c.retries; attempt++ {
		attempts = attempt + 1
		if !c.breaker.Allow() {
			span.SetStatus(codes.Error, "circuit open")
			return fmt.Errorf("%s %s: %w", method, path, ErrCircuitOpen)
		}
		var reader io.Reader
		if body != nil {
			reader = bytes.NewReader(body)
		}
		req, reqErr := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
		if reqErr != nil {
			return fmt.Errorf("build %s request: %w", c.name, reqErr)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Accept", "application/json")
		if c.token != "" {
			req.Header.Set("X-Internal-Token", c.token)
		}
		otel.GetTextMapPropagator().Inject(ctx, propagation.HeaderCarrier(req.Header))

		resp, doErr := c.httpClient.Do(req)
		if doErr != nil {
			c.breaker.RecordFailure()
			if attempt < c.retries && ctx.Err() == nil {
				if sleepErr := sleepCtx(ctx, c.backoff(attempt)); sleepErr != nil {
					return fmt.Errorf("%s %s: %w", method, path, sleepErr)
				}
				continue
			}
			span.SetStatus(codes.Error, doErr.Error())
			return fmt.Errorf("%s %s: %w", method, path, doErr)
		}
		respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		if readErr != nil {
			c.breaker.RecordFailure()
			if attempt < c.retries && ctx.Err() == nil {
				if sleepErr := sleepCtx(ctx, c.backoff(attempt)); sleepErr != nil {
					return fmt.Errorf("%s %s: %w", method, path, sleepErr)
				}
				continue
			}
			return fmt.Errorf("%s %s: read response: %w", method, path, readErr)
		}
		span.SetAttributes(attribute.Int("http.response.status_code", resp.StatusCode))

		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
			c.breaker.RecordFailure()
			if attempt < c.retries && ctx.Err() == nil {
				if sleepErr := sleepCtx(ctx, c.backoff(attempt)); sleepErr != nil {
					return fmt.Errorf("%s %s: %w", method, path, sleepErr)
				}
				continue
			}
			he := &HTTPError{Status: resp.StatusCode, Code: "upstream_error", Message: "upstream unavailable"}
			var eb ErrorBody
			if json.Unmarshal(respBody, &eb) == nil && eb.Error.Code != "" {
				he.Code = eb.Error.Code
				if eb.Error.Message != "" {
					he.Message = eb.Error.Message
				}
			}
			span.SetStatus(codes.Error, he.Error())
			return he
		}

		c.breaker.RecordSuccess()
		if resp.StatusCode >= 400 {
			he := &HTTPError{Status: resp.StatusCode, Code: "upstream_error", Message: http.StatusText(resp.StatusCode)}
			var eb ErrorBody
			if json.Unmarshal(respBody, &eb) == nil && eb.Error.Code != "" {
				he.Code = eb.Error.Code
				if eb.Error.Message != "" {
					he.Message = eb.Error.Message
				}
			}
			span.SetStatus(codes.Error, he.Error())
			return he
		}
		if out != nil && len(respBody) > 0 {
			if err := json.Unmarshal(respBody, out); err != nil {
				return fmt.Errorf("%s: decode response: %w", c.name, err)
			}
		}
		span.SetAttributes(attribute.Int("kyuc.attempts", attempts))
		return nil
	}
	return fmt.Errorf("%s %s: retries exhausted", method, path)
}

func (c *Client) backoff(attempt int) time.Duration {
	d := c.baseDelay << attempt
	if d > time.Second {
		d = time.Second
	}
	return d
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
