package platform_test

import (
	"context"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Dominik-esb/aap_exporter/internal/client"
	"github.com/Dominik-esb/aap_exporter/internal/collector/platform"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/require"
)

type mockClient struct {
	orgs       []client.Organization
	jtCount    map[int]int
	wjtCount   map[int]int
	projCount  map[int]int
	invCount   map[int]int
	hostCount  map[int]int
	schedCount map[int]int
	cfg        *client.AAPConfig
}

func (m *mockClient) GetOrganizations(_ context.Context) ([]client.Organization, error) {
	return m.orgs, nil
}
func (m *mockClient) GetOrgJobTemplateCount(_ context.Context, id int) (int, error) {
	return m.jtCount[id], nil
}
func (m *mockClient) GetOrgWorkflowTemplateCount(_ context.Context, id int) (int, error) {
	return m.wjtCount[id], nil
}
func (m *mockClient) GetOrgProjectCount(_ context.Context, id int) (int, error) {
	return m.projCount[id], nil
}
func (m *mockClient) GetOrgInventoryCount(_ context.Context, id int) (int, error) {
	return m.invCount[id], nil
}
func (m *mockClient) GetOrgHostCount(_ context.Context, id int) (int, error) {
	return m.hostCount[id], nil
}
func (m *mockClient) GetOrgScheduleCount(_ context.Context, id int) (int, error) {
	return m.schedCount[id], nil
}
func (m *mockClient) GetConfig(_ context.Context) (*client.AAPConfig, error) { return m.cfg, nil }
func (m *mockClient) GetJobTemplates(_ context.Context) ([]client.JobTemplate, error) {
	return nil, nil
}
func (m *mockClient) GetJobCount(_ context.Context, _ int, _ string) (int, error) { return 0, nil }
func (m *mockClient) GetRecentJobs(_ context.Context, _ time.Time) ([]client.Job, error) {
	return nil, nil
}
func (m *mockClient) GetInstances(_ context.Context) ([]client.Instance, error) { return nil, nil }
func (m *mockClient) GetRunningJobCount(_ context.Context) (int, error)         { return 0, nil }
func (m *mockClient) GetPendingJobCount(_ context.Context) (int, error)         { return 0, nil }

type wrap struct{ c *platform.Collector }

func (w *wrap) Describe(ch chan<- *prometheus.Desc) {}
func (w *wrap) Collect(ch chan<- prometheus.Metric) { _ = w.c.Collect(context.Background(), ch) }

func mustRegexp(s string) *regexp.Regexp { return regexp.MustCompile(s) }

func TestPlatformCollector_OrgCounts(t *testing.T) {
	mc := &mockClient{
		orgs:       []client.Organization{{ID: 1, Name: "Ops"}},
		jtCount:    map[int]int{1: 5},
		wjtCount:   map[int]int{1: 2},
		projCount:  map[int]int{1: 3},
		invCount:   map[int]int{1: 4},
		hostCount:  map[int]int{1: 100},
		schedCount: map[int]int{1: 7},
		cfg: &client.AAPConfig{
			Version: "4.6.23",
			LicenseInfo: struct {
				LicenseType      string  `json:"license_type"`
				TimeRemaining    float64 `json:"time_remaining"`
				InstanceCount    int     `json:"instance_count"`
				FreeInstances    int     `json:"free_instances"`
				CurrentInstances int     `json:"current_instances"`
			}{
				LicenseType: "enterprise", TimeRemaining: 86400,
				InstanceCount: 6500, FreeInstances: 6400, CurrentInstances: 100,
			},
		},
	}

	c := platform.New()
	require.NoError(t, c.Build(slog.New(slog.NewTextHandler(io.Discard, nil)), mc))

	expected := `
# HELP aap_job_templates Job templates per organization.
# TYPE aap_job_templates gauge
aap_job_templates{organization="Ops"} 5
# HELP aap_license_expiry_seconds Seconds until license expiry.
# TYPE aap_license_expiry_seconds gauge
aap_license_expiry_seconds 86400
# HELP aap_license_instances_free Free managed host slots remaining.
# TYPE aap_license_instances_free gauge
aap_license_instances_free 6400
# HELP aap_license_instances_limit Maximum managed hosts allowed by license.
# TYPE aap_license_instances_limit gauge
aap_license_instances_limit 6500
`
	err := testutil.CollectAndCompare(&wrap{c}, strings.NewReader(expected),
		"aap_job_templates",
		"aap_license_expiry_seconds",
		"aap_license_instances_free",
		"aap_license_instances_limit",
	)
	require.NoError(t, err)
}

func TestPlatformCollector_ExcludeOrg(t *testing.T) {
	mc := &mockClient{
		orgs:    []client.Organization{{ID: 1, Name: "Ops"}, {ID: 2, Name: "Dev"}},
		jtCount: map[int]int{1: 5, 2: 3},
		cfg:     &client.AAPConfig{},
	}

	c := platform.NewWithConfig(platform.Config{
		IncludeOrgs: mustRegexp(`.+`),
		ExcludeOrgs: mustRegexp(`^(?:Dev)$`),
	})
	require.NoError(t, c.Build(slog.New(slog.NewTextHandler(io.Discard, nil)), mc))

	ch := make(chan prometheus.Metric, 100)
	require.NoError(t, c.Collect(context.Background(), ch))
	close(ch)

	var orgs []string
	for m := range ch {
		var dm dto.Metric
		require.NoError(t, m.Write(&dm))
		for _, l := range dm.GetLabel() {
			if l.GetName() == "organization" {
				orgs = append(orgs, l.GetValue())
			}
		}
	}
	require.Contains(t, orgs, "Ops")
	require.NotContains(t, orgs, "Dev")
}
