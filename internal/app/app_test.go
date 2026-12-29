package app

import (
	"compress/gzip"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	collpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/protobuf/proto"

	"github.com/Dominik-esb/aap_exporter/internal/config"
	"github.com/Dominik-esb/aap_exporter/internal/mock"
)

// units is the exported metric catalogue: name to unit.
var units = map[string]string{
	"aap.jobs": "{job}", "aap.job.duration": "s", "aap.jobs.running": "{job}", "aap.jobs.pending": "{job}",
	"aap.job_templates": "{job_template}", "aap.workflow_job_templates": "{workflow_job_template}",
	"aap.projects": "{project}", "aap.inventories": "{inventory}", "aap.hosts": "{host}", "aap.schedules": "{schedule}",
	"aap.info": "", "aap.license.expiry": "s", "aap.license.instances.limit": "{host}",
	"aap.license.instances.free": "{host}", "aap.license.instances.current": "{host}",
	"aap.instance.capacity": "{fork}", "aap.instance.consumed_capacity": "{fork}",
	"aap.instance.cpu.cores": "{core}", "aap.instance.memory": "By", "aap.instance.info": "",
	"aap_exporter.collector.duration": "s", "aap_exporter.collector.last_success.timestamp": "s",
	"http.client.request.duration": "s",
}

func get(h http.Handler, path string) int {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w.Code
}

// From AAP to an OTLP receiver, over real HTTP on both sides.
func TestServe_EndToEnd(t *testing.T) {
	var mu sync.Mutex
	got := map[string]string{}
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		zr, err := gzip.NewReader(r.Body)
		if !assert.NoError(t, err) {
			return
		}
		b, _ := io.ReadAll(zr)
		var req collpb.ExportMetricsServiceRequest
		assert.NoError(t, proto.Unmarshal(b, &req))
		mu.Lock()
		defer mu.Unlock()
		for _, rm := range req.ResourceMetrics {
			for _, sm := range rm.ScopeMetrics {
				for _, m := range sm.Metrics {
					got[m.Name] = m.Unit
				}
			}
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer receiver.Close()
	aap := httptest.NewServer(mock.New(mock.Options{Token: "secret"}))
	defer aap.Close()

	cfg, err := config.Parse([]string{
		"--aap.url=" + aap.URL + "/api/controller/v2/", "--aap.token=secret", "--client.rate-limit=0",
		"--otlp.endpoint=" + receiver.URL, "--otlp.protocol=http/protobuf", "--web.listen-address=127.0.0.1:0",
	}, "test")
	require.NoError(t, err)
	a, err := New(context.Background(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)
	assert.Equal(t, http.StatusServiceUnavailable, get(a.Handler(), "/readyz"))
	assert.Equal(t, http.StatusOK, get(a.Handler(), "/healthz"))
	assert.Equal(t, http.StatusNotFound, get(a.Handler(), "/metrics"))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- a.Serve(ctx) }()
	require.Eventually(t, func() bool { return get(a.Handler(), "/readyz") == http.StatusOK }, 20*time.Second, 10*time.Millisecond)
	cancel() // shutdown flushes
	require.NoError(t, <-done)

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, units, got)
}
