package drain

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestDrain(t *testing.T) {
	const workers = 4
	q := New()
	var all, serial, most, mostSerial atomic.Int64
	// enter counts how many tasks run at once.
	enter := func(now, most *atomic.Int64) {
		n := now.Add(1)
		for old := most.Load(); n > old && !most.CompareAndSwap(old, n); old = most.Load() {
		}
	}
	var now, nowSerial atomic.Int64
	task := func(isSerial bool, more func()) Task {
		return func(int) error {
			enter(&now, &most)
			defer now.Add(-1)
			if isSerial {
				enter(&nowSerial, &mostSerial)
				defer nowSerial.Add(-1)
				serial.Add(1)
			}
			time.Sleep(time.Millisecond)
			all.Add(1)
			more()
			return nil
		}
	}
	for i := range 20 {
		q.Add(i%2 == 0, task(i%2 == 0, func() {
			for j := range 4 {
				q.Add(j%2 == 0, task(j%2 == 0, func() {}))
			}
		}))
	}
	if err := q.Drain(t.Context(), workers); err != nil {
		t.Fatal(err)
	}
	if all.Load() != 100 || serial.Load() != 50 {
		t.Errorf("%d tasks ran, %d of them serial", all.Load(), serial.Load())
	}
	if mostSerial.Load() != 1 || most.Load() < 2 || most.Load() > workers {
		t.Errorf("up to %d ran at once, and %d serial ones", most.Load(), mostSerial.Load())
	}
}

// A worker that waits for a serial task to end must hear of the end of the run.
func TestDrainStops(t *testing.T) {
	want := errors.New("stop")
	for name, serial := range map[string]bool{"serial": true, "others": false} {
		t.Run(name, func(t *testing.T) {
			q := New()
			for range 10 {
				q.Add(serial, func(int) error { time.Sleep(10 * time.Millisecond); return want })
			}
			if err := q.Drain(t.Context(), 4); !errors.Is(err, want) {
				t.Errorf("got %v", err)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	q := New()
	q.Add(true, func(int) error { cancel(); <-ctx.Done(); time.Sleep(10 * time.Millisecond); return nil })
	q.Add(true, func(int) error { t.Error("ran after the end"); return nil })
	if err := q.Drain(ctx, 2); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}
