package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMenuProgress(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	card := filepath.Join(dir, "card")
	share := filepath.Join(dir, "share")
	put(t, filepath.Join(card, "DCIM/A.jpg"), "A")
	put(t, filepath.Join(card, "DCIM/B.jpg"), "B")
	put(t, filepath.Join(share, "photos/20270102/A.jpg"), "A")
	a := app{dir: dir, card: func() (volume, error) { return volume{card, "disk4"}, nil }}
	a.cfg.NAS.Mountpoint = share
	a.cfg.Import.Photos = "photos"
	a.cfg.Import.Layout = "20060102"
	a.cfg.Camera.Models = []string{"Sony"}
	path := filepath.Join(dir, "progress.json")
	dry := true
	checked := 0
	a.exif = func(string) ([]byte, error) {
		if dry {
			if _, e := os.Stat(path); !errors.Is(e, os.ErrNotExist) {
				t.Fatal(e)
			}
		} else {
			p := readProgress(dir)
			if p.State != "確認中" || p.Done != checked || p.Total != 2 {
				t.Fatal(p)
			}
			checked++
		}
		return []byte(`[{"Model":"Sony","CreateDate":"2027:01:02 12:00:00"}]`), nil
	}
	if err = a.run(true); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	dry = false
	partial := false
	a.inspect = func(*os.File) error {
		p := readProgress(dir)
		if p.State != "転送中" || p.Total != 2 {
			t.Fatal(p)
		}
		if p.Done == 1 && p.Copied == 0 {
			partial = true
		}
		return nil
	}
	if err = a.run(false); err != nil {
		t.Fatal(err)
	}
	p := readProgress(dir)
	if !partial || p.State != "完了" || p.Done != 2 || p.Copied != 1 || !strings.Contains(lastHistory(dir), "新規 1 件") {
		t.Fatal(p, lastHistory(dir))
	}
	a.card = func() (volume, error) { return volume{}, errNoCard }
	if err = a.run(false); err != nil || readProgress(dir) != p {
		t.Fatal(err, readProgress(dir))
	}
	a.card = func() (volume, error) { return volume{}, errors.New("bad card") }
	if err = a.run(false); err == nil {
		t.Fatal("expected error")
	}
	if p = readProgress(dir); p.State != "保留" || !strings.Contains(p.Reason, "bad card") {
		t.Fatal(p)
	}
}

func TestMenuLockedAndIdle(t *testing.T) {
	dir := t.TempDir()
	a := app{dir: dir, card: func() (volume, error) { return volume{}, errNoCard }}
	if readProgress(dir).State != "待機中" || !errors.Is(a.importCard(false), errNoCard) {
		t.Fatal("initial idle")
	}
	p := progress{PID: os.Getpid(), State: "転送中", Total: 2, Done: 1}
	if err := p.write(dir); err != nil {
		t.Fatal(err)
	}
	l, err := lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	if err = a.importCard(false); err == nil || readProgress(dir) != p {
		t.Fatal(err)
	}
}

func TestMenuFolder(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := app{inspect: func(*os.File) error { return nil }}
	a.cfg.NAS.Mountpoint = dir
	a.cfg.Import.Photos = "my photos"
	a.cfg.Import.Videos = "video"
	put(t, filepath.Join(dir, "my photos", "a"), "x")
	if p, e := a.menuFolder(false); e != nil || p != filepath.Join(dir, "my photos") {
		t.Fatal(p, e)
	}
	if err = os.Symlink("my photos", filepath.Join(dir, "video")); err != nil {
		t.Fatal(err)
	}
	if _, err = a.menuFolder(true); err == nil {
		t.Fatal("symlink")
	}
	a.inspect = func(*os.File) error { return errOffline }
	if _, err = a.menuFolder(false); !errors.Is(err, errOffline) {
		t.Fatal(err)
	}
}

func TestMenuHistory(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "history.log"), strings.Repeat("2027-01-01T00:00:00Z total=1 copied=1\n", 40)+"2027-01-02T00:00:00Z total=9 copied=4\n2027-01")
	if !strings.Contains(lastHistory(dir), "対象 9 件・新規 4 件") {
		t.Fatal(lastHistory(dir))
	}
}

func TestInterruptedProgress(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "progress.json"), `{"State":"転送中","PID":2147483647,"Done":1,"Total":2}`)
	if p := readProgress(dir); p.State != "保留" || p.Reason == "" || p.Done != 1 {
		t.Fatal(p)
	}
}

func TestProgressReplacement(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "progress.json")
	put(t, path, "old")
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	p := progress{State: "完了"}
	if err = p.write(dir); err != nil {
		t.Fatal(err)
	}
	var b [3]byte
	if _, err = f.Read(b[:]); err != nil || string(b[:]) != "old" || readProgress(dir) != p {
		t.Fatal(err)
	}
}

func TestMenuInterruptedWhilePIDLives(t *testing.T) {
	dir := t.TempDir()
	p := progress{State: "転送中", PID: os.Getpid(), Done: 4, Total: 8}
	if err := p.write(dir); err != nil {
		t.Fatal(err)
	}
	if readProgress(dir).State != "保留" {
		t.Fatal("stale PID")
	}
}
