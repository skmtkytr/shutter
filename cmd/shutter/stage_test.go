package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func stageFixture(t *testing.T) (*app, string, string) {
	t.Helper()
	a, src, dst, _ := cacheFixture(t)
	a.cfg.Behavior.Stage = true
	a.stageDir = filepath.Join(a.dir, "support")
	a.freeBytes = func(string) (int64, error) { return 20 << 30, nil }
	a.connect = func() error { t.Fatal("unexpected connection"); return errOffline }
	return a, src, dst
}

func TestStageRestart(t *testing.T) {
	a, src, dst := stageFixture(t)
	v, _ := a.card()
	clip := filepath.Join(v.path, "PRIVATE/M4ROOT/CLIP/C.MP4")
	put(t, clip, "video")
	put(t, filepath.Join(filepath.Dir(clip), "CM01.XML"), `<NonRealTimeMeta><CreationDate value="2026-12-31T23:59:00-08:00"/></NonRealTimeMeta>`)
	fileTime := setTestTime(t, src, 1600000000)
	folderTime := setTestTime(t, filepath.Dir(src), 1600000010)
	a.inspect = func(*os.File) error { return errOffline }
	a.cfg.Behavior.Eject = true
	ejects := 0
	a.eject = func(string) error { ejects++; return nil }
	if err := a.run(false); err != nil {
		t.Fatal(err)
	}
	a.exif = func(string) ([]byte, error) { t.Fatal("rescanned"); return nil, nil }
	if err := a.run(false); err != nil {
		t.Fatal(err)
	}
	if p := readProgress(a.dir); p.State != "SD取込済み" || p.Copied != 0 || ejects != 2 {
		t.Fatal(p, ejects)
	}
	if err := os.Rename(v.path, v.path+"-removed"); err != nil {
		t.Fatal(err)
	}
	worker := app{cfg: a.cfg, dir: a.dir, stageDir: a.stageDir, inspect: func(*os.File) error { return nil }}
	if err := worker.upload(); err != nil {
		t.Fatal(err)
	}
	if p := readUpload(a.dir, a.stageDir); p.Done != 2 || p.Copied != 2 || p.CompletedBytes != 10 {
		t.Fatal(p)
	}
	checkTime(t, dst, fileTime)
	checkTime(t, filepath.Dir(dst), folderTime)
	data, err := os.ReadFile(filepath.Join(a.cfg.NAS.Mountpoint, "videos/20261231/C.MP4"))
	if err != nil || string(data) != "video" {
		t.Fatal(err, string(data))
	}
	worker.inspect = func(*os.File) error { t.Fatal("empty queue touched NAS"); return nil }
	if err := worker.upload(); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(v.path+"-removed", v.path); err != nil {
		t.Fatal(err)
	}
	a.inspect = func(*os.File) error { return nil }
	if err := a.run(false); err != nil {
		t.Fatal(err)
	}
	if p := readProgress(a.dir); p.Cached != 2 {
		t.Fatal(p)
	}
}

func TestStageReserve(t *testing.T) {
	a, _, dst := stageFixture(t)
	a.freeBytes = func(string) (int64, error) { return (10 << 30) + 4, nil }
	a.cfg.Behavior.Eject = true
	ejected := false
	a.eject = func(string) error { ejected = true; return nil }
	a.inspect = func(*os.File) error { return errOffline }
	a.connect = func() error { return errOffline }
	if err := a.run(false); !errors.Is(err, errOffline) || ejected {
		t.Fatal(err, ejected)
	}
	a.inspect = func(*os.File) error { return nil }
	if err := a.run(false); err != nil || !ejected {
		t.Fatal(err, ejected)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatal(err)
	}
}

func TestStageConfig(t *testing.T) {
	c, err := parse([]byte(sample + "stage=true\n"))
	if err != nil || !c.Behavior.Stage {
		t.Fatal(c, err)
	}
	a, _, _, run := cacheFixture(t)
	run(false, 1, 1)
	a.stageDir = filepath.Join(a.dir, "support")
	a.cfg.Behavior.Stage = true
	run(false, 0, 0)
}

