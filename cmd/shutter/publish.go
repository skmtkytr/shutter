//go:build !darwin || !cgo

package main

import (
	"errors"
	"os"
)

func publish(dir *os.Root, tmp, name string) error {
	created, err := dir.Lstat(tmp)
	if err != nil {
		return err
	}
	if err := dir.Link(tmp, name); err != nil {
		return err
	}
	// Drop our staging link before checking the final link count.
	current, err := dir.Lstat(tmp)
	if err != nil {
		return err
	}
	if !os.SameFile(created, current) {
		return errors.New("partial file replaced")
	}
	return dir.Remove(tmp)
}

func setFileTimes(f *os.File, source os.FileInfo) error {
	return setMtime(f, source.ModTime())
}
