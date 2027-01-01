//go:build !darwin || !cgo

package main

import "errors"

func menu(string) error {
	return errors.New("shutter menu には macOS と cgo が必要です")
}
