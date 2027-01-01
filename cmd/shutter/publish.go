//go:build !darwin || !cgo

package main

import "os"

func publish(dir *os.Root, tmp, name string) error { return dir.Link(tmp, name) }
