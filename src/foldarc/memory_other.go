//go:build !windows && !linux && !darwin

package main

func systemPressure(previous cachePressure) cachePressure { return previous }
