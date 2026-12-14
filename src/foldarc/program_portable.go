//go:build !windows || portable

package main

func localProgram(string) bool             { return false }
func (a *app) launchProgram(string, int64) {}
func archiveProgram(string) bool           { return false }
func (a *app) confirmProgram(int)          {}