func queuedOne(t *testing.T, a *app) queuedFile {
	t.Helper()
	jobs, err := a.queue()
	if err != nil || len(jobs) != 1 || len(jobs[0].Files) != 1 {
		t.Fatal(jobs, err)
	}
	return jobs[0].Files[0]
}

func TestUploadRetry(t *testing.T) {
	a, src, dst := stageFixture(t)
	want := setTestTime(t, filepath.Dir(src), 1600000000)
	a.cfg.Behavior.Verify = false
	if err := a.run(false); err != nil {
		t.Fatal(err)
	}
	q := queuedOne(t, a)
	a.inspect = func(*os.File) error { return errOffline }
	a.connect = func() error { return errOffline }
	if err := a.upload(); !errors.Is(err, errOffline) {
		t.Fatal(err)
	}
	a.inspect = func(*os.File) error { return nil }
	a.setTimes = func(f *os.File, st os.FileInfo) error {
		if st.IsDir() {
			return errors.New("timestamp interrupted")
		}
		return setFileTimes(f, st)
	}
	if err := a.upload(); err == nil {
		t.Fatal("accepted incomplete timestamps")
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatal(err)
	}
	if queuedOne(t, a) != q || lastHistory(a.dir) != "履歴なし" {
		t.Fatal("committed failed upload")
	}
	a.setTimes = nil
	if err := a.upload(); err != nil {
		t.Fatal(err)
	}
	checkTime(t, filepath.Dir(dst), want)
	if _, err := os.Stat(q.data); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if p := readUpload(a.dir, a.stageDir); p.State != "完了" || p.Copied != 0 {
		t.Fatal(p)
	}
}

func TestUploadFinalVerification(t *testing.T) {
	a, _, dst := stageFixture(t)
	if err := a.run(false); err != nil {
		t.Fatal(err)
	}
	q := queuedOne(t, a)
	a.setTimes = func(f *os.File, st os.FileInfo) error {
		if st.IsDir() {
			put(t, dst, "wrong")
		}
		return setFileTimes(f, st)
	}
	if err := a.upload(); err == nil {
		t.Fatal("accepted corrupt NAS file")
	}
	if queuedOne(t, a) != q {
		t.Fatal("lost original")
	}
}

