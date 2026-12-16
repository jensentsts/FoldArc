//go:build !windows

package main

import (
	"context"
	"os"
)

func publishShelfItem(ctx context.Context, from, to string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(from, to)
}

func publishStaged(ctx context.Context, attempt func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return attempt()
}

func publishSettings(from, to string) error { return os.Rename(from, to) }
