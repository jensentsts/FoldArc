package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// A shelf item is a payload plus its indexed receipt. Rename under the same
// lock used by capture, quota eviction and deletion. The directory move keeps
// every raw format intact without copying the contents into memory.
func (s shelfStore) rename(expected *shelfRecord, name string) error {
	if expected == nil || !validLeaf(expected.Name) || !validLeaf(name) {
		return errRenameStale
	}
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	list, err := s.index()
	if err != nil {
		return err
	}
	var current *shelfRecord
	for _, r := range list {
		if r.Name == expected.Name && r.Created.Equal(expected.Created) && r.Key == expected.Key {
			current = r
			break
		}
	}
	if current == nil {
		return errRenameStale
	}
	if name == current.Name {
		return nil
	}
	if current.Ref != nil && !current.Ref.Directory && !strings.EqualFold(filepath.Ext(name), filepath.Ext(current.Name)) {
		return errors.New("引用需保留原扩展名")
	}
	if !strings.EqualFold(current.Name, name) && s.hasName(list, name) {
		return errNameTaken
	}
	if current.Key != "" && !strings.EqualFold(filepath.Ext(name), filepath.Ext(current.Name)) {
		return errors.New("剪切板快照需保留原扩展名")
	}
	oldDir := filepath.Join(s.base, "records", receipt(current.Name))
	newDir := filepath.Join(s.base, "records", receipt(name))
	if _, err := os.Lstat(newDir); !os.IsNotExist(err) {
		return errNameTaken
	}
	from, to := filepath.Join(s.files, current.Name), filepath.Join(s.files, name)
	info, err := os.Lstat(from)
	if current.Ref == nil && (err != nil || (!info.IsDir() && !info.Mode().IsRegular())) {
		return errRenameStale
	}
	next := *current
	next.Name, next.Named = name, true
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if len(data) > 32768 {
		return errShelfFull
	}
	// Reserve the new metadata before touching the visible file. If the disk is
	// full or the name is taken, the existing receipt is still valid.
	tmp, err := os.CreateTemp(oldDir, ".rename-")
	if err != nil {
		return err
	}
	meta := tmp.Name()
	defer func() { _ = os.Remove(meta) }()
	_, err = tmp.Write(data)
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	movePayload := func(from, to string) error {
		if current.Ref != nil {
			return nil
		}
		return moveLeaf(from, to)
	}
	if err = movePayload(from, to); err != nil {
		return err
	}
	if err = moveLeaf(oldDir, newDir); err != nil {
		return errors.Join(err, movePayload(to, from))
	}
	meta = filepath.Join(newDir, filepath.Base(meta))
	if err = os.Rename(meta, filepath.Join(newDir, "entry.json")); err != nil {
		back := moveLeaf(newDir, oldDir)
		if back == nil {
			meta = filepath.Join(oldDir, filepath.Base(meta))
		}
		return fmt.Errorf("无法更新记录 · %w", errors.Join(err, back, movePayload(to, from)))
	}
	return nil
}
