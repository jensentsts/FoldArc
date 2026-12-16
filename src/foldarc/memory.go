package main

import (
	"sync/atomic"
	"time"
)

// A budget limits optional decoded data. The displayed image, in-flight
// operations and user data are never discarded to meet a cache target.
type cachePressure uint32

const (
	normalMemory cachePressure = iota
	lowMemory
	criticalMemory
)

func pressureFor(total, available uint64, previous cachePressure) cachePressure {
	if total == 0 || available > total {
		return normalMemory
	}
	// Do not toggle prefetch repeatedly around a threshold. On machines
	// with lots of RAM, leave the cache alone when several GiB are free.
	warn := min(uint64(2<<30), max(uint64(768<<20), total/10))
	critical := warn / 2
	if previous >= lowMemory {
		warn += warn / 4
	}
	if previous == criticalMemory {
		critical += critical / 4
	}
	if available < critical {
		return criticalMemory
	}
	if available < warn {
		return lowMemory
	}
	return normalMemory
}

func (p cachePressure) frameBytes() int {
	switch p {
	case criticalMemory:
		return 0
	case lowMemory:
		return 32 << 20
	default:
		return frameBudget
	}
}

// The sensor is process-wide. Probe only while media is active and from
// workers: even reading a procfs file can stall. Keep the previous sample
// available to consumers without waiting for the OS or another goroutine.
type memorySensor struct {
	reading atomic.Bool
	next    atomic.Int64
	level   atomic.Uint32
}

var mediaMemory memorySensor

func (s *memorySensor) current() cachePressure { return cachePressure(s.level.Load()) }

func (s *memorySensor) probe() cachePressure {
	if time.Now().Unix() >= s.next.Load() && s.reading.CompareAndSwap(false, true) {
		s.level.Store(uint32(systemPressure(s.current())))
		s.next.Store(time.Now().Unix() + 3)
		s.reading.Store(false)
	}
	return s.current()
}

// Called on the UI thread. Release hidden data after a short return window.
// Never wait for the decoder, force a GC, or evict the visible viewport.
func (a *app) maintainMedia() {
	if a.current == nil && len(a.tiles.items) == 0 && a.mediaCheck.IsZero() {
		return
	}
	now := time.Now()
	if now.Before(a.mediaCheck) {
		return
	}
	a.mediaCheck = now.Add(3 * time.Second)
	if now.Unix() >= mediaMemory.next.Load() && !mediaMemory.reading.Load() {
		go mediaMemory.probe()
	}
	a.trimMedia(now, mediaMemory.current())
}

func (a *app) trimMedia(now time.Time, pressure cachePressure) {
	gallery := a.v.Screen == "gallery"
	if gallery {
		a.galleryIdle = time.Time{}
	} else if a.galleryIdle.IsZero() {
		a.galleryIdle = now
	}
	idle := !gallery && now.Sub(a.galleryIdle) >= 20*time.Second
	if (idle || pressure != normalMemory) && a.worker.TryLock() {
		if gallery {
			a.cache.trim(pressure.frameBytes())
		} else {
			a.cache = frames{}
			a.current = nil
			if len(a.tiles.items) == 0 {
				a.mediaCheck = time.Time{}
			}
		}
		a.worker.Unlock()
	}
	if pressure != normalMemory {
		a.trimTiles()
	}
}
