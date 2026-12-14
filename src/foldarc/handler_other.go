//go:build !windows || portable

package main

func previewProvider(*book, entry, string) (string, string) { return "", "" }
