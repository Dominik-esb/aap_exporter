// Package jobs collects job counts per template and status, and the duration
// of recently finished jobs.
package jobs

import (
	"cmp"
	"context"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/Dominik-esb/aap_exporter/internal/client"
	"github.com/Dominik-esb/aap_exporter/internal/fanout"
	"github.com/Dominik-esb/aap_exporter/internal/filter"
	"github.com/Dominik-esb/aap_exporter/internal/snapshot"
)

// API is the part of the AAP client this collector uses.
type API interface {
	GetJobTemplates(ctx context.Context) ([]client.JobTemplate, error)
	GetJobCount(ctx context.Context, templateID int, status string) (int, error)
	GetRecentJobs(ctx context.Context, since time.Time) ([]client.Job, error)
}

var (
	count = snapshot.Desc{Name: "aap.jobs", Unit: "{job}",
		Description: "Jobs in the AAP database by template and status (decreases when AAP purges old jobs)."}
	duration = snapshot.Desc{Name: "aap.job.duration", Unit: "s",
		Description: "Duration of the jobs that finished within the lookback window."}

	durationBounds = []float64{30, 60, 300, 900, 1800, 3600, 7200, 14400}
	statuses       = []string{"successful", "failed", "canceled", "error"}
)

// Config holds the filters and limits of the collector.
type Config struct {
	Templates        filter.Filter
	Orgs             filter.Filter
	Concurrency      int
	DurationLookback time.Duration
}

// Collector implements runner.Collector.
type Collector struct {
	api API
	cfg Config
}

// New returns the jobs collector.
func New(api API, cfg Config) *Collector { return &Collector{api, cfg} }

// Name implements runner.Collector.
func (*Collector) Name() string { return "jobs" }

// attrs returns the attributes of a template, or false if it is filtered out.
func (c *Collector) attrs(tmpl, org string) ([]attribute.KeyValue, bool) {
	org = cmp.Or(org, "unknown")
	return []attribute.KeyValue{attribute.String("organization", org), attribute.String("job_template", tmpl)},
		c.cfg.Templates.Match(tmpl) && c.cfg.Orgs.Match(org)
}

// Collect implements runner.Collector.
func (c *Collector) Collect(ctx context.Context, s *snapshot.Snapshot) error {
	templates, err := c.api.GetJobTemplates(ctx)
	if err != nil {
		return err
	}
	tasks := []fanout.Task{func(ctx context.Context) error { return c.durations(ctx, s) }}
	for _, tmpl := range templates {
		attrs, ok := c.attrs(tmpl.Name, tmpl.SummaryFields.Organization.Name)
		if !ok {
			continue
		}
		for _, status := range statuses {
			tasks = append(tasks, func(ctx context.Context) error {
				n, err := c.api.GetJobCount(ctx, tmpl.ID, status)
				if err != nil {
					return err
				}
				s.Set(count, float64(n), attrs[0], attrs[1], attribute.String("status", status))
				return nil
			})
		}
	}
	return fanout.Run(ctx, c.cfg.Concurrency, tasks)
}

func (c *Collector) durations(ctx context.Context, s *snapshot.Snapshot) error {
	recent, err := c.api.GetRecentJobs(ctx, time.Now().Add(-c.cfg.DurationLookback))
	if err != nil {
		return err
	}
	for _, j := range recent {
		tmpl := j.SummaryFields.JobTemplate.Name
		attrs, ok := c.attrs(tmpl, j.SummaryFields.Organization.Name)
		if !ok || tmpl == "" { // the template was deleted
			continue
		}
		s.Observe(duration, durationBounds, j.Elapsed, attrs...)
	}
	return nil
}
