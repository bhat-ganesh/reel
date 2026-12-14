package release

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestForEachBoundsConcurrency(t *testing.T) {
	var running, peak, done atomic.Int32
	forEach(40, 5, func(int) {
		n := running.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
		running.Add(-1)
		done.Add(1)
	})
	if done.Load() != 40 {
		t.Fatalf("every item must run, ran %d", done.Load())
	}
	if peak.Load() > 5 {
		t.Fatalf("more than 5 ran at once: %d", peak.Load())
	}
	if peak.Load() < 2 {
		t.Fatalf("expected real parallelism, peak was %d", peak.Load())
	}
}
