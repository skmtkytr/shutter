//go:build cgo

package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestBirthtime(t *testing.T) {
	p := t.TempDir()
	r, err := os.OpenRoot(p)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	src := filepath.Join(p, "source")
	put(t, src, "photo")
	setTestTime(t, src, 1500000000)
	want := setTestTime(t, src, 1600000000)
	st, err := r.Stat("source")
	if err != nil {
		t.Fatal(err)
	}
	birth := st.Sys().(*syscall.Stat_t).Birthtimespec
	if birth.Sec <= 0 || !time.Unix(birth.Sec, birth.Nsec).Before(want) {
		t.Skip("fixture requires a filesystem that backdates birthtime")
	}
	a := app{inspect: func(*os.File) error { return nil }}
	it := item{src: src, rel: "photos/day/A.JPG", info: st}
	if added, err := a.save(r, it); err != nil || !added {
		t.Fatal(added, err)
	}
	put(t, filepath.Join(p, "part"), "photo")
	if err := (app{}).exclusiveCopy(r, "part", "copy", fmt.Sprintf("%x", sha256.Sum256([]byte("photo"))), st); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{it.rel, "copy"} {
		got, err := r.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if b := got.Sys().(*syscall.Stat_t).Birthtimespec; b != birth {
			t.Errorf("%s birthtime = %v, want %v", name, b, birth)
		}
		checkTime(t, filepath.Join(p, name), want)
	}
}
