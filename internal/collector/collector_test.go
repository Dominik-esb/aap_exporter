package collector_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Dominik-esb/aap_exporter/internal/client"
	"github.com/Dominik-esb/aap_exporter/internal/collector"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var discardLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

type goodCollector struct{}

func (g *goodCollector) GetName() string                             { return "good" }
func (g *goodCollector) Build(_ *slog.Logger, _ client.Client) error { return nil }
func (g *goodCollector) Close() error                                { return nil }
func (g *goodCollector) Collect(_ context.Context, ch chan<- prometheus.Metric) error {
	ch <- prometheus.MustNewConstMetric(
		prometheus.NewDesc("test_good_metric", "Test.", nil, nil),
		prometheus.GaugeValue, 1.0,
	)
	return nil
}

type badCollector struct{}

func (b *badCollector) GetName() string                             { return "bad" }
func (b *badCollector) Build(_ *slog.Logger, _ client.Client) error { return nil }
func (b *badCollector) Close() error                                { return nil }
func (b *badCollector) Collect(_ context.Context, ch chan<- prometheus.Metric) error {
	return errors.New("something broke")
}

func TestCollection_EmitsMetaMetrics(t *testing.T) {
	col := collector.NewCollection(map[string]collector.Collector{"good": &goodCollector{}}, 5*time.Second)
	reg := prometheus.NewRegistry()
	reg.MustRegister(col)

	mfs, err := reg.Gather()
	require.NoError(t, err)

	names := make(map[string]bool)
	for _, mf := range mfs {
		names[mf.GetName()] = true
	}
	assert.True(t, names["aap_collector_scrape_success"])
	assert.True(t, names["aap_collector_scrape_duration_seconds"])
	assert.True(t, names["aap_scrape_duration_seconds"])
	assert.True(t, names["test_good_metric"])
}

func TestCollection_FailedCollectorIsolated(t *testing.T) {
	col := collector.NewCollection(map[string]collector.Collector{
		"good": &goodCollector{},
		"bad":  &badCollector{},
	}, 5*time.Second)
	reg := prometheus.NewRegistry()
	reg.MustRegister(col)

	mfs, err := reg.Gather()
	require.NoError(t, err)

	names := make(map[string]bool)
	for _, mf := range mfs {
		names[mf.GetName()] = true
	}
	assert.True(t, names["test_good_metric"], "good collector must still emit metrics")

	for _, mf := range mfs {
		if mf.GetName() != "aap_collector_scrape_success" {
			continue
		}
		for _, m := range mf.GetMetric() {
			for _, l := range m.GetLabel() {
				if l.GetName() == "collector" && l.GetValue() == "bad" {
					assert.Equal(t, float64(0), m.GetGauge().GetValue(), "bad collector scrape_success should be 0")
				}
			}
		}
	}
}
