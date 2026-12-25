// Package drain runs tasks that add others.
package drain

import (
	"context"
	"sync"
)

// Task is a piece of work. It gets the number of the worker that runs it.
type Task func(worker int) error

// Queue holds tasks. Serial ones run one at a time, beside the others. They go
// first, or a run would end with a row of them and idle workers.
type Queue struct {
	mu      sync.Mutex
	changed sync.Cond
	serial  []Task
	others  []Task
	running int
	busy    bool // whether a serial task runs
}

// New returns an empty queue.
func New() *Queue {
	q := &Queue{}
	q.changed.L = &q.mu
	return q
}

// Add adds a task. A task may add others while it runs.
func (q *Queue) Add(serial bool, t Task) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if serial {
		q.serial = append(q.serial, t)
	} else {
		q.others = append(q.others, t)
	}
	q.changed.Broadcast()
}

// Drain runs all tasks, and stops at the first error.
func (q *Queue) Drain(ctx context.Context, workers int) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	defer context.AfterFunc(ctx, func() {
		q.mu.Lock() // a worker is then either waiting, or has yet to look at ctx
		defer q.mu.Unlock()
		q.changed.Broadcast()
	})()
	var wg sync.WaitGroup
	for worker := range workers {
		wg.Go(func() {
			for {
				t, serial := q.next(ctx)
				if t == nil {
					return
				}
				if err := t(worker); err != nil {
					cancel(err)
				}
				q.finish(serial)
			}
		})
	}
	wg.Wait()
	return context.Cause(ctx)
}

// next waits for a task that may run now, and returns nil when none will come.
func (q *Queue) next(ctx context.Context) (t Task, serial bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for ctx.Err() == nil {
		switch {
		case !q.busy && len(q.serial) > 0:
			t, q.serial = q.serial[0], q.serial[1:]
			q.busy = true
			q.running++
			return t, true
		case len(q.others) > 0:
			t, q.others = q.others[0], q.others[1:]
			q.running++
			return t, false
		case q.running == 0:
			return nil, false
		}
		q.changed.Wait()
	}
	return nil, false
}

func (q *Queue) finish(serial bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.running--
	if serial {
		q.busy = false
	}
	q.changed.Broadcast()
}
