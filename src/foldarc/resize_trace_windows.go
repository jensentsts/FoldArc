//go:build !portable

package main

import (
	"fmt"
	"os"
	"time"
)

// Optional local diagnostics for a real Windows border drag. No filenames,
// coordinates, window captions or document data enter the report. A normal
// launch does not start a sampler or write anything to disk.
type resizeTrace struct {
	dir                                                            string
	active                                                         bool
	start, lastSizing, lastSize, lastTick                          time.Time
	sizing, sizes, ticks                                           int
	maxSizingGap, maxSizeGap, maxTickGap, maxSizeWork, maxTickWork time.Duration
}

func (t *resizeTrace) begin() {
	*t = resizeTrace{dir: t.dir, active: true, start: time.Now()}
}

func trackInterval(previous *time.Time, gap *time.Duration, now time.Time) {
	if !previous.IsZero() {
		*gap = max(*gap, now.Sub(*previous))
	}
	*previous = now
}

func (t *resizeTrace) message(msg uintptr) func() {
	switch msg {
	case 0x231:
		t.begin()
	case 0x214:
		if t.active {
			t.sizing++
			trackInterval(&t.lastSizing, &t.maxSizingGap, time.Now())
		}
	case 5:
		if t.active {
			start := time.Now()
			t.sizes++
			trackInterval(&t.lastSize, &t.maxSizeGap, start)
			return func() { t.maxSizeWork = max(t.maxSizeWork, time.Since(start)) }
		}
	case 0x232:
		if t.active && t.sizing > 0 {
			elapsed := time.Since(t.start)
			go t.write(elapsed)
		}
		t.active = false
	}
	return nil
}

func (t *resizeTrace) tick() func() {
	start := time.Now()
	t.ticks++
	trackInterval(&t.lastTick, &t.maxTickGap, start)
	return func() { t.maxTickWork = max(t.maxTickWork, time.Since(start)) }
}

func (t resizeTrace) write(elapsed time.Duration) {
	f, err := os.CreateTemp(t.dir, "resize-*.txt")
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "duration=%v\nWM_SIZING count=%d max_gap=%v\nWM_SIZE count=%d max_gap=%v max_handler=%v\nUI_tick count=%d max_gap=%v max_handler=%v\n", elapsed, t.sizing, t.maxSizingGap, t.sizes, t.maxSizeGap, t.maxSizeWork, t.ticks, t.maxTickGap, t.maxTickWork)
}
