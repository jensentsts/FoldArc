package main

import "golang.org/x/sys/unix"

// Reclaimable file pages make a raw free-page count misleading. Prefer
// the kernel pressure signal when available. Leave budgets unchanged on
// systems that do not export it.
func systemPressure(previous cachePressure) cachePressure {
	level, err := unix.SysctlUint32("kern.memorystatus_vm_pressure_level")
	if err != nil {
		return previous
	}
	switch level {
	case 1:
		return normalMemory
	case 2:
		return lowMemory
	case 4:
		return criticalMemory
	}
	return previous
}
