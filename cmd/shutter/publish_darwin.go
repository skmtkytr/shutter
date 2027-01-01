//go:build cgo

package main

/*
#include <stdio.h>
#include <stdlib.h>
#include <sys/attr.h>
#include <unistd.h>

static int setTimeAttr(int fd, attrgroup_t attr, time_t sec, long nsec) {
	struct attrlist list = { .bitmapcount = ATTR_BIT_MAP_COUNT, .commonattr = attr };
	struct timespec ts = { sec, nsec };
	return fsetattrlist(fd, &list, &ts, sizeof(ts), 0);
}
*/
import "C"
import (
	"os"
	"syscall"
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

func setFileTimes(f *os.File, source os.FileInfo) error {
	fd := C.int(f.Fd())
	birth := source.Sys().(*syscall.Stat_t).Birthtimespec
	if birth.Sec > 0 {
		C.setTimeAttr(fd, C.ATTR_CMN_CRTIME, C.time_t(birth.Sec), C.long(birth.Nsec))
	}
	mt := source.ModTime()
	if C.setTimeAttr(fd, C.ATTR_CMN_MODTIME, C.time_t(mt.Unix()), C.long(mt.Nanosecond())) != 0 {
		return setMtime(f, mt)
	}
	return nil
}
