//go:build !portable

package main

import (
	"time"

	"golang.org/x/sys/windows"
)

// Only the locked window thread receives a short interactive scheduling
// hint. File workers, other apps and the process priority class are untouched.
// Never override explicit priority choices. All calls are on the owner thread.
type inputHint struct {
	until  time.Time
	raised bool
}

var (
	activeWindow   = user.NewProc("GetActiveWindow")
	threadKernel   = windows.NewLazySystemDLL("kernel32.dll")
	threadPriority = threadKernel.NewProc("GetThreadPriority")
	prioritize     = threadKernel.NewProc("SetThreadPriority")
)

const inputGrace = 350 * time.Millisecond

func (h *inputHint) touch(hwnd uintptr) {
	now := time.Now()
	if h.raised {
		h.until = now.Add(inputGrace)
		return
	}
	if now.Before(h.until) {
		return
	}
	// Avoid querying the kernel on every background mouse move.
	h.until = now.Add(100 * time.Millisecond)
	if current, _, _ := activeWindow.Call(); current != hwnd {
		return
	}
	if class, err := windows.GetPriorityClass(windows.CurrentProcess()); err != nil || class != windows.NORMAL_PRIORITY_CLASS {
		return
	}
	thread := uintptr(windows.CurrentThread())
	if priority, _, _ := threadPriority.Call(thread); priority != 0 {
		return
	}
	if ok, _, _ := prioritize.Call(thread, 1); ok != 0 { // THREAD_PRIORITY_ABOVE_NORMAL
		h.raised, h.until = true, now.Add(inputGrace)
	}
}

func (h *inputHint) release() {
	h.until = time.Time{}
	if !h.raised {
		return
	}
	thread := uintptr(windows.CurrentThread())
	if priority, _, _ := threadPriority.Call(thread); priority == 1 {
		if ok, _, _ := prioritize.Call(thread, 0); ok == 0 {
			return // retry on the next idle tick
		}
	}
	h.raised = false
}
