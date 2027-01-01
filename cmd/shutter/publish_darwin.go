//go:build cgo

package main

/*
#include <stdio.h>
#include <stdlib.h>
*/
import "C"
import (
	"os"
	"unsafe"
)

func publish(dir *os.Root, tmp, name string) error {
	f, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	old, newName := C.CString(tmp), C.CString(name)
	defer C.free(unsafe.Pointer(old))
	defer C.free(unsafe.Pointer(newName))
	fd := C.int(f.Fd())
	if n, e := C.renameatx_np(fd, old, fd, newName, C.RENAME_EXCL); n != 0 {
		return e
	}
	return nil
}
