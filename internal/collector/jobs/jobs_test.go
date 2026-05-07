package jobs_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/eisenbergd/aap_exporter/internal/client"
	"github.com/eisenbergd/aap_exporter/internal/collector/jobs"
	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockClient struct {
	templates  []client.JobTemplate
	jobCounts  map[string]int // "templateID:status" -> count
	recentJobs []client.Job
	running    int
	pending    int
}

func (m *mockClient) GetJobTemplates(_ context.Context) ([]client.JobTemplate, error) { return m.templates, nil }
func (m *mockClient) GetJobCount(_ context.Context, id int, status string) (int, error) {
	return m.jobCounts[fmt.Sprintf("%d:%s", id, status)], nil
}
func (m *mockClient) GetRecentJobs(_ context.Context, _ time.Time) ([]client.Job, error) { return m.recentJobs, nil }
func (m *mockClient) GetRunningJobCount(_ context.Context) (int, error)                   { return m.running, nil }
func (m *mockClient) GetPendingJobCount(_ context.Context) (int, error)                   { return m.pending, nil }
func (m *mockClient) GetOrganizations(_ context.Context) ([]client.Organization, error)     { return nil, nil }
func (m *mockClient) GetOrgJobTemplateCount(_ context.Context, _ int) (int, error)          { return 0, nil }
func (m *mockClient) GetOrgWorkflowTemplateCount(_ context.Context, _ int) (int, error)     { return 0, nil }
func (m *mockClient) GetOrgProjectCount(_ context.Context, _ int) (int, error)              { return 0, nil }
func (m *mockClient) GetOrgInventoryCount(_ context.Context, _ int) (int, error)            { return 0, nil }
func (m *mockClient) GetOrgHostCount(_ context.Context, _ int) (int, error)                 { return 0, nil }
func (m *mockClient) GetOrgScheduleCount(_ context.Context, _ int) (int, error)             { return 0, nil }
func (m *mockClient) GetInstances(_ context.Context) ([]client.Instance, error)              { return nil, nil }
func (m *mockClient) GetConfig(_ context.Context) (*client.AAPConfig, error)                 { return &client.AAPConfig{}, nil }

type wrap struct{ c *jobs.Collector }
func (w *wrap) Describe(ch chan<- *prometheus.Desc) {}
func (w *wrap) Collect(ch chan<- prometheus.Metric) { _ = w.c.Collect(context.Background(), ch) }

func makeTemplate(id int, name, org string) client.JobTemplate {
	t := client.JobTemplate{ID: id, Name: name}
	t.SummaryFields.Organization.Name = org
	return t
}

func TestJobsCollector_Counts(t *testing.T) {
	mc := &mockClient{
		templates: []client.JobTemplate{makeTemplate(10, "deploy", "Ops")},
		jobCounts: map[string]int{
			"10:successful": 50, "10:failed": 3, "10:canceled": 1, "10:error": 0,
		},
		running: 2,
		pending: 1,
	}

	c := jobs.New()
	require.NoError(t, c.Build(slog.New(slog.NewTextHandler(io.Discard, nil)), mc))

	expected := `
# HELP aap_jobs All-time AAP job count by template and status (gauge; can decrease if AAP purges records).
# TYPE aap_jobs gauge
aap_jobs{job_template="deploy",organization="Ops",status="canceled"} 1
aap_jobs{job_template="deploy",organization="Ops",status="error"} 0
aap_jobs{job_template="deploy",organization="Ops",status="failed"} 3
aap_jobs{job_template="deploy",organization="Ops",status="successful"} 50
# HELP aap_jobs_pending Currently pending AAP jobs.
# TYPE aap_jobs_pending gauge
aap_jobs_pending 1
# HELP aap_jobs_running Currently running AAP jobs.
# TYPE aap_jobs_running gauge
aap_jobs_running 2
`
	err := testutil.CollectAndCompare(&wrap{c}, strings.NewReader(expected),
		"aap_jobs", "aap_jobs_running", "aap_jobs_pending",
	)
	require.NoError(t, err)
}

func TestJobsCollector_IncludeFilter(t *testing.T) {
	mc := &mockClient{
		templates: []client.JobTemplate{
			makeTemplate(1, "deploy", "Ops"),
			makeTemplate(2, "cleanup", "Ops"),
		},
		jobCounts: map[string]int{"1:successful": 5, "2:successful": 3},
	}

	c := jobs.NewWithConfig(jobs.Config{
		IncludeTemplates: regexp.MustCompile(`^(?:deploy)$`),
		ExcludeTemplates: regexp.MustCompile(`^$`),
		IncludeOrgs:      regexp.MustCompile(`.+`),
		ExcludeOrgs:      regexp.MustCompile(`^$`),
		Concurrency:      2,
		DurationLookback: 24 * time.Hour,
	})
	require.NoError(t, c.Build(slog.New(slog.NewTextHandler(io.Discard, nil)), mc))

	ch := make(chan prometheus.Metric, 100)
	require.NoError(t, c.Collect(context.Background(), ch))
	close(ch)

	var seen []string
	for m := range ch {
		var dm dto.Metric
		require.NoError(t, m.Write(&dm))
		for _, l := range dm.GetLabel() {
			if l.GetName() == "job_template" {
				seen = append(seen, l.GetValue())
			}
		}
	}
	assert.Contains(t, seen, "deploy")
	assert.NotContains(t, seen, "cleanup")
}

func TestJobsCollector_DurationHistogram(t *testing.T) {
	tmpl := makeTemplate(1, "deploy", "Ops")
	mc := &mockClient{
		templates: []client.JobTemplate{tmpl},
		jobCounts: map[string]int{"1:successful": 1},
		recentJobs: []client.Job{{
			ID:      999,
			Elapsed: 45.0,
		}},
	}
	mc.recentJobs[0].SummaryFields.Organization.Name = "Ops"
	mc.recentJobs[0].SummaryFields.JobTemplate.Name = "deploy"

	c := jobs.New()
	require.NoError(t, c.Build(slog.New(slog.NewTextHandler(io.Discard, nil)), mc))

	ch := make(chan prometheus.Metric, 100)
	require.NoError(t, c.Collect(context.Background(), ch))
	close(ch)

	var foundHistogram bool
	for m := range ch {
		var dm dto.Metric
		require.NoError(t, m.Write(&dm))
		if dm.GetHistogram() != nil {
			foundHistogram = true
			assert.Equal(t, uint64(1), dm.GetHistogram().GetSampleCount())
			assert.Equal(t, 45.0, dm.GetHistogram().GetSampleSum())
		}
	}
	assert.True(t, foundHistogram, "expected a histogram metric for job durations")
}
