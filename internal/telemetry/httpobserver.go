package telemetry

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/Dominik-esb/aap_exporter/internal/client"
)

// HTTPObserver records AAP API requests as http.client.request.duration, the
// metric of the OpenTelemetry HTTP semantic conventions.
type HTTPObserver struct {
	duration metric.Float64Histogram
	common   []attribute.KeyValue
}

// NewHTTPObserver returns an observer for requests to the host of baseURL.
func NewHTTPObserver(meter metric.Meter, baseURL string) (*HTTPObserver, error) {
	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("parse base URL: %w", err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		port = 443
		if u.Scheme == "http" {
			port = 80
		}
	}
	d, err := meter.Float64Histogram("http.client.request.duration",
		metric.WithDescription("Duration of HTTP client requests."),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10))
	if err != nil {
		return nil, err
	}
	return &HTTPObserver{duration: d, common: []attribute.KeyValue{
		attribute.String("http.request.method", "GET"),
		attribute.String("server.address", u.Hostname()),
		attribute.Int("server.port", port),
	}}, nil
}

// Request implements client.Observer.
func (o *HTTPObserver) Request(ctx context.Context, pathTemplate string, code int, err error, d time.Duration) {
	attrs := append([]attribute.KeyValue{attribute.String("url.template", pathTemplate)}, o.common...)
	if code != 0 {
		attrs = append(attrs, attribute.Int("http.response.status_code", code))
	}
	switch {
	case code >= 400:
		attrs = append(attrs, attribute.String("error.type", strconv.Itoa(code)))
	case err != nil:
		attrs = append(attrs, attribute.String("error.type", client.ErrorType(err)))
	}
	o.duration.Record(ctx, d.Seconds(), metric.WithAttributes(attrs...))
}
