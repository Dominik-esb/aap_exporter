package fanout

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errBoom = errors.New("boom")

func ok(context.Context) error   { return nil }
func fail(context.Context) error { return errBoom }

func TestRun_AllSucceed(t *testing.T) {
	assert.NoError(t, Run(context.Background(), 2, []Task{ok, ok, ok}))
	assert.NoError(t, Run(context.Background(), 2, nil))
}

func TestRun_SomeFail(t *testing.T) {
	err := Run(context.Background(), 2, []Task{ok, fail, ok, fail})
	var pe *PartialError
	require.ErrorAs(t, err, &pe)
	assert.Equal(t, 2, pe.Failed)
	assert.Equal(t, 4, pe.Total)
	assert.ErrorIs(t, err, errBoom)
}

func TestRun_AllFailIsNotPartial(t *testing.T) {
	err := Run(context.Background(), 2, []Task{fail, fail})
	assert.ErrorIs(t, err, errBoom)
	var pe *PartialError
	assert.False(t, errors.As(err, &pe))
}

func TestRun_CancelledIsNotPartial(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var ran atomic.Int64
	stop := func(context.Context) error { ran.Add(1); cancel(); return nil }
	err := Run(ctx, 1, []Task{stop, stop, stop, stop})
	assert.ErrorIs(t, err, context.Canceled)
	var pe *PartialError
	assert.False(t, errors.As(err, &pe))
	assert.EqualValues(t, 1, ran.Load(), "no task starts after cancellation")
}

func TestRun_LimitsConcurrency(t *testing.T) {
	var cur, peak atomic.Int64
	task := func(context.Context) error {
		n := cur.Add(1)
		for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		time.Sleep(5 * time.Millisecond)
		cur.Add(-1)
		return nil
	}
	require.NoError(t, Run(context.Background(), 3, []Task{task, task, task, task, task, task, task, task, task}))
	assert.EqualValues(t, 3, peak.Load())
}
