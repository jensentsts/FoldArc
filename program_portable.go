//go:build !windows || portable

package main

func archiveProgram(string) bool  { return false }
func (a *app) confirmProgram(int) {}
