package main

import (
	"path/filepath"
	"testing"
)

func TestUploadProgressSeparate(t *testing.T) {
	d := t.TempDir()
	queue := filepath.Join(d, "queue")
	sd := progress{State: "SD取込済み", Total: 3, Done: 3}
	if err := sd.write(d); err != nil {
		t.Fatal(err)
	}
	up := progress{State: "転送中", Total: 3, Done: 1}
	if err := up.writeUpload(d); err != nil {
		t.Fatal(err)
	}
	if readProgress(d) != sd {
		t.Fatal("overwrote SD progress")
	}
	if got := readUpload(d, queue); got.State != "保留" {
		t.Fatal(got)
	}
	l, err := lock(d)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	if got := readUpload(d, d); got != up {
		t.Fatal(got)
	}
}
