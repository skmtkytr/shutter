//go:build cgo

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStageBirthTimes(t *testing.T) {
	a, src, dst := stageFixture(t)
	paths := map[string]string{src: dst, filepath.Dir(src): filepath.Dir(dst)}
	for from := range paths {
		setTestTime(t, from, 1500000000)
		setTestTime(t, from, 1600000000)
	}
	if err := a.run(false); err != nil {
		t.Fatal(err)
	}
	if err := a.upload(); err != nil {
		t.Fatal(err)
	}
	for from, to := range paths {
		original, err := os.Stat(from)
		if err != nil {
			t.Fatal(err)
		}
		saved, err := os.Stat(to)
		if err != nil {
			t.Fatal(err)
		}
		if timesOf(original) != timesOf(saved) {
			t.Fatalf("%s timestamps %v, want %v", to, timesOf(saved), timesOf(original))
		}
	}
}
