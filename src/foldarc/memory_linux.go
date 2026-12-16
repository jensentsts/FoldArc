package main

import (
	"bytes"
	"os"
	"strconv"
	"strings"
)

func memBytes(buf []byte, label string) (uint64, bool) {
	_, raw, ok := bytes.Cut(buf, []byte(label))
	if !ok {
		return 0, false
	}
	line, _, _ := bytes.Cut(raw, []byte{'\n'})
	number, unit, ok := strings.Cut(strings.TrimSpace(string(line)), " ")
	if !ok || strings.TrimSpace(unit) != "kB" {
		return 0, false
	}
	n, err := strconv.ParseUint(number, 10, 54)
	return n << 10, err == nil
}

func systemPressure(previous cachePressure) cachePressure {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return previous
	}
	var b [1024]byte
	n, _ := f.Read(b[:])
	f.Close()
	total, ok := memBytes(b[:n], "MemTotal:")
	free, valid := memBytes(b[:n], "MemAvailable:")
	if !ok || !valid {
		return previous
	}
	p := pressureFor(total, free, previous)
	// Under a unified cgroup mount a sandbox's allowance may be much
	// smaller than physical memory. An absent or "max" limit is normal.
	raw, err := os.ReadFile("/sys/fs/cgroup/memory.max")
	if err == nil {
		if limit, e := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64); e == nil && limit > 0 && limit < total {
			used, readErr := os.ReadFile("/sys/fs/cgroup/memory.current")
			if value, e := strconv.ParseUint(strings.TrimSpace(string(used)), 10, 64); readErr == nil && e == nil {
				p = max(p, pressureFor(limit, limit-min(limit, value), previous))
			}
		}
	}
	return p
}
