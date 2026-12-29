package snapshot

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

var (
	gauge = Desc{Name: "aap.test.gauge", Unit: "{job}", Description: "A gauge."}
	hist  = Desc{Name: "aap.test.duration", Unit: "s", Description: "A histogram."}
)

func produce(t *testing.T, st *Store) map[string]metricdata.Metrics {
	t.Helper()
	sms, err := st.Produce(context.Background())
	require.NoError(t, err)
	out := map[string]metricdata.Metrics{}
	for _, sm := range sms {
		assert.Equal(t, "1.2.3", sm.Scope.Version)
		for _, m := range sm.Metrics {
			out[m.Name] = m
		}
	}
	return out
}

func TestStore_ProducesGauge(t *testing.T) {
	st := NewStore("1.2.3")
	s := New()
	s.Set(gauge, 4, attribute.String("organization", "Ops"))
	s.Set(gauge, 5, attribute.String("organization", "Ops")) // last value wins
	s.Set(gauge, 1, attribute.String("organization", "Dev"))
	st.Publish("jobs", s, time.Hour)

	m := produce(t, st)["aap.test.gauge"]
	assert.Equal(t, "{job}", m.Unit)
	assert.Equal(t, "A gauge.", m.Description)
	got := map[string]float64{}
	for _, p := range m.Data.(metricdata.Gauge[float64]).DataPoints {
		org, _ := p.Attributes.Value("organization")
		got[org.AsString()] = p.Value
	}
	assert.Equal(t, map[string]float64{"Ops": 5, "Dev": 1}, got)
}

func TestStore_ProducesHistogram(t *testing.T) {
	st := NewStore("1.2.3")
	s := New()
	for _, v := range []float64{10, 30, 31, 500} {
		s.Observe(hist, []float64{30, 60}, v)
	}
	st.Publish("jobs", s, time.Hour)

	h := produce(t, st)["aap.test.duration"].Data.(metricdata.Histogram[float64])
	require.Len(t, h.DataPoints, 1)
	p := h.DataPoints[0]
	assert.Equal(t, []uint64{2, 1, 1}, p.BucketCounts, "bounds are inclusive upper limits")
	assert.EqualValues(t, 4, p.Count)
	assert.Equal(t, 571.0, p.Sum)
	minV, _ := p.Min.Value()
	maxV, _ := p.Max.Value()
	assert.Equal(t, 10.0, minV)
	assert.Equal(t, 500.0, maxV)
}

func TestStore_ReplacesAndExpires(t *testing.T) {
	now := time.Now()
	st := NewStore("1.2.3")
	st.now = func() time.Time { return now }

	first := New()
	first.Set(gauge, 1, attribute.String("organization", "gone"))
	st.Publish("jobs", first, time.Minute)
	second := New()
	second.Set(gauge, 2, attribute.String("organization", "Ops"))
	st.Publish("jobs", second, time.Minute)

	points := produce(t, st)["aap.test.gauge"].Data.(metricdata.Gauge[float64]).DataPoints
	require.Len(t, points, 1, "the deleted organization must disappear")
	assert.Equal(t, 2.0, points[0].Value)

	now = now.Add(2 * time.Minute)
	assert.Empty(t, produce(t, st), "an old snapshot must not be exported as current")
}

func TestSnapshot_Points(t *testing.T) {
	s := New()
	s.Set(gauge, 1)
	s.Set(gauge, 1, attribute.String("organization", "Ops"))
	s.Observe(hist, []float64{1}, 1)
	assert.Equal(t, 3, s.Points())
}