func TestStageUnsafeQueue(t *testing.T) {
	for _, tc := range []string{"share", "path", "corrupt", "symlink", "manifest"} {
		t.Run(tc, func(t *testing.T) {
			a, src, dst := stageFixture(t)
			if err := a.run(false); err != nil {
				t.Fatal(err)
			}
			q := queuedOne(t, a)
			switch tc {
			case "share":
				a.cfg.NAS.URL += "2"
			case "path":
				a.cfg.Import.Photos = "elsewhere"
			case "corrupt":
				put(t, q.data, "wrong")
			case "symlink":
				if err := os.Rename(q.data, q.data+".bak"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(src, q.data); err != nil {
					t.Fatal(err)
				}
			case "manifest":
				jobs, _ := a.queue()
				put(t, a.queuePath(jobs[0].ID), "{")
			}
			if err := a.upload(); err == nil {
				t.Fatal("accepted stale queue")
			}
			if _, err := os.Lstat(q.data); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(dst); !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if err := a.run(false); err == nil {
				t.Fatal("ignored stale queue")
			}
		})
	}
}

func TestStageParallelImport(t *testing.T) {
	a, src, _ := stageFixture(t)
	if err := a.run(false); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	worker := *a
	worker.hashFile = func(f *os.File) (string, error) {
		select {
		case <-entered:
		default:
			close(entered)
			<-release
		}
		return digest(f)
	}
	result := make(chan error, 1)
	go func() { result <- worker.upload() }()
	select {
	case <-entered:
	case e := <-result:
		t.Fatal(e)
	}
	put(t, filepath.Join(filepath.Dir(src), "B.JPG"), "next")
	err := a.run(false)
	overlap := a.upload()
	a.fullVerify = true
	direct := a.run(false)
	close(release)
	if e := <-result; e != nil || err != nil || overlap == nil || direct == nil {
		t.Fatal(err, e, overlap, direct)
	}
	if q := queuedOne(t, a); filepath.Base(q.Key) != "B.JPG" {
		t.Fatal(q)
	}
	if err := a.upload(); err != nil {
		t.Fatal(err)
	}
}

func TestStageReadbackAndIdentity(t *testing.T) {
	for _, fault := range []string{"readback", "identity", "mutation", "local replacement"} {
		t.Run(fault, func(t *testing.T) {
			a, src, _ := stageFixture(t)
			a.cfg.Behavior.Eject = true
			a.eject = func(string) error { t.Fatal("unsafe eject"); return nil }
			v, _ := a.card()
			switch fault {
			case "readback":
				a.hashFile = func(*os.File) (string, error) { return "invalid", nil }
			case "identity":
				calls := 0
				a.uuid = func(string) string {
					calls++
					if calls > 1 {
						return ""
					}
					return testUUID
				}
			case "mutation":
				a.exif = func(string) ([]byte, error) {
					put(t, src, "changed")
					return []byte(`[{"Model":"ILCE-7CM2","CreateDate":"2027:01:02 15:00:00+09:00"}]`), nil
				}
			case "local replacement":
				a.card = func() (volume, error) {
					files, _ := os.ReadDir(filepath.Join(a.stageDir, "staging"))
					for _, f := range files {
						put(t, filepath.Join(a.stageDir, "staging", f.Name()), "wrong")
					}
					return v, nil
				}
			}
			if err := a.run(false); err == nil {
				t.Fatal("accepted failed stage")
			}
		})
	}
}

func TestStageDryAndAudit(t *testing.T) {
	a, _, dst := stageFixture(t)
	if err := a.run(true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.stageDir); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	a.fullVerify = true
	if err := a.run(false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatal(err)
	}
	if jobs, err := a.queue(); err != nil || len(jobs) != 0 {
		t.Fatal(jobs, err)
	}
}

func TestUploadChangedDuringBatch(t *testing.T) {
	a, src, dst := stageFixture(t)
	put(t, filepath.Join(filepath.Dir(src), "B.JPG"), "second")
	if err := a.run(false); err != nil {
		t.Fatal(err)
	}
	a.setTimes = func(f *os.File, st os.FileInfo) error {
		if st.Size() == 6 && !st.IsDir() {
			put(t, dst, "wrong")
		}
		return setFileTimes(f, st)
	}
	if err := a.upload(); err == nil {
		t.Fatal("deleted batch after earlier file changed")
	}
	jobs, err := a.queue()
	if err != nil || len(jobs) != 1 {
		t.Fatal(err, jobs)
	}
}

func TestStageWithoutUUID(t *testing.T) {
	a, _, dst := stageFixture(t)
	a.uuid = nil
	if err := a.run(false); err != nil {
		t.Fatal(err)
	}
	a.card = nil
	if err := a.upload(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "photo" {
		t.Fatal(err, string(got))
	}
}

func TestStageDirectorySubstitution(t *testing.T) {
	a, _, _ := stageFixture(t)
	if err := a.run(false); err != nil {
		t.Fatal(err)
	}
	q := queuedOne(t, a)
	old := filepath.Dir(q.data)
	moved := old + "-moved"
	substituted := false
	a.inspect = func(*os.File) error {
		if !substituted {
			substituted = true
			if err := os.Rename(old, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(moved, old); err != nil {
				t.Fatal(err)
			}
		}
		return nil
	}
	if err := a.upload(); err == nil {
		t.Fatal("followed staging directory symlink")
	}
	if _, err := os.Stat(filepath.Join(moved, filepath.Base(q.data))); err != nil {
		t.Fatal(err)
	}
}

func TestStageAnonymousFATCards(t *testing.T) {
	a, src, _ := stageFixture(t)
	a.uuid = nil
	v, _ := a.card()
	stage := func() {
		items, err := media(v.path)
		if err != nil {
			t.Fatal(err)
		}
		a.fat = true
		a.meter = &transferMeter{now: time.Now, emit: func(progress) {}}
		if ok, e := a.stage(v, items, catalog{}, "", nil); !ok || e != nil {
			t.Fatal(ok, e)
		}
	}
	setTestTime(t, src, 1600000000)
	stage()
	put(t, src, "other")
	setTestTime(t, src, 1600000000)
	stage()
	jobs, err := a.queue()
	if err != nil || len(jobs) != 2 {
		t.Fatal("different card with same stamps skipped", err, len(jobs))
	}
}
