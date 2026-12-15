//go:build !portable

package main

import (
	"slices"
	"testing"
	"time"
)

func TestViewPickerCadence(t *testing.T) {
	start := time.Unix(100, 0)
	p := viewPicker{open: true, moving: true, started: start, beam: -glintRadius}
	// The first tick is still outside the silhouettes. Once the band enters,
	// each tick at normal display cadence must advance the frame.
	if p.advance(start.Add(time.Second/60), false) {
		t.Fatal("redrew while offscreen")
	}
	for i := 2; i <= 130; i++ {
		now := start.Add(time.Duration(i) * time.Second / 60)
		if !p.advance(now, false) || !p.animating() {
			t.Fatal("dropped active tick", i)
		}
		if p.advance(now, false) {
			t.Fatal("duplicate redraw")
		}
	}
	if !p.advance(start.Add(2350*time.Millisecond), false) || p.animating() || p.advance(start.Add(2500*time.Millisecond), false) {
		t.Fatal("repainted after the beam exited")
	}
	// No catch-up loop after a long stall or minimize/restore.
	p.advance(start.Add(12*glintPeriod+650*time.Millisecond), false)
	if !p.animating() || p.beam != 140 {
		t.Fatal("phase drift", p.beam)
	}
	p.moving = false
	p.advance(start, false)
	if p.animating() || p.advance(start.Add(time.Second), false) || p.beam != -glintRadius {
		t.Fatal("reduced motion")
	}
	if !p.advance(start, true) {
		t.Fatal("palette did not change")
	}
	p.moving = true
	p.creating = true
	if p.animating() || p.advance(start, false) {
		t.Fatal("new-item picker animated")
	}
	p.creating, p.open = false, false
	if p.animating() || p.advance(start, false) {
		t.Fatal("closed picker animated")
	}
}

func TestViewPickerSketches(t *testing.T) {
	p := viewPicker{open: true, moving: true, started: time.Unix(100, 0)}
	for _, dark := range []bool{false, true, false} {
		p.advance(p.started, dark)
		for mode := 0; mode < 4; mode++ {
			p.beam = -glintRadius
			base := slices.Clone(p.sketch(mode))
			if mode == 0 {
				want := uint32(0xff4c95d8)
				if dark {
					want = 0xff5b99d5
				}
				if base[14*sketchW+16] != want {
					t.Fatal("incorrect palette")
				}
			}
			p.beam = glintEnd
			if !slices.Equal(base, p.sketch(mode)) {
				t.Fatal("stale pixels", mode)
			}
			p.beam = mode%2*glintColStep + mode/2*glintRowStep + 120
			lit := p.sketch(mode)
			if slices.Equal(base, lit) {
				t.Fatal("missing glint", mode)
			}
			for i, px := range lit {
				if px>>24 != base[i]>>24 {
					t.Fatal("glint changed silhouette", mode, i)
				}
			}
		}
	}
}

func BenchmarkViewPickerGlint(b *testing.B) {
	p := viewPicker{open: true, moving: true, started: time.Unix(100, 0)}
	for i := 0; i < 4; i++ {
		p.sketch(i)
	}
	now := p.started
	b.ReportAllocs()
	for b.Loop() {
		now = now.Add(time.Second / 60)
		if p.advance(now, false) {
			for i := 0; i < 4; i++ {
				p.sketch(i)
			}
		}
	}
}
