package parallel

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
)

func TestOrderedReusesSlotsInOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		last := make(chan struct{})
		var slots [3]int
		committed := 0
		err := Ordered(t.Context(), slots[:], func(submit func(int) error) error {
			for i := range 17 {
				if err := submit(i); err != nil {
					return err
				}
			}
			return nil
		}, func(i int, slot *int) {
			switch i {
			case 0:
				<-last // The first file must wait for a later file.
			case 2:
				close(last)
			}
			*slot = i * i
		}, func(i int, slot *int) error {
			if i != committed || *slot != i*i {
				t.Fatalf("commit %d got input %d, value %d", committed, i, *slot)
			}
			committed++
			return nil
		})
		if err != nil || committed != 17 {
			t.Fatalf("committed %d: %v", committed, err)
		}
	})
}

func TestOrderedStopsAndJoins(t *testing.T) {
	limit := errors.New("result limit")
	for _, width := range []int{1, 4} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			slots := make([]bool, width)
			err := Ordered(ctx, slots, func(submit func(int) error) error {
				for i := range width + 1 {
					if err := submit(i); err != nil {
						return err
					}
				}
				return nil
			}, func(i int, done *bool) {
				if i != 0 {
					<-ctx.Done()
				}
				*done = true
			}, func(i int, _ *bool) error {
				cancel()
				return limit
			})
			if err != limit {
				t.Fatalf("commit error lost: %v", err)
			}
			for i, done := range slots {
				if !done {
					t.Fatalf("returned before worker %d finished", i)
				}
			}
		})
	}
}

func TestOrderedCanceledWorkIsNotCommitted(t *testing.T) {
	for _, width := range []int{1, 4} {
		ctx, cancel := context.WithCancel(t.Context())
		err := Ordered(ctx, make([]int, width), func(submit func(int) error) error {
			return submit(0)
		}, func(int, *int) {
			cancel()
		}, func(int, *int) error {
			t.Error("published canceled result")
			return nil
		})
		if err != context.Canceled {
			t.Fatalf("got %v after cancellation", err)
		}
	}
}
