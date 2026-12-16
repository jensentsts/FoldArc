package main

import (
	"context"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// Only retry the final, same-volume rename of a staged output. The caller
// must validate the destination again on each attempt. Never retry a job,
// a write, a delete, or a partially applied group of operations.
func publishStaged(ctx context.Context, attempt func() error) error {
	return retryRename(ctx, 8*time.Millisecond, 128*time.Millisecond, attempt)
}

// Settings commits are synchronous (including permission changes). Keep
// the retry window short and stop if a different window saves meanwhile.
func publishSettings(from, to string) error {
	original, statErr := os.Lstat(to)
	seen := statErr == nil && os.SameFile(original, original)
	first := true
	return retryRename(context.Background(), 2*time.Millisecond, 16*time.Millisecond, func() error {
		if !first {
			now, err := os.Lstat(to)
			if !(seen && err == nil && sameVersion(original, now) || os.IsNotExist(statErr) && os.IsNotExist(err)) {
				return errors.New("设置文件已被其他窗口修改，请重试")
			}
		}
		first = false
		return os.Rename(from, to)
	})
}

func retryRename(ctx context.Context, delay, limit time.Duration, attempt func() error) error {
	for ; ; delay *= 2 {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := attempt()
		if err == nil || delay > limit ||
			!(errors.Is(err, windows.ERROR_SHARING_VIOLATION) ||
				errors.Is(err, windows.ERROR_LOCK_VIOLATION) ||
				errors.Is(err, windows.ERROR_ACCESS_DENIED)) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

func publishShelfItem(ctx context.Context, from, to string) error {
	return publishStaged(ctx, func() error {
		if err := renameExclusive(from, to); err != nil {
			return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
		}
		return nil
	})
}
