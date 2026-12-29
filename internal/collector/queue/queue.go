// Package queue collects the number of running and pending jobs. It is apart
// from the jobs collector because it is cheap and worth polling more often.
package queue

import (
	"context"

	"github.com/Dominik-esb/aap_exporter/internal/snapshot"
)

// API is the part of the AAP client this collector uses.
type API interface {
	GetRunningJobCount(ctx context.Context) (int, error)
	GetPendingJobCount(ctx context.Context) (int, error)
}

var (
	running = snapshot.Desc{Name: "aap.jobs.running", Unit: "{job}", Description: "Currently running jobs."}
	pending = snapshot.Desc{Name: "aap.jobs.pending", Unit: "{job}", Description: "Currently pending jobs."}
)

// Collector implements runner.Collector.
type Collector struct{ api API }

// New returns the queue collector.
func New(api API) *Collector { return &Collector{api} }

// Name implements runner.Collector.
func (*Collector) Name() string { return "queue" }

// Collect implements runner.Collector.
func (c *Collector) Collect(ctx context.Context, s *snapshot.Snapshot) error {
	r, err := c.api.GetRunningJobCount(ctx)
	if err != nil {
		return err
	}
	p, err := c.api.GetPendingJobCount(ctx)
	if err != nil {
		return err
	}
	s.Set(running, float64(r))
	s.Set(pending, float64(p))
	return nil
}
