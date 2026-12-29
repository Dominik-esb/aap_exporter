// Package runner polls the collectors on their own schedules and publishes
// the results.
package runner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/Dominik-esb/aap_exporter/internal/client"
	"github.com/Dominik-esb/aap_exporter/internal/fanout"
	"github.com/Dominik-esb/aap_exporter/internal/snapshot"
)

// minMaxAge is the least time a snapshot stays valid without a new run.
const minMaxAge = 15 * time.Minute

// Collector reads one area of the AAP API into a snapshot. It returns a
// *fanout.PartialError if the snapshot is incomplete but usable; after any
// other error the snapshot is dropped.
type Collector interface {
	Name() string
	Collect(ctx context.Context, s *snapshot.Snapshot) error
}

// Job is a collector with its schedule.
type Job struct {
	Collector
	Interval time.Duration
	Timeout  time.Duration
}

// Runner runs jobs.
type Runner struct {
	store    *snapshot.Store
	log      *slog.Logger
	jobs     []Job
	duration metric.Float64Histogram

	mu     sync.Mutex
	status map[string]status
}

type status struct {
	ran         bool
	lastSuccess time.Time
}

// New creates a runner and registers its self metrics on meter.
func New(store *snapshot.Store, log *slog.Logger, meter metric.Meter, jobs []Job) (*Runner, error) {
	r := &Runner{store: store, log: log, jobs: jobs, status: map[string]status{}}
	var err error
	r.duration, err = meter.Float64Histogram("aap_exporter.collector.duration",
		metric.WithDescription("Duration of collector runs by result (success, partial, error)."),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(0.1, 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300, 600))
	if err != nil {
		return nil, err
	}
	_, err = meter.Float64ObservableGauge("aap_exporter.collector.last_success.timestamp",
		metric.WithDescription("Unix time of the last collector run that delivered data."),
		metric.WithUnit("s"),
		metric.WithFloat64Callback(func(_ context.Context, o metric.Float64Observer) error {
			r.mu.Lock()
			defer r.mu.Unlock()
			for name, st := range r.status {
				if !st.lastSuccess.IsZero() {
					o.Observe(float64(st.lastSuccess.UnixMilli())/1000, metric.WithAttributes(attribute.String("collector", name)))
				}
			}
			return nil
		}))
	if err != nil {
		return nil, err
	}
	return r, nil
}

// Ready reports whether every collector ran and at least one delivered data.
func (r *Runner) Ready() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	success := false
	for _, j := range r.jobs {
		st := r.status[j.Name()]
		if !st.ran {
			return false
		}
		success = success || !st.lastSuccess.IsZero()
	}
	return success
}

// Run polls all collectors until ctx is done.
func (r *Runner) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for _, j := range r.jobs {
		wg.Go(func() {
			tick := time.NewTicker(j.Interval) // drops ticks if a run takes longer
			defer tick.Stop()
			for ctx.Err() == nil {
				r.runOnce(ctx, j)
				select {
				case <-ctx.Done():
				case <-tick.C:
				}
			}
		})
	}
	wg.Wait()
}

func (r *Runner) runOnce(parent context.Context, j Job) {
	ctx, cancel := context.WithTimeout(parent, j.Timeout)
	defer cancel()
	log := r.log.With("collector", j.Name())

	start := time.Now()
	s := snapshot.New()
	err := collect(ctx, j, s)
	d := time.Since(start)
	if parent.Err() != nil {
		return // shutting down, not a failure
	}

	var partial *fanout.PartialError
	result := "success"
	switch {
	case errors.As(err, &partial):
		result = "partial"
		log.Warn("collector run incomplete", "duration", d.String(), "points", s.Points(), "err", err)
	case err != nil:
		result = "error"
		log.Error("collector run failed", "duration", d.String(), "err", err)
	default:
		log.Info("collector run finished", "duration", d.String(), "points", s.Points())
	}

	attrs := []attribute.KeyValue{attribute.String("collector", j.Name()), attribute.String("result", result)}
	if err != nil {
		attrs = append(attrs, attribute.String("error.type", client.ErrorType(err)))
	}
	r.duration.Record(ctx, d.Seconds(), metric.WithAttributes(attrs...))

	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.status[j.Name()]
	st.ran = true
	if result != "error" {
		st.lastSuccess = time.Now()
		r.store.Publish(j.Name(), s, max(3*j.Interval, minMaxAge))
	}
	r.status[j.Name()] = st
}

func collect(ctx context.Context, c Collector, s *snapshot.Snapshot) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("collector panicked: %v\n%s", p, debug.Stack())
		}
	}()
	return c.Collect(ctx, s)
}
