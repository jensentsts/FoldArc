package main

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestCancelledReadersLeaveBlockedQueue(t *testing.T) {
	var g readerGate
	g.Lock()
	defer g.Unlock()
	var wg sync.WaitGroup
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ready := make(chan struct{}, 256)
	for range cap(ready) {
		wg.Go(func() {
			ready <- struct{}{}
			if g.acquire(ctx) {
				g.Unlock()
				t.Error("read entered busy worker")
			}
		})
	}
	for range cap(ready) {
		<-ready
	}
	cancel()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("cancelled readers still waiting on the active job")
	}
	if g.TryLock() {
		t.Fatal("cancellation released the active job")
	}
}

func TestLatestProgressLeavesQueueSpace(t *testing.T) {
	a := newApp()
	notify := a.jobProgress()
	if n := testing.AllocsPerRun(1000, func() { notify(1, 3, "example/path.txt") }); n != 0 {
		t.Fatalf("notification allocates %.1f objects", n)
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			name := fmt.Sprintf("%d/file", i)
			for j := range 12500 {
				notify(int64(j), 12500, name)
			}
		})
	}
	wg.Wait()
	notify(3, 4, "folder/new.txt")
	if got := len(a.update); got != 1 {
		t.Fatalf("pending progress callbacks %d", got)
	}
	ran := false
	a.update <- func() { ran = true; a.update <- func() { ran = false } }
	a.drain()
	if !ran || a.v.Progress != 75 || a.v.ProgressName != "new.txt" || len(a.update) != 1 {
		t.Fatalf("did not yield with the latest progress: %d %q", a.v.Progress, a.v.ProgressName)
	}
	notify(5, 4, "last")
	a.drain()
	if ran || a.v.Progress != 100 || a.v.ProgressName != "last" || len(a.update) != 0 {
		t.Fatal("lost later notification")
	}
}

func TestWorkerSlotsAndLateDelivery(t *testing.T) {
	a := newApp()
	s := make(workerSlots, 2)
	if !s.acquire(t.Context()) || !s.acquire(t.Context()) {
		t.Fatal("capacity")
	}
	ctx, cancel := context.WithCancel(t.Context())
	result := make(chan bool, 1)
	go func() { result <- s.acquire(ctx) }()
	a.deliver(ctx, func() { t.Error("superseded callback ran") })
	cancel()
	select {
	case ok := <-result:
		if ok || len(s) != cap(s) {
			t.Fatal("stale job admitted")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled waiter did not exit")
	}
	s.release()
	s.release()
	if s.acquire(ctx) || len(s) != 0 {
		t.Fatal("cancelled request took a slot")
	}
	a.drain()
	count := 0
	for range cap(a.update) {
		a.deliver(t.Context(), func() { count++ })
	}
	a.drain()
	if count == 0 || count > 16 {
		t.Fatal("did not yield to input", count)
	}
	for len(a.update) > 0 {
		a.drain()
	}
	if count != cap(a.update) {
		t.Fatal("dropped a committed notification")
	}
}

func TestBranchCancellationIsIndependent(t *testing.T) {
	d := diskNavigation{}
	n := d.folder("a")
	ctx, stop := context.WithCancel(t.Context())
	n.cancel = stop
	n.cancelRead()
	n.cancelRead()
	if n.cancel != nil || ctx.Err() == nil {
		t.Fatal("stale branch not cancelled")
	}
	if _, err := readBranch(ctx, t.TempDir()); err != context.Canceled {
		t.Fatal(err)
	}
	ctx, stop = context.WithCancel(t.Context())
	n.cancel = stop
	d.resetFolders()
	if len(d.folders) != 0 || ctx.Err() == nil {
		t.Fatal("discard retained pending scan")
	}
}

func TestCancelJobWaitingOnBackgroundReader(t *testing.T) {
	a := newApp()
	a.worker.Lock()
	defer a.worker.Unlock()
	a.run("test", func(context.Context, progress) (func(), error) {
		t.Error("ran cancelled job")
		return nil, nil
	})
	a.cancel()
	select {
	case f := <-a.update:
		f()
	case <-time.After(2 * time.Second):
		t.Fatal("busy state held by a cancelled job")
	}
	if a.v.Busy || a.cancel != nil || a.worker.TryLock() {
		t.Fatal("invalid owner or cancellation state")
	}
}
