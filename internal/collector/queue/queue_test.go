package queue

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Dominik-esb/aap_exporter/internal/snapshot"
	"github.com/Dominik-esb/aap_exporter/internal/snapshot/snapshottest"
)

type fakeAPI struct{}

func (fakeAPI) GetRunningJobCount(context.Context) (int, error) { return 2, nil }
func (fakeAPI) GetPendingJobCount(context.Context) (int, error) { return 7, nil }

func TestCollect(t *testing.T) {
	s := snapshot.New()
	require.NoError(t, New(fakeAPI{}).Collect(context.Background(), s))
	assert.Equal(t, map[string]float64{"aap.jobs.running{}": 2, "aap.jobs.pending{}": 7}, snapshottest.Values(t, s))
}
