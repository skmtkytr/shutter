package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestExclusiveCopy(t *testing.T) {
	p := t.TempDir()
	r, err := os.OpenRoot(p)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	put(t, filepath.Join(p, "source"), "data")
	put(t, filepath.Join(p, "old"), "keep")
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte("data")))
	if err = exclusiveCopy(r, "source", "old", hash); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	if b, e := os.ReadFile(filepath.Join(p, "old")); e != nil || string(b) != "keep" {
		t.Fatal(e)
	}
	if err = exclusiveCopy(r, "source", "new", "wrong"); err == nil {
		t.Fatal("missing integrity check")
	}
	if err = exclusiveCopy(r, "source", "new", hash); err != nil {
		t.Fatal(err)
	}
}
