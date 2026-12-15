//go:build !windows && !linux && !darwin

package main

import "errors"

func renameExclusive(from, to string) error {
	return errors.ErrUnsupported
}
