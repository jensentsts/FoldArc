package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

// No application version in data paths. The -v1 component names the on-disk
// schema, not the release. Keep the existing Windows clipboard directory.
func shelfHome() (string, error) {
	if dir := os.Getenv("FOLDARC_CONFIG_DIR"); dir != "" {
		return dir, nil
	}
	home, err := os.UserConfigDir()
	if runtime.GOOS == "windows" {
		home, err = os.UserCacheDir()
	}
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "FoldArc"), nil
}

// Earlier builds stored the default station below the OS temp directory.
// Only adopt a marked store with a valid layout. One exclusive directory
// rename transfers payloads, timestamps and raw formats together. Never
// overwrite another store or delete the old one on a failed move.
func (p *preferences) adoptLegacyStation() error {
	if p.TempRoot != "" || !p.permitsShelf(stationID, "store.temporary") {
		return nil
	}
	legacy := os.TempDir()
	home, err := shelfHome()
	if err != nil {
		return err
	}
	if os.Getenv("FOLDARC_CONFIG_DIR") != "" && !under(home, legacy) {
		// An isolated profile must never adopt the interactive user's history.
		return nil
	}
	if fileKey(legacy) == fileKey(home) || !managedFolder(filepath.Join(legacy, workFolder)) {
		return nil
	}
	prev := *p
	prev.TempRoot = tempRoot(legacy)
	old, err := prev.store(stationID)
	if err != nil {
		return err
	}
	if _, err = os.Lstat(old.base); os.IsNotExist(err) {
		return nil
	}
	next, err := p.store(stationID)
	if err != nil {
		return err
	}
	if _, e := os.Lstat(next.base); e == nil {
		return nil
	}
	p.stationFallback = prev.TempRoot
	if _, err = old.index(); err != nil {
		return err
	}
	if err = os.MkdirAll(home, 0700); err != nil {
		return err
	}
	if _, err = tempRoot(home).dir(""); err != nil {
		return err
	}
	guard, err := old.lock()
	if err != nil {
		return err
	}
	// Windows refuses to rename a directory with an open child,
	// including our own lock file. A concurrent writer holding it
	// open will also prevent the exclusive move, keeping the fallback.
	if runtime.GOOS == "windows" {
		guard()
	} else {
		defer guard()
	}
	if err = renameExclusive(old.base, next.base); err != nil {
		if _, e := os.Stat(next.base); e != nil || !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	p.stationFallback = ""
	return nil
}
