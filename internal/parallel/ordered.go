// Package parallel runs independent file computations with ordered publication.
package parallel

import (
	"context"
	"runtime"
	"sync"
)

// Bound simultaneous file buffers, parsers and backend requests even on large hosts.
func Width() int { return min(4, runtime.GOMAXPROCS(0)) }

// Ordered runs work concurrently, then calls commit in input order on the
// producer's goroutine. Each slot holds reusable scratch for one in-flight
// input. Returning from Ordered always joins all work, including on error.
func Ordered[T, R any](ctx context.Context, slots []R, produce func(func(T) error) error, work func(T, *R), commit func(T, *R) error) error {
	if len(slots) == 1 {
		return produce(func(in T) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			work(in, &slots[0])
			if err := ctx.Err(); err != nil {
				return err
			}
			return commit(in, &slots[0])
		})
	}

	type task struct {
		ready chan struct{}
		input T
	}
	tasks := make([]task, len(slots))
	var workers sync.WaitGroup
	defer workers.Wait()
	jobs := make(chan int, len(slots))
	defer close(jobs)
	next, pending := 0, 0
	drain := func() error {
		i := next % len(slots)
		t := &tasks[i]
		<-t.ready
		next++
		pending--
		if err := ctx.Err(); err != nil {
			return err
		}
		return commit(t.input, &slots[i])
	}
	err := produce(func(in T) error {
		if pending == len(slots) {
			if err := drain(); err != nil {
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		i := (next + pending) % len(slots)
		t := &tasks[i]
		t.input = in
		if t.ready == nil {
			t.ready = make(chan struct{}, 1)
			workers.Go(func() {
				for j := range jobs {
					work(tasks[j].input, &slots[j])
					tasks[j].ready <- struct{}{}
				}
			})
		}
		jobs <- i
		pending++
		return nil
	})
	for err == nil && pending > 0 {
		err = drain()
	}
	return err
}
