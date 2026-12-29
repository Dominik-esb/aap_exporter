package instances

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Dominik-esb/aap_exporter/internal/client"
	"github.com/Dominik-esb/aap_exporter/internal/snapshot"
	"github.com/Dominik-esb/aap_exporter/internal/snapshot/snapshottest"
)

type fakeAPI []client.Instance

func (f fakeAPI) GetInstances(context.Context) ([]client.Instance, error) { return f, nil }

func TestCollect(t *testing.T) {
	s := snapshot.New()
	require.NoError(t, New(fakeAPI{{
		Hostname: "node1", NodeType: "execution", Version: "4.6", Enabled: true,
		Capacity: 100, ConsumedCapacity: 25, CPU: 8, Memory: 1024,
	}}).Collect(context.Background(), s))
	assert.Equal(t, map[string]float64{
		"aap.instance.capacity{hostname=node1,node_type=execution}":                      100,
		"aap.instance.consumed_capacity{hostname=node1,node_type=execution}":             25,
		"aap.instance.cpu.cores{hostname=node1}":                                         8,
		"aap.instance.memory{hostname=node1}":                                            1024,
		"aap.instance.info{enabled=true,hostname=node1,node_type=execution,version=4.6}": 1,
	}, snapshottest.Values(t, s))
}
