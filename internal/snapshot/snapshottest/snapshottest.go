// Package snapshottest reads snapshots in tests.
package snapshottest

import (
	"context"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/Dominik-esb/aap_exporter/internal/snapshot"
)

// Values returns gauge values and histogram counts by
// "name{key=value,key=value}", keys sorted.
func Values(t *testing.T, s *snapshot.Snapshot) map[string]float64 {
	t.Helper()
	st := snapshot.NewStore("test")
	st.Publish("test", s, time.Hour)
	sms, err := st.Produce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]float64{}
	key := func(name string, set attribute.Set) string {
		return name + "{" + set.Encoded(attribute.DefaultEncoder()) + "}"
	}
	for _, sm := range sms {
		for _, m := range sm.Metrics {
			switch d := m.Data.(type) {
			case metricdata.Gauge[float64]:
				for _, p := range d.DataPoints {
					out[key(m.Name, p.Attributes)] = p.Value
				}
			case metricdata.Histogram[float64]:
				for _, p := range d.DataPoints {
					out[key(m.Name, p.Attributes)] = float64(p.Count)
				}
			}
		}
	}
	return out
}
