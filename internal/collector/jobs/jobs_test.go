package jobs

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Dominik-esb/aap_exporter/internal/client"
	"github.com/Dominik-esb/aap_exporter/internal/fanout"
	"github.com/Dominik-esb/aap_exporter/internal/filter"
	"github.com/Dominik-esb/aap_exporter/internal/snapshot"
	"github.com/Dominik-esb/aap_exporter/internal/snapshot/snapshottest"
)

type fakeAPI struct {
	templates []client.JobTemplate
	counts    map[string]int // "templateID:status"
	recent    []client.Job
	since     time.Time
	countErr  error
	recentErr error
}

func (f *fakeAPI) GetJobTemplates(context.Context) ([]client.JobTemplate, error) {
	return f.templates, nil
}
func (f *fakeAPI) GetJobCount(_ context.Context, id int, status string) (int, error) {
	return f.counts[fmt.Sprintf("%d:%s", id, status)], f.countErr
}
func (f *fakeAPI) GetRecentJobs(_ context.Context, since time.Time) ([]client.Job, error) {
	f.since = since
	return f.recent, f.recentErr
}

func template(id int, name, org string) client.JobTemplate {
	t := client.JobTemplate{ID: id, Name: name}
	t.SummaryFields.Organization.Name = org
	return t
}

func finished(tmpl, org string, elapsed float64) client.Job {
	j := client.Job{Elapsed: elapsed}
	j.SummaryFields.JobTemplate.Name = tmpl
	j.SummaryFields.Organization.Name = org
	return j
}

func TestCollect_Counts(t *testing.T) {
	api := &fakeAPI{
		templates: []client.JobTemplate{template(10, "deploy", "Ops")},
		counts:    map[string]int{"10:successful": 50, "10:failed": 3, "10:canceled": 1},
	}
	s := snapshot.New()
	require.NoError(t, New(api, Config{Concurrency: 2}).Collect(context.Background(), s))
	assert.Equal(t, map[string]float64{
		"aap.jobs{job_template=deploy,organization=Ops,status=successful}": 50,
		"aap.jobs{job_template=deploy,organization=Ops,status=failed}":     3,
		"aap.jobs{job_template=deploy,organization=Ops,status=canceled}":   1,
		"aap.jobs{job_template=deploy,organization=Ops,status=error}":      0,
	}, snapshottest.Values(t, s))
}

// The filters used to apply to the counts but not to the histogram.
func TestCollect_FiltersCountsAndDurations(t *testing.T) {
	templates, err := filter.New("deploy|cleanup", "cleanup")
	require.NoError(t, err)
	orgs, err := filter.New("Ops", "")
	require.NoError(t, err)
	api := &fakeAPI{
		templates: []client.JobTemplate{template(1, "deploy", "Ops"), template(2, "cleanup", "Ops"), template(3, "deploy", "Dev")},
		recent:    []client.Job{finished("deploy", "Ops", 45), finished("cleanup", "Ops", 45), finished("deploy", "Dev", 45)},
	}
	s := snapshot.New()
	require.NoError(t, New(api, Config{Templates: templates, Orgs: orgs}).Collect(context.Background(), s))
	got := snapshottest.Values(t, s)
	assert.Len(t, got, 5, "4 statuses and 1 histogram: %v", got)
	assert.Equal(t, 1.0, got["aap.job.duration{job_template=deploy,organization=Ops}"])
}

func TestCollect_Lookback(t *testing.T) {
	api := &fakeAPI{}
	require.NoError(t, New(api, Config{DurationLookback: 6 * time.Hour}).Collect(context.Background(), snapshot.New()))
	assert.WithinDuration(t, time.Now().Add(-6*time.Hour), api.since, time.Minute)
}

// Templates without an organization used to be dropped by the default filter.
func TestCollect_NoOrganization(t *testing.T) {
	api := &fakeAPI{
		templates: []client.JobTemplate{template(1, "adhoc", "")},
		recent:    []client.Job{finished("adhoc", "", 5), finished("", "", 5)},
	}
	all, err := filter.New(".+", "")
	require.NoError(t, err)
	s := snapshot.New()
	require.NoError(t, New(api, Config{Templates: all, Orgs: all}).Collect(context.Background(), s))
	got := snapshottest.Values(t, s)
	assert.Contains(t, got, "aap.jobs{job_template=adhoc,organization=unknown,status=failed}")
	assert.Equal(t, 1.0, got["aap.job.duration{job_template=adhoc,organization=unknown}"])
}

func TestCollect_Errors(t *testing.T) {
	boom := errors.New("boom")
	tmpl := []client.JobTemplate{template(1, "deploy", "Ops")}
	var pe *fanout.PartialError

	err := New(&fakeAPI{templates: tmpl, recentErr: boom}, Config{}).Collect(context.Background(), snapshot.New())
	assert.ErrorAs(t, err, &pe, "counts are still usable")

	// This used to be reported as a successful run without data.
	err = New(&fakeAPI{templates: tmpl, recentErr: boom, countErr: boom}, Config{}).Collect(context.Background(), snapshot.New())
	require.ErrorIs(t, err, boom)
	assert.False(t, errors.As(err, &pe))
}
