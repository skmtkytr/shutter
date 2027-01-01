//go:build darwin && cgo

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestBulkMetadata(t *testing.T) {
	p := t.TempDir()
	for i := range 1600 {
		if e := os.WriteFile(filepath.Join(p, fmt.Sprintf("写真%d.JPG", i)), []byte{1, 2, 3}, 0600); e != nil {
			t.Fatal(e)
		}
	}
	if err := os.Symlink("写真0.JPG", filepath.Join(p, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(p, "写真1.JPG"), filepath.Join(p, "hard")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(p, "folder"), 0700); err != nil {
		t.Fatal(err)
	}
	r, e := os.OpenRoot(p)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = r.Close() }()
	got := folderStamps(r)
	if len(got) != 1599 {
		t.Fatal(len(got))
	}
	for i := range 1600 {
		if i == 1 {
			continue
		}
		name := fmt.Sprintf("写真%d.JPG", i)
		st, e := r.Lstat(name)
		if e != nil || got[name] != metadata(st) {
			t.Fatalf("%s: %v, %v", name, e, got[name])
		}
	}
}
