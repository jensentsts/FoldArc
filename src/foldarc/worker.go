package main

import (
	"context"
	"path"
	"sync"
	"sync/atomic"
)

// Independent views share spare CPU capacity. A caller always has its
// own execution lane. If the budget is in use, do the work there instead
// of waiting for a different view or starting another whole worker pool.
type helperBudget struct{ used atomic.Int32 }

func (p *helperBudget) claim(want, limit int) int {
	inUse := p.used.Load()
	n := min(want, limit-int(inUse))
	if n <= 0 || !p.used.CompareAndSwap(inUse, inUse+int32(n)) {
		return 0
	}
	return n
}

func (p *helperBudget) release(n int) { p.used.Add(-int32(n)) }

var fileHelpers helperBudget

// Readers for streaming formats and edits share one exclusive owner. Unlike
// a queued Mutex.Lock, waiting for a superseded preview is cancellable even
// when the current owner is blocked in a slow OS read. Zero value is ready.
type readerGate struct {
	once sync.Once
	busy workerSlots
}

func (g *readerGate) init() { g.once.Do(func() { g.busy = make(workerSlots, 1) }) }

func (g *readerGate) Lock() {
	g.init()
	g.busy <- struct{}{}
}

func (g *readerGate) TryLock() bool {
	g.init()
	select {
	case g.busy <- struct{}{}:
		return true
	default:
		return false
	}
}

func (g *readerGate) acquire(ctx context.Context) bool {
	g.init()
	return g.busy.acquire(ctx)
}

func (g *readerGate) Unlock() { g.busy.release() }

// Limit independent kinds of blocking work separately. A hung icon
// provider must not take a file reader's slot (or vice versa). Wait only
// from a worker, never the UI thread. The waiting request can be cancelled.
type workerSlots chan struct{}

func (s workerSlots) release() { <-s }
func (s workerSlots) acquire(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	select {
	case s <- struct{}{}:
		if ctx.Err() != nil {
			s.release()
			return false
		}
		return true
	case <-ctx.Done():
		return false
	}
}

// Only UI callbacks can touch the current model. Check again at execution:
// cancellation can race with an enqueue into a buffered channel.
func (a *app) deliver(ctx context.Context, fn func()) {
	if ctx.Err() != nil {
		return
	}
	select {
	case <-ctx.Done():
	case a.update <- func() {
		if ctx.Err() == nil {
			fn()
		}
	}:
	}
}

// Report the most recent value at most once per UI drain. A noisy producer
// cannot fill the command queue with stale filenames or delay completion.
// Only the UI callback touches the view, and it precedes job completion.
func (a *app) jobProgress() progress {
	var mu sync.Mutex
	var pending bool
	var pct int
	var current string
	apply := func() {
		mu.Lock()
		a.v.Progress, a.v.ProgressName = pct, path.Base(current)
		pending = false
		mu.Unlock()
	}
	return func(done, total int64, name string) {
		p := 0
		if total > 0 {
			p = int(100 * float64(min(total, max(0, done))) / float64(total))
		}
		mu.Lock()
		pct, current = p, name
		if !pending {
			select {
			case a.update <- apply:
				pending = true
			default:
			}
		}
		mu.Unlock()
	}
}
