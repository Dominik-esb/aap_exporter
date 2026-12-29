// Package snapshot holds the latest metric values of each collector.
//
// A collector fills a Snapshot while it talks to the AAP API. The Snapshot is
// published to the Store when the run is complete. The Store is an
// OpenTelemetry metric.Producer, so an export reads the last complete values
// and never waits for the API.
package snapshot

import (
	"context"
	"slices"
	"sort"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// Desc describes a metric.
type Desc struct {
	Name        string
	Unit        string
	Description string
}

type series struct {
	desc   Desc
	bounds []float64 // nil for gauges
	points map[attribute.Distinct]*point
}

type point struct {
	attrs attribute.Set
	value float64 // gauge value, or the sum of a histogram

	// Histograms only.
	counts   []uint64
	count    uint64
	min, max float64
}

// Snapshot is the set of metrics of one collector run. It is safe for
// concurrent use.
type Snapshot struct {
	time   time.Time
	mu     sync.Mutex
	series map[string]*series
}

// New returns an empty snapshot.
func New() *Snapshot { return &Snapshot{time: time.Now(), series: map[string]*series{}} }

func (s *Snapshot) point(d Desc, bounds []float64, attrs []attribute.KeyValue) (p *point, isNew bool) {
	m, ok := s.series[d.Name]
	if !ok {
		m = &series{desc: d, bounds: bounds, points: map[attribute.Distinct]*point{}}
		s.series[d.Name] = m
	}
	set := attribute.NewSet(slices.Clone(attrs)...) // NewSet sorts in place
	p, ok = m.points[set.Equivalent()]
	if !ok {
		p = &point{attrs: set}
		m.points[set.Equivalent()] = p
	}
	return p, !ok
}

// Set records a gauge value.
func (s *Snapshot) Set(d Desc, value float64, attrs ...attribute.KeyValue) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, _ := s.point(d, nil, attrs)
	p.value = value
}

// Observe adds a value to a histogram. bounds are inclusive upper limits and
// must be the same in every call for a metric.
func (s *Snapshot) Observe(d Desc, bounds []float64, value float64, attrs ...attribute.KeyValue) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, isNew := s.point(d, bounds, attrs)
	if isNew {
		p.counts = make([]uint64, len(bounds)+1)
		p.min, p.max = value, value
	}
	p.counts[sort.SearchFloat64s(bounds, value)]++
	p.count++
	p.value += value
	p.min, p.max = min(p.min, value), max(p.max, value)
}

// Points returns the number of data points.
func (s *Snapshot) Points() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, m := range s.series {
		n += len(m.points)
	}
	return n
}

func (s *Snapshot) metrics(now time.Time) []metricdata.Metrics {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]metricdata.Metrics, 0, len(s.series))
	for _, m := range s.series {
		out = append(out, metricdata.Metrics{
			Name: m.desc.Name, Unit: m.desc.Unit, Description: m.desc.Description, Data: m.data(s.time, now),
		})
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out
}

func (m *series) data(collected, now time.Time) metricdata.Aggregation {
	if m.bounds == nil {
		var g metricdata.Gauge[float64]
		for _, p := range m.points {
			g.DataPoints = append(g.DataPoints, metricdata.DataPoint[float64]{Attributes: p.attrs, Time: now, Value: p.value})
		}
		return g
	}
	// Every run counts a new population, so every run starts a new
	// cumulative stream: the start time tells the backend about the reset.
	h := metricdata.Histogram[float64]{Temporality: metricdata.CumulativeTemporality}
	for _, p := range m.points {
		h.DataPoints = append(h.DataPoints, metricdata.HistogramDataPoint[float64]{
			Attributes: p.attrs, StartTime: collected, Time: now,
			Count: p.count, Sum: p.value, Bounds: m.bounds, BucketCounts: slices.Clone(p.counts),
			Min: metricdata.NewExtrema(p.min), Max: metricdata.NewExtrema(p.max),
		})
	}
	return h
}

// Store keeps the last snapshot of each collector.
type Store struct {
	scope instrumentation.Scope
	now   func() time.Time

	mu    sync.RWMutex
	snaps map[string]entry
}

type entry struct {
	snap    *Snapshot
	expires time.Time
}

// NewStore returns an empty store. version becomes the instrumentation scope
// version.
func NewStore(version string) *Store {
	return &Store{
		scope: instrumentation.Scope{Name: "github.com/Dominik-esb/aap_exporter", Version: version},
		now:   time.Now,
		snaps: map[string]entry{},
	}
}

// Publish replaces the snapshot of a collector. It is exported until the next
// Publish, but not longer than maxAge: a gap is better than stale data.
func (st *Store) Publish(collector string, s *Snapshot, maxAge time.Duration) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.snaps[collector] = entry{snap: s, expires: st.now().Add(maxAge)}
}

// Produce implements metric.Producer.
func (st *Store) Produce(context.Context) ([]metricdata.ScopeMetrics, error) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	now := st.now()
	sm := metricdata.ScopeMetrics{Scope: st.scope}
	for _, e := range st.snaps {
		if now.Before(e.expires) {
			sm.Metrics = append(sm.Metrics, e.snap.metrics(now)...)
		}
	}
	if len(sm.Metrics) == 0 {
		return nil, nil
	}
	return []metricdata.ScopeMetrics{sm}, nil
}
