package parallel

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRunLimitsConcurrency(t *testing.T) {
	var running, highest atomic.Int32
	task := func(context.Context) error {
		now := running.Add(1)
		for {
			seen := highest.Load()
			if now <= seen || highest.CompareAndSwap(seen, now) {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
		running.Add(-1)
		return nil
	}
	if err := Run(context.Background(), 2, task, task, task, task, task); err != nil {
		t.Fatal(err)
	}
	if got := highest.Load(); got != 2 {
		t.Fatalf("serentak %d, ingin 2", got)
	}
}

func TestRunCancelsSiblingsOnError(t *testing.T) {
	broken := errors.New("rusak")
	err := Run(context.Background(), 2,
		func(context.Context) error { return broken },
		func(ctx context.Context) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(5 * time.Second):
				return errors.New("tidak dibatalkan")
			}
		})
	if !errors.Is(err, broken) {
		t.Fatalf("galat %v", err)
	}
}

func TestRunTurnsPanicIntoError(t *testing.T) {
	err := Run(context.Background(), 2, func(context.Context) error { panic("meledak") })
	if err == nil || !strings.Contains(err.Error(), "meledak") {
		t.Fatalf("galat %v", err)
	}
}
