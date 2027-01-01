package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

type remounted struct {
	os.FileInfo
	stat syscall.Stat_t
}

func (f remounted) Sys() any { return &f.stat }
func TestFATRemount(t *testing.T) {
	p := filepath.Join(t.TempDir(), "A.JPG")
	put(t, p, "data")
	before, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	after := remounted{before, *before.Sys().(*syscall.Stat_t)}
	after.stat.Ino++
	after.stat.Ctimespec.Sec++
	a := app{fat: true}
	if a.sourceStamp(before) != a.sourceStamp(after) {
		t.Fatal("remount invalidated record")
	}
	after.stat.Birthtimespec.Sec++
	if a.sourceStamp(before) == a.sourceStamp(after) {
		t.Fatal("different creation time accepted")
	}
}
