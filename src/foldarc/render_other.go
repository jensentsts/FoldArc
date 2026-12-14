//go:build !windows

package main

func hasThumbnail(ext string) bool    { return false }
func renderHelper(args []string) bool { return false }
