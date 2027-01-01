//go:build !darwin || !cgo

package main

import "os"

func folderStamps(dir *os.Root) map[string]stamp { return nil }
