// Package drain runs tasks that add others.
package drain

import (
	"context"
	"sync"
	"sync/atomic"
)

// Task is a piece of work. It gets the number of the worker that runs it.
type Task func(worker int) error

// Drain runs as many tasks as the channel has room for, and stops at the first
// error. A task may add others.
func Drain(ctx context.Context, workers int, tasks chan Task) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var left atomic.Int64
	left.Store(int64(cap(tasks)))
	var wg sync.WaitGroup
	for worker := range workers {
		wg.Go(func() {
			for {
				select {
				case <-ctx.Done():
					return
				case t, ok := <-tasks:
					if !ok {
						return
					}
					if err := t(worker); err != nil {
						cancel(err)
						return
					}
					if left.Add(-1) == 0 {
						close(tasks)
					}
				}
			}
		})
	}
	wg.Wait()
	return context.Cause(ctx)
}
