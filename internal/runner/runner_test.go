package runner

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/Dominik-esb/aap_exporter/internal/client"
	"github.com/Dominik-esb/aap_exporter/internal/fanout"
	"github.com/Dominik-esb/aap_exporter/internal/snapshot"
)

var testGauge = snapshot.Desc{Name: "aap.test"}

type fake struct {
	name string
	fn   func(ctx context.Context, s *snapshot.Snapshot) error
}

func (f fake) Name() string { return f.name }
func (f fake) Collect(ctx context.Context, s *snapshot.Snapshot) error {
	return f.fn(ctx, s)
}

func setValue(v float64, err error) func(context.Context, *snapshot.Snapshot) error {
	return func(_ context.Context, s *snapshot.Snapshot) error {
		s.Set(testGauge, v)
		return err
	}
}

type harness struct {
	*Runner
	store  *snapshot.Store
	reader *sdkmetric.ManualReader
}

func newHarness(t *testing.T, jobs ...Job) harness {
	t.Helper()
	store := snapshot.NewStore("test")
	reader := sdkmetric.NewManualReader(sdkmetric.WithProducer(store))
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	r, err := New(store, slog.New(slog.NewTextHandler(io.Discard, nil)), mp.Meter("test"), jobs)
	require.NoError(t, err)
	return harness{r, store, reader}
}

func (h harness) metrics(t *testing.T) map[string]metricdata.Aggregation {
	t.Helper()
	var rm metricdata.ResourceMetrics
	require.NoError(t, h.reader.Collect(context.Background(), &rm))
	out := map[string]metricdata.Aggregation{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			out[m.Name] = m.Data
		}
	}
	return out
}

func (h harness) value(t *testing.T) (float64, bool) {
	t.Helper()
	g, ok := h.metrics(t)["aap.test"].(metricdata.Gauge[float64])
	if !ok {
		return 0, false
	}
	return g.DataPoints[0].Value, true
}

func job(fn func(context.Context, *snapshot.Snapshot) error) Job {
	return Job{Collector: fake{"jobs", fn}, Interval: time.Hour, Timeout: time.Minute}
}

func TestRunOnce_PublishesCompleteRun(t *testing.T) {
	j := job(setValue(5, nil))
	h := newHarness(t, j)
	assert.False(t, h.Ready())
	h.runOnce(context.Background(), j)
	v, ok := h.value(t)
	assert.True(t, ok)
	assert.Equal(t, 5.0, v)
	assert.True(t, h.Ready())
}

func TestRunOnce_FailedRunKeepsPreviousValues(t *testing.T) {
	good, bad := job(setValue(5, nil)), job(setValue(9, errors.New("boom")))
	h := newHarness(t, good)
	h.runOnce(context.Background(), good)
	h.runOnce(context.Background(), bad)
	v, _ := h.value(t)
	assert.Equal(t, 5.0, v)
}

func TestRunOnce_PartialRunIsPublished(t *testing.T) {
	j := job(setValue(9, &fanout.PartialError{Failed: 1, Total: 4, Err: errors.New("boom")}))
	h := newHarness(t, j)
	h.runOnce(context.Background(), j)
	v, _ := h.value(t)
	assert.Equal(t, 9.0, v)
}

func TestRunOnce_PanicIsAFailedRun(t *testing.T) {
	j := job(func(context.Context, *snapshot.Snapshot) error { panic("boom") })
	h := newHarness(t, j)
	assert.NotPanics(t, func() { h.runOnce(context.Background(), j) })
	assert.False(t, h.Ready(), "ran, but nothing succeeded")
}

func TestRunOnce_Timeout(t *testing.T) {
	j := job(func(ctx context.Context, _ *snapshot.Snapshot) error { <-ctx.Done(); return ctx.Err() })
	j.Timeout = 5 * time.Millisecond
	h := newHarness(t, j)
	h.runOnce(context.Background(), j)
	assert.Equal(t, "timeout", h.runAttr(t, "error.type"))
}

func (h harness) runAttr(t *testing.T, key attribute.Key) string {
	t.Helper()
	d := h.metrics(t)["aap_exporter.collector.duration"].(metricdata.Histogram[float64])
	require.Len(t, d.DataPoints, 1)
	v, _ := d.DataPoints[0].Attributes.Value(key)
	return v.AsString()
}

func TestSelfMetrics(t *testing.T) {
	for name, tc := range map[string]struct {
		err               error
		result, errorType string
		success           bool
	}{
		"success": {nil, "success", "", true},
		"partial": {&fanout.PartialError{Failed: 1, Total: 2, Err: &client.StatusError{Status: 502}}, "partial", "http_5xx", true},
		"error":   {&client.StatusError{Status: 401}, "error", "auth", false},
	} {
		t.Run(name, func(t *testing.T) {
			j := job(setValue(1, tc.err))
			h := newHarness(t, j)
			h.runOnce(context.Background(), j)
			assert.Equal(t, "jobs", h.runAttr(t, "collector"))
			assert.Equal(t, tc.result, h.runAttr(t, "result"))
			assert.Equal(t, tc.errorType, h.runAttr(t, "error.type"))
			ts, ok := h.metrics(t)["aap_exporter.collector.last_success.timestamp"].(metricdata.Gauge[float64])
			require.Equal(t, tc.success, ok)
			if ok {
				assert.InDelta(t, float64(time.Now().Unix()), ts.DataPoints[0].Value, 5)
			}
		})
	}
}

func TestRun_RepeatsUntilCancelled(t *testing.T) {
	runs := make(chan struct{}, 100)
	j := job(func(context.Context, *snapshot.Snapshot) error { runs <- struct{}{}; return nil })
	j.Interval = 5 * time.Millisecond
	h := newHarness(t, j)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.Run(ctx); close(done) }()
	for range 3 {
		select {
		case <-runs:
		case <-time.After(5 * time.Second):
			t.Fatal("collector did not run again")
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}
