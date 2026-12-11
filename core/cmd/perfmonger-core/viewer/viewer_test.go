package viewer

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestRunPeriodicCallsTickAndStops(t *testing.T) {
	done := make(chan struct{})
	exited := make(chan struct{})
	var count int32
	ticked := make(chan struct{}, 1)

	go func() {
		runPeriodic(done, 5*time.Millisecond, func() {
			atomic.AddInt32(&count, 1)
			select {
			case ticked <- struct{}{}:
			default:
			}
		})
		close(exited)
	}()

	select {
	case <-ticked:
	case <-time.After(2 * time.Second):
		t.Fatal("tick was never called")
	}

	close(done)
	select {
	case <-exited:
	case <-time.After(2 * time.Second):
		t.Fatal("runPeriodic did not return after done was closed")
	}

	after := atomic.LoadInt32(&count)
	time.Sleep(50 * time.Millisecond)
	if got := atomic.LoadInt32(&count); got != after {
		t.Errorf("tick was called after stop: %d -> %d", after, got)
	}
}

func TestRunPeriodicStopsBeforeFirstTick(t *testing.T) {
	done := make(chan struct{})
	close(done)
	var count int32
	runPeriodic(done, time.Hour, func() { atomic.AddInt32(&count, 1) })
	if count != 0 {
		t.Errorf("tick should not be called, got %d", count)
	}
}
