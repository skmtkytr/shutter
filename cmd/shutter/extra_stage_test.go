package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMenuEjectOnlyOnSuccess(t *testing.T) {
	a, _, _ := stageFixture(t)
	a.cfg.Behavior.Eject = true
	fail := true
	a.eject = func(string) error {
		if fail {
			return errors.New("busy")
		}
		return nil
	}
	if e := a.run(false); e == nil {
		t.Fatal("missing eject error")
	}
	if p := readProgress(a.dir); p.Ejected || p.State != "保留" {
		t.Fatal(p)
	}
	fail = false
	if e := a.run(false); e != nil {
		t.Fatal(e)
	}
	if p := readProgress(a.dir); !p.Local || !p.Ejected || p.Copied != 0 {
		t.Fatal(p)
	}
}

func TestStagingFailureDoesNotFillDisk(t *testing.T) {
	a, _, _ := stageFixture(t)
	a.hashFile = func(*os.File) (string, error) { return "", errors.New("verification failed") }
	for range 2 {
		if err := a.run(false); err == nil {
			t.Fatal("expected verification failure")
		}
		files, e := os.ReadDir(filepath.Join(a.stageDir, "staging"))
		if e != nil || len(files) != 0 {
			t.Fatalf("uncommitted files remain: %d %v", len(files), e)
		}
	}
}

func TestStageNoUUIDMustNotTrustMountPath(t *testing.T) {
	a, src, _ := stageFixture(t)
	a.uuid = nil
	if e := a.run(false); e != nil {
		t.Fatal(e)
	}
	old, _ := os.Stat(src)
	put(t, src, "other")
	if e := os.Chtimes(src, old.ModTime(), old.ModTime()); e != nil {
		t.Fatal(e)
	}
	a.fat = true
	if e := a.run(false); e != nil {
		t.Fatal(e)
	}
	jobs, e := a.queue()
	if e != nil || len(jobs) != 2 {
		t.Fatal("lost new media", e)
	}
}

func TestNoRepeatedOfflineAlerts(t *testing.T) {
	a, _, _ := stageFixture(t)
	a.cfg.Behavior.Notify = true
	a.notify = func(string) {}
	if err := a.run(false); err != nil {
		t.Fatal(err)
	}
	a.inspect = func(*os.File) error { return errOffline }
	a.connect = func() error { return errOffline }
	attempts := 0
	a.notify = func(string) { attempts++ }
	for range 3 {
		if err := a.upload(); err == nil {
			t.Fatal("offline")
		}
	}
	if attempts != 1 {
		t.Fatal("notifications", attempts)
	}
}

func TestPendingSurvivesDisablingStage(t *testing.T) {
	a, _, dst := stageFixture(t)
	if err := a.run(false); err != nil {
		t.Fatal(err)
	}
	a.cfg.Behavior.Stage = false
	if err := a.upload(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatal(err)
	}
}

func TestFinderQueueMetadata(t *testing.T) {
	a, _, dst := stageFixture(t)
	if err := a.run(false); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(a.stageDir, "queue", ".DS_Store"), "metadata")
	if err := a.upload(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatal(err)
	}
	if hasQueuedMedia(a.stageDir) {
		t.Fatal("phantom work")
	}
}

func TestUploadReusesCompletePart(t *testing.T) {
	a, _, dst := stageFixture(t)
	if err := a.run(false); err != nil {
		t.Fatal(err)
	}
	q := queuedOne(t, a)
	tmp := filepath.Join(filepath.Dir(dst), partName(filepath.Base(dst), q.Hash))
	put(t, tmp, "photo")
	partial, err := os.Lstat(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.upload(); err != nil {
		t.Fatal(err)
	}
	final, err := os.Lstat(dst)
	if err != nil || !os.SameFile(partial, final) {
		t.Fatal("rewrote full verified part", err)
	}
}

func TestUploadRejectsInvalidPart(t *testing.T) {
	a, _, dst := stageFixture(t)
	if err := a.run(false); err != nil {
		t.Fatal(err)
	}
	q := queuedOne(t, a)
	tmp := filepath.Join(filepath.Dir(dst), partName(filepath.Base(dst), q.Hash))
	put(t, tmp, "other")
	if err := a.upload(); err == nil {
		t.Fatal("accepted bad part")
	}
	if _, err := os.Stat(tmp); err != nil {
		t.Fatal("deleted other data")
	}
	if queuedOne(t, a) != q {
		t.Fatal("lost queue")
	}
}

func TestStageReusesSlowMountedCache(t *testing.T) {
	a, _, _, run := cacheFixture(t)
	run(false, 1, 1)
	a.cfg.Behavior.Stage = true
	a.stageDir = filepath.Join(a.dir, "support")
	inspected := 0
	a.inspect = func(*os.File) error {
		inspected++
		if inspected == 2 {
			time.Sleep(2100 * time.Millisecond)
		}
		return nil
	}
	run(false, 0, 0)
}

func TestQueuedBehaviorChanges(t *testing.T) {
	a, _, dst := stageFixture(t)
	if err := a.run(false); err != nil {
		t.Fatal(err)
	}
	a.cfg.Behavior.Notify = true
	a.cfg.Behavior.Eject = true
	a.cfg.Behavior.Verify = false
	a.notify = func(string) {}
	ejected := false
	a.eject = func(string) error { ejected = true; return nil }
	if err := a.run(false); err != nil || !ejected {
		t.Fatal(err, ejected)
	}
	if p := readProgress(a.dir); p.Copied != 0 || !p.Ejected {
		t.Fatal(p)
	}
	if err := a.upload(); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(dst); err != nil || string(data) != "photo" {
		t.Fatal(err)
	}
}
