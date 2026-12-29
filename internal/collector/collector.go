package collector

import (
	"context"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"github.com/Dominik-esb/aap_exporter/internal/client"
	"github.com/prometheus/client_golang/prometheus"
)

// Collector is the interface every domain collector must satisfy.
type Collector interface {
	GetName() string
	Build(logger *slog.Logger, client client.Client) error
	Collect(ctx context.Context, ch chan<- prometheus.Metric) error
	Close() error
}

// Collection runs all collectors concurrently and emits per-collector meta-metrics.
type Collection struct {
	collectors    map[string]Collector
	scrapeTimeout time.Duration

	scrapeDuration          *prometheus.Desc
	collectorScrapeDuration *prometheus.Desc
	collectorScrapeSuccess  *prometheus.Desc
	collectorScrapeTimeout  *prometheus.Desc
}

// NewCollection builds a Collection. scrapeTimeout bounds the entire Collect call.
func NewCollection(collectors map[string]Collector, scrapeTimeout time.Duration) *Collection {
	return &Collection{
		collectors:    collectors,
		scrapeTimeout: scrapeTimeout,
		scrapeDuration: prometheus.NewDesc(
			"aap_scrape_duration_seconds", "Total duration of a scrape.", nil, nil),
		collectorScrapeDuration: prometheus.NewDesc(
			"aap_collector_scrape_duration_seconds", "Duration of a single collector scrape.",
			[]string{"collector"}, nil),
		collectorScrapeSuccess: prometheus.NewDesc(
			"aap_collector_scrape_success", "1 if the collector succeeded, 0 otherwise.",
			[]string{"collector"}, nil),
		collectorScrapeTimeout: prometheus.NewDesc(
			"aap_collector_scrape_timeout", "1 if the collector timed out.",
			[]string{"collector"}, nil),
	}
}

func (c *Collection) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.scrapeDuration
	ch <- c.collectorScrapeDuration
	ch <- c.collectorScrapeSuccess
	ch <- c.collectorScrapeTimeout
}

type runResult struct {
	name     string
	duration time.Duration
	success  bool
	timeout  bool
}

// Collect implements prometheus.Collector. Runs all collectors concurrently.
func (c *Collection) Collect(ch chan<- prometheus.Metric) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), c.scrapeTimeout)
	defer cancel()

	resultCh := make(chan runResult, len(c.collectors))
	var wg sync.WaitGroup

	for name, col := range c.collectors {
		wg.Add(1)
		go func(name string, col Collector) {
			defer wg.Done()
			resultCh <- c.runOne(ctx, name, col, ch)
		}(name, col)
	}

	wg.Wait()
	close(resultCh)

	for r := range resultCh {
		var sv, tv float64
		if r.success {
			sv = 1
		}
		if r.timeout {
			tv = 1
		}
		ch <- prometheus.MustNewConstMetric(c.collectorScrapeDuration, prometheus.GaugeValue, r.duration.Seconds(), r.name)
		ch <- prometheus.MustNewConstMetric(c.collectorScrapeSuccess, prometheus.GaugeValue, sv, r.name)
		ch <- prometheus.MustNewConstMetric(c.collectorScrapeTimeout, prometheus.GaugeValue, tv, r.name)
	}

	ch <- prometheus.MustNewConstMetric(c.scrapeDuration, prometheus.GaugeValue, time.Since(start).Seconds())
}

func (c *Collection) runOne(ctx context.Context, name string, col Collector, ch chan<- prometheus.Metric) (r runResult) {
	r.name = name
	t := time.Now()
	defer func() {
		if rec := recover(); rec != nil {
			slog.Error("collector panicked", "collector", name, "panic", rec, "stack", string(debug.Stack()))
		}
		r.duration = time.Since(t)
	}()

	err := col.Collect(ctx, ch)
	r.success = err == nil
	r.timeout = ctx.Err() != nil
	if err != nil {
		slog.Warn("collector error", "collector", name, "err", err)
	}
	return r
}
