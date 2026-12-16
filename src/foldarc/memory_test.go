package main

import (
	"testing"
	"time"
)

func TestPressureHysteresis(t *testing.T) {
	const total = 10 << 30
	level := normalMemory
	for _, step := range []struct {
		free uint64
		want cachePressure
	}{
		{2 << 30, normalMemory}, {900 << 20, lowMemory}, {1100 << 20, lowMemory},
		{480 << 20, criticalMemory}, {560 << 20, criticalMemory},
		{710 << 20, lowMemory}, {1300 << 20, normalMemory},
	} {
		level = pressureFor(total, step.free, level)
		if level != step.want {
			t.Fatalf("%d available: got %v, want %v", step.free, level, step.want)
		}
	}
	if criticalMemory.frameBytes() != 0 || lowMemory.frameBytes() >= normalMemory.frameBytes() {
		t.Fatal("cache pressure levels must reduce optional data")
	}
	if level := systemPressure(normalMemory); level > criticalMemory {
		t.Fatal(level)
	}
}

func TestTrimMediaProtectsLiveData(t *testing.T) {
	a := newApp()
	a.b = &book{local: true}
	a.v.Screen = "gallery"
	now := time.Now()
	for i := range 30 {
		f := &frame{pos: i, pixels: make([]byte, 8), vector: make([]byte, 2)}
		a.cache.put(f, 50)
		a.current = f
	}
	if len(a.cache.recent) != 5 || a.cache.get(25) == nil || a.cache.get(24) != nil {
		t.Fatal("LRU bounds")
	}
	a.cache.trim(20)
	if len(a.cache.recent) != 2 || a.cache.recent[0].pos != 25 {
		t.Fatal("trim forgot most recent frame")
	}
	// The UI must never wait for a worker to finish decoding.
	a.worker.Lock()
	a.trimMedia(now, criticalMemory)
	a.worker.Unlock()
	if len(a.cache.recent) != 2 {
		t.Fatal("concurrent mutation")
	}
	a.trimMedia(now, criticalMemory)
	if a.current == nil || a.current.pos != 29 || len(a.cache.recent) > 0 {
		t.Fatal("visible frame dropped or cache not shed")
	}
	for _, p := range a.cache.recent[:cap(a.cache.recent)] {
		if p != nil {
			t.Fatal("trim retained a backing pointer")
		}
	}
	a.cache.put(a.current, normalMemory.frameBytes())
	a.v.Screen = "list"
	a.cfg.Table.Mode = 2
	a.tiles.book = a.b
	a.tiles.items = map[int]tileImage{0: {key: "visible"}, 1: {key: "old"}}
	a.tiles.slots[0], a.tiles.slots[1] = 1, 2
	a.v.Rows = []row{{ID: 0}}
	a.trimMedia(now, normalMemory)
	if len(a.cache.recent) != 1 {
		t.Fatal("quick return no longer warm")
	}
	a.trimMedia(now.Add(25*time.Second), normalMemory)
	if a.current != nil || len(a.cache.recent) > 0 {
		t.Fatal("hidden pixels retained")
	}
	a.trimMedia(now.Add(26*time.Second), lowMemory)
	if len(a.tiles.items) != 1 || a.tiles.items[0].key != "visible" || a.tiles.slots[1] != 0 || a.tiles.next != 1 {
		t.Fatal("thumbnail eviction damaged live data or did not invalidate the native snapshot")
	}
	a.trimMedia(now.Add(27*time.Second), lowMemory)
	if a.tiles.next != 1 {
		t.Fatal("unnecessary asset reset")
	}
}
