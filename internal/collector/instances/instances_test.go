package instances_test

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/Dominik-esb/aap_exporter/internal/client"
	"github.com/Dominik-esb/aap_exporter/internal/collector/instances"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
)

// noopClient satisfies client.Client; only GetInstances returns real data.
type noopClient struct{ insts []client.Instance }

func (n *noopClient) GetInstances(_ context.Context) ([]client.Instance, error) { return n.insts, nil }
func (n *noopClient) GetJobTemplates(_ context.Context) ([]client.JobTemplate, error) {
	return nil, nil
}
func (n *noopClient) GetJobCount(_ context.Context, _ int, _ string) (int, error) { return 0, nil }
func (n *noopClient) GetOrganizations(_ context.Context) ([]client.Organization, error) {
	return nil, nil
}
func (n *noopClient) GetOrgJobTemplateCount(_ context.Context, _ int) (int, error) { return 0, nil }
func (n *noopClient) GetOrgWorkflowTemplateCount(_ context.Context, _ int) (int, error) {
	return 0, nil
}
func (n *noopClient) GetOrgProjectCount(_ context.Context, _ int) (int, error)   { return 0, nil }
func (n *noopClient) GetOrgInventoryCount(_ context.Context, _ int) (int, error) { return 0, nil }
func (n *noopClient) GetOrgHostCount(_ context.Context, _ int) (int, error)      { return 0, nil }
func (n *noopClient) GetOrgScheduleCount(_ context.Context, _ int) (int, error)  { return 0, nil }
func (n *noopClient) GetRecentJobs(_ context.Context, _ time.Time) ([]client.Job, error) {
	return nil, nil
}
func (n *noopClient) GetRunningJobCount(_ context.Context) (int, error) { return 0, nil }
func (n *noopClient) GetPendingJobCount(_ context.Context) (int, error) { return 0, nil }
func (n *noopClient) GetConfig(_ context.Context) (*client.AAPConfig, error) {
	return &client.AAPConfig{}, nil
}

type wrap struct{ c *instances.Collector }

func (w *wrap) Describe(ch chan<- *prometheus.Desc) {}
func (w *wrap) Collect(ch chan<- prometheus.Metric) { _ = w.c.Collect(context.Background(), ch) }

func TestInstancesCollector(t *testing.T) {
	mc := &noopClient{insts: []client.Instance{
		{
			Hostname:         "ctrl.example.com",
			NodeType:         "control",
			Version:          "4.6.23",
			Enabled:          true,
			Capacity:         297,
			ConsumedCapacity: 10,
			CPU:              8,
			Memory:           1073741824,
		},
	}}

	c := instances.New()
	require.NoError(t, c.Build(slog.New(slog.NewTextHandler(io.Discard, nil)), mc))

	expected := `
# HELP aap_instance_capacity Capacity of the AAP node.
# TYPE aap_instance_capacity gauge
aap_instance_capacity{hostname="ctrl.example.com",node_type="control"} 297
# HELP aap_instance_consumed_capacity Consumed capacity of the AAP node.
# TYPE aap_instance_consumed_capacity gauge
aap_instance_consumed_capacity{hostname="ctrl.example.com",node_type="control"} 10
# HELP aap_instance_cpu_cores CPU cores on the AAP node.
# TYPE aap_instance_cpu_cores gauge
aap_instance_cpu_cores{hostname="ctrl.example.com"} 8
# HELP aap_instance_memory_bytes Memory bytes on the AAP node.
# TYPE aap_instance_memory_bytes gauge
aap_instance_memory_bytes{hostname="ctrl.example.com"} 1.073741824e+09
`
	err := testutil.CollectAndCompare(&wrap{c}, strings.NewReader(expected),
		"aap_instance_capacity",
		"aap_instance_consumed_capacity",
		"aap_instance_cpu_cores",
		"aap_instance_memory_bytes",
	)
	require.NoError(t, err)
}
