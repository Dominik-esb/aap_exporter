package telemetry

import (
	"compress/gzip"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	collpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/grpc"
	_ "google.golang.org/grpc/encoding/gzip"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/proto"
)

// received is what an OTLP receiver got, over gRPC or HTTP.
type received struct {
	collpb.UnimplementedMetricsServiceServer
	mu       sync.Mutex
	resource map[string]string
	points   map[string]int
	requests int
	auth     string
	path     string
}

func (r *received) add(req *collpb.ExportMetricsServiceRequest) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests++
	r.resource, r.points = map[string]string{}, orNew(r.points)
	for _, rm := range req.ResourceMetrics {
		for _, kv := range rm.Resource.Attributes {
			r.resource[kv.Key] = kv.Value.GetStringValue()
		}
		for _, sm := range rm.ScopeMetrics {
			for _, m := range sm.Metrics {
				r.points[m.Name] += len(m.GetGauge().GetDataPoints())
			}
		}
	}
}

func orNew(m map[string]int) map[string]int {
	if m == nil {
		return map[string]int{}
	}
	return m
}

func (r *received) Export(ctx context.Context, req *collpb.ExportMetricsServiceRequest) (*collpb.ExportMetricsServiceResponse, error) {
	r.add(req)
	if md, ok := metadata.FromIncomingContext(ctx); ok && len(md.Get("authorization")) > 0 {
		r.auth = md.Get("authorization")[0]
	}
	return &collpb.ExportMetricsServiceResponse{}, nil
}

func (r *received) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	var body io.Reader = req.Body
	if req.Header.Get("Content-Encoding") == "gzip" {
		body, _ = gzip.NewReader(req.Body)
	}
	b, _ := io.ReadAll(body)
	var msg collpb.ExportMetricsServiceRequest
	if err := proto.Unmarshal(b, &msg); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	r.add(&msg)
	r.path, r.auth = req.URL.Path, req.Header.Get("Authorization")
	w.Header().Set("Content-Type", "application/x-protobuf")
}

func grpcReceiver(t *testing.T) (string, *received) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	srv, r := grpc.NewServer(), &received{}
	collpb.RegisterMetricsServiceServer(srv, r)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	return lis.Addr().String(), r
}

func httpReceiver(t *testing.T) (string, *received) {
	t.Helper()
	r := &received{}
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return srv.URL, r
}

// fixed produces n gauge points.
type fixed int

func (n fixed) Produce(context.Context) ([]metricdata.ScopeMetrics, error) {
	g := metricdata.Gauge[float64]{DataPoints: make([]metricdata.DataPoint[float64], n)}
	return []metricdata.ScopeMetrics{{Metrics: []metricdata.Metrics{{Name: "aap.jobs", Data: g}}}}, nil
}

func export(t *testing.T, cfg Config, n int) {
	t.Helper()
	cfg.Interval = time.Hour // only the final flush on shutdown exports
	mp, err := NewMeterProvider(context.Background(), cfg, fixed(n))
	require.NoError(t, err)
	require.NoError(t, mp.Shutdown(context.Background()))
}

func TestPush_GRPC(t *testing.T) {
	addr, r := grpcReceiver(t)
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "authorization=Bearer abc")
	export(t, Config{Endpoint: addr, Protocol: "grpc", Insecure: true, Cluster: "aap.example.com", Version: "1.2.3"}, 3)

	assert.Equal(t, 3, r.points["aap.jobs"])
	assert.Equal(t, "Bearer abc", r.auth)
	assert.Equal(t, "aap_exporter", r.resource["service.name"])
	assert.Equal(t, "1.2.3", r.resource["service.version"])
	assert.Equal(t, "aap.example.com", r.resource["service.instance.id"])
	assert.Equal(t, "aap.example.com", r.resource["aap.cluster"])
}

// The base URL works like OTEL_EXPORTER_OTLP_ENDPOINT: /v1/metrics is added.
func TestPush_HTTP(t *testing.T) {
	for suffix, want := range map[string]string{
		"":                 "/v1/metrics",
		"/otlp":            "/otlp/v1/metrics",
		"/otlp/v1/metrics": "/otlp/v1/metrics",
	} {
		t.Run("endpoint"+suffix, func(t *testing.T) {
			url, r := httpReceiver(t)
			export(t, Config{Endpoint: url + suffix, Protocol: "http/protobuf"}, 3)
			assert.Equal(t, 3, r.points["aap.jobs"])
			assert.Equal(t, want, r.path)
		})
	}
}

func TestPush_StandardEnvironment(t *testing.T) {
	url, r := httpReceiver(t)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", url)
	t.Setenv("OTEL_SERVICE_NAME", "aap-prod")
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "deployment.environment.name=prod,service.instance.id=one")
	export(t, Config{Protocol: "http/protobuf", Cluster: "aap.example.com"}, 1)

	assert.Equal(t, 1, r.points["aap.jobs"])
	assert.Equal(t, "aap-prod", r.resource["service.name"])
	assert.Equal(t, "prod", r.resource["deployment.environment.name"])
	assert.Equal(t, "one", r.resource["service.instance.id"])
}

func TestPush_SplitsLargeExports(t *testing.T) {
	addr, r := grpcReceiver(t)
	export(t, Config{Endpoint: addr, Protocol: "grpc", Insecure: true, MaxBatch: 100}, 250)
	assert.Equal(t, 250, r.points["aap.jobs"])
	assert.GreaterOrEqual(t, r.requests, 3)
}

func TestNewMeterProvider_RejectsUnknownProtocol(t *testing.T) {
	_, err := NewMeterProvider(context.Background(), Config{Protocol: "http/json"}, fixed(0))
	assert.ErrorContains(t, err, "http/json")
}
