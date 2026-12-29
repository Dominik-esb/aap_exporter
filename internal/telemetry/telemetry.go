// Package telemetry builds the OTLP metrics pipeline.
//
// The standard OpenTelemetry environment variables work
// (OTEL_EXPORTER_OTLP_*, OTEL_METRIC_EXPORT_*, OTEL_SERVICE_NAME,
// OTEL_RESOURCE_ATTRIBUTES). Values set in Config win over them.
package telemetry

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
)

// Values of Config.Protocol, as in OTEL_EXPORTER_OTLP_PROTOCOL.
const (
	ProtocolGRPC = "grpc"
	ProtocolHTTP = "http/protobuf"
)

// Config configures the pipeline. Zero values keep the OpenTelemetry defaults
// or what the environment says.
type Config struct {
	// Endpoint is a base URL (http://collector:4318) or host:port.
	Endpoint string
	Protocol string
	// Insecure disables TLS for a host:port endpoint.
	Insecure bool
	Interval time.Duration
	// MaxBatch is the maximum number of data points per request.
	MaxBatch int

	// Cluster identifies the AAP in the resource attributes.
	Cluster string
	Version string
}

// NewMeterProvider returns a provider that pushes its own instruments and the
// metrics of producer. Shutdown sends a final export.
func NewMeterProvider(ctx context.Context, cfg Config, producer sdkmetric.Producer) (*sdkmetric.MeterProvider, error) {
	res, err := resource.New(ctx,
		resource.WithTelemetrySDK(),
		resource.WithAttributes(
			attribute.String("service.name", "aap_exporter"),
			attribute.String("service.version", cfg.Version),
			attribute.String("service.instance.id", cfg.Cluster),
			attribute.String("aap.cluster", cfg.Cluster),
		),
		resource.WithFromEnv(), // last, so the environment wins
	)
	if err != nil {
		return nil, fmt.Errorf("resource: %w", err)
	}
	exp, err := newExporter(ctx, cfg)
	if err != nil {
		return nil, err
	}
	reader := sdkmetric.NewPeriodicReader(exp,
		sdkmetric.WithProducer(producer),
		sdkmetric.WithInterval(cfg.Interval),
		sdkmetric.WithMaxExportBatchSize(cfg.MaxBatch),
	)
	return sdkmetric.NewMeterProvider(sdkmetric.WithResource(res), sdkmetric.WithReader(reader)), nil
}

func newExporter(ctx context.Context, cfg Config) (sdkmetric.Exporter, error) {
	isURL := strings.Contains(cfg.Endpoint, "://")
	// gzip unless the environment asks for something else.
	gzip := cmp.Or(os.Getenv("OTEL_EXPORTER_OTLP_METRICS_COMPRESSION"), os.Getenv("OTEL_EXPORTER_OTLP_COMPRESSION")) == ""

	switch cfg.Protocol {
	case ProtocolGRPC:
		var o []otlpmetricgrpc.Option
		switch {
		case isURL:
			o = append(o, otlpmetricgrpc.WithEndpointURL(cfg.Endpoint))
		case cfg.Endpoint != "":
			o = append(o, otlpmetricgrpc.WithEndpoint(cfg.Endpoint))
		}
		if cfg.Insecure {
			o = append(o, otlpmetricgrpc.WithInsecure())
		}
		if gzip {
			o = append(o, otlpmetricgrpc.WithCompressor("gzip"))
		}
		return otlpmetricgrpc.New(ctx, o...)
	case ProtocolHTTP:
		var o []otlpmetrichttp.Option
		switch {
		case isURL:
			u, err := metricsURL(cfg.Endpoint)
			if err != nil {
				return nil, err
			}
			o = append(o, otlpmetrichttp.WithEndpointURL(u))
		case cfg.Endpoint != "":
			o = append(o, otlpmetrichttp.WithEndpoint(cfg.Endpoint))
		}
		if cfg.Insecure {
			o = append(o, otlpmetrichttp.WithInsecure())
		}
		if gzip {
			o = append(o, otlpmetrichttp.WithCompression(otlpmetrichttp.GzipCompression))
		}
		return otlpmetrichttp.New(ctx, o...)
	default:
		return nil, fmt.Errorf("unknown OTLP protocol %q (use %s or %s)", cfg.Protocol, ProtocolGRPC, ProtocolHTTP)
	}
}

// metricsURL adds the OTLP/HTTP signal path to a base URL, which is how
// OTEL_EXPORTER_OTLP_ENDPOINT works too.
func metricsURL(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", fmt.Errorf("OTLP endpoint: %w", err)
	}
	if !strings.HasSuffix(u.Path, "/v1/metrics") {
		u = u.JoinPath("v1/metrics")
	}
	return u.String(), nil
}
