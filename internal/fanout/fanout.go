// Package fanout runs many API requests with limited concurrency and sums up
// their errors.
package fanout

import (
	"context"
	"fmt"
	"sync"
)

// Task is one unit of work.
type Task func(ctx context.Context) error

// PartialError means that some, but not all, tasks failed: there are results,
// but not all of them.
type PartialError struct {
	Failed, Total int
	Err           error // the first error
}

func (e *PartialError) Error() string {
	return fmt.Sprintf("%d of %d requests failed, first error: %v", e.Failed, e.Total, e.Err)
}

func (e *PartialError) Unwrap() error { return e.Err }

// Run runs all tasks, at most limit at a time. It returns nil if all succeed,
// a *PartialError if some fail, and a plain error if all fail or ctx is done.
func Run(ctx context.Context, limit int, tasks []Task) error {
	var (
		wg     sync.WaitGroup
		mu     sync.Mutex
		first  error
		failed int
		sem    = make(chan struct{}, max(limit, 1))
	)
	for _, task := range tasks {
		sem <- struct{}{}
		if ctx.Err() != nil {
			break
		}
		wg.Go(func() {
			defer func() { <-sem }()
			if err := task(ctx); err != nil {
				mu.Lock()
				defer mu.Unlock()
				failed++
				if first == nil {
					first = err
				}
			}
		})
	}
	wg.Wait()
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case failed == 0:
		return nil
	case failed == len(tasks):
		return fmt.Errorf("all %d requests failed, first error: %w", failed, first)
	default:
		return &PartialError{Failed: failed, Total: len(tasks), Err: first}
	}
}
