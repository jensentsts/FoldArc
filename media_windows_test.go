//go:build !portable

package main

import (
	"testing"
	"time"
)

func TestMediaSeekAcknowledgement(t *testing.T) {
	now := time.Now()
	m := mediaPlayer{duration: 120_000_000, seekTarget: 78_000_000, seekingUntil: now.Add(2 * time.Second)}
	for _, old := range []int64{0, 20_000_000, 112_000_000} {
		if m.displayPosition(now, old) != m.seekTarget {
			t.Fatal("thumb jumped to stale decoder time")
		}
	}
	if m.displayPosition(now, 79_000_000) != 79_000_000 || !m.seekingUntil.IsZero() {
		t.Fatal("seek not acknowledged")
	}
	m.seekingUntil = now.Add(time.Second)
	if m.displayPosition(now.Add(2*time.Second), 50_000_000) != 50_000_000 {
		t.Fatal("stuck on failed seek")
	}
}

func TestMediaControls(t *testing.T) {
	for seconds, want := range map[int64]string{-1: "00:00", 9: "00:09", 60: "01:00", 3599: "59:59", 3600: "1:00:00", 45296: "12:34:56"} {
		if got := playbackTime(seconds * 10_000_000); got != want {
			t.Fatalf("time %q, want %q", got, want)
		}
	}
	m := mediaPlayer{level: 75}
	m.adjustVolume(false, 42)
	m.adjustVolume(true, 0)
	if !m.muted || m.level != 42 {
		t.Fatal("mute lost volume")
	}
	m.close()
	if !m.muted || m.level != 42 || m.duration != 0 {
		t.Fatal("track change")
	}
	m.adjustVolume(true, 0)
	if m.muted || m.level != 42 {
		t.Fatal("unmute")
	}
	m.adjustVolume(false, -10)
	if m.level != 0 {
		t.Fatal("negative volume")
	}
	m.adjustVolume(true, 0)
	if m.level <= 0 || m.muted {
		t.Fatal("silent after unmuting zero volume")
	}
	m.adjustVolume(false, 120)
	if m.level != 100 {
		t.Fatal("volume overflow")
	}
	if m.seek(2000) == nil {
		t.Fatal("seek without media")
	}
	m.startingUntil = time.Now().Add(time.Second)
	if !m.updatePlaying() {
		t.Fatal("startup state")
	}
	m.pauseOnStart = true
	if m.updatePlaying() {
		t.Fatal("pause during startup")
	}
}
