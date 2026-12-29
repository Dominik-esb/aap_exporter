package telemetry

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// Names and attributes follow the HTTP client semantic conventions.
func TestHTTPObserver(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	o, err := NewHTTPObserver(mp.Meter("test"), "https://aap.example.com/api/controller/v2/")
	require.NoError(t, err)

	o.Request(context.Background(), "/jobs/", 200, nil, time.Second)
	o.Request(context.Background(), "/jobs/", 503, errors.New("HTTP 503"), time.Second)
	o.Request(context.Background(), "/jobs/", 0, context.DeadlineExceeded, time.Second)

	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &rm))
	m := rm.ScopeMetrics[0].Metrics[0]
	assert.Equal(t, "http.client.request.duration", m.Name)
	assert.Equal(t, "s", m.Unit)

	var got []attribute.Set
	for _, p := range m.Data.(metricdata.Histogram[float64]).DataPoints {
		got = append(got, p.Attributes)
	}
	common := func(extra ...attribute.KeyValue) attribute.Set {
		return attribute.NewSet(append(extra,
			attribute.String("http.request.method", "GET"),
			attribute.String("server.address", "aap.example.com"),
			attribute.Int("server.port", 443),
			attribute.String("url.template", "/jobs/"))...)
	}
	assert.ElementsMatch(t, []attribute.Set{
		common(attribute.Int("http.response.status_code", 200)),
		common(attribute.Int("http.response.status_code", 503), attribute.String("error.type", "503")),
		common(attribute.String("error.type", "timeout")),
	}, got)
}
