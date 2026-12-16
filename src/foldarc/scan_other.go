//go:build !windows && !linux && !darwin

package main

import (
	"context"
	"os"
)

func scanDirectory(ctx context.Context, f *os.File, b *book) error {
	return scanStandard(ctx, f, b)
}
