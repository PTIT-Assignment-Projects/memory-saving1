// Package telemetry cấu hình OpenTelemetry tracing (OTLP tuỳ chọn) và Prometheus registry.
package telemetry

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"kyuc/internal/platform/httpx"
)

type Config struct {
	Service      string
	Version      string
	SampleRatio  float64
	OTLPEndpoint string
	Log          *slog.Logger
}

type Telemetry struct {
	Registry *prometheus.Registry
	HTTP     *httpx.Metrics
	tp       *sdktrace.TracerProvider
}

// Setup tạo TracerProvider và registry. Nếu OTLPEndpoint rỗng, span vẫn có trace_id
// để log và lan truyền W3C nhưng không xuất đi đâu (MVP chỉ log trace ID).
func Setup(ctx context.Context, cfg Config) (*Telemetry, error) {
	reg := prometheus.NewRegistry()
	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)

	ratio := cfg.SampleRatio
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	res := resource.NewSchemaless(
		attribute.String("service.name", cfg.Service),
		attribute.String("service.version", cfg.Version),
	)
	opts := []sdktrace.TracerProviderOption{
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(ratio))),
	}
	if cfg.OTLPEndpoint != "" {
		exp, err := otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(cfg.OTLPEndpoint))
		if err != nil {
			return nil, fmt.Errorf("create otlp exporter: %w", err)
		}
		opts = append(opts, sdktrace.WithBatcher(exp))
	}
	tp := sdktrace.NewTracerProvider(opts...)
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		if cfg.Log != nil {
			cfg.Log.Warn("opentelemetry error", "error", err.Error())
		}
	}))

	return &Telemetry{
		Registry: reg,
		HTTP:     httpx.NewMetrics(reg),
		tp:       tp,
	}, nil
}

func (t *Telemetry) MetricsHandler() http.Handler {
	return promhttp.HandlerFor(t.Registry, promhttp.HandlerOpts{})
}

func (t *Telemetry) Shutdown(ctx context.Context) error {
	var err error
	if t.tp != nil {
		err = t.tp.Shutdown(ctx)
	}
	return errors.Join(err)
}
