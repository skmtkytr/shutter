package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testUUID = "12345678-1234-1234-1234-123456789ABC"

func cacheFixture(t *testing.T) (*app, string, string, func(bool, int, int)) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	card := filepath.Join(dir, "card")
	share := filepath.Join(dir, "share")
	src := filepath.Join(card, "DCIM/100/A.JPG")
	put(t, src, "photo")
	if err = os.Mkdir(share, 0700); err != nil {
		t.Fatal(err)
	}
	c, err := parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	c.NAS.Mountpoint = share
	c.Behavior.Notify = false
	c.Behavior.Eject = false
	hashes, exifs, targets := 0, 0, 0
	a := app{dir: dir, cfg: c, card: func() (volume, error) { return volume{card, "disk4"}, nil },
		uuid:    func(string) string { return testUUID },
		inspect: func(*os.File) error { return nil },
		hashFile: func(f *os.File) (string, error) {
			if strings.HasPrefix(f.Name(), card+"/") {
				hashes++
			} else {
				targets++
			}
			return digest(f)
		},
		exif: func(string) ([]byte, error) {
			exifs++
			return []byte(`[{"Model":"ILCE-7CM2","CreateDate":"2027:01:02 15:00:00+09:00"}]`), nil
		}}
	run := func(dry bool, wantHashes, wantExif int) {
		t.Helper()
		if err := a.run(dry); err != nil {
			t.Fatal(err)
		}
		if hashes != wantHashes || exifs != wantExif {
			t.Fatalf("hashes=%d exif=%d, want %d %d", hashes, exifs, wantHashes, wantExif)
		}
		if wantHashes == 0 && targets != 0 {
			t.Fatalf("unexpected destination hashes: %d", targets)
		}
		hashes, exifs, targets = 0, 0, 0
	}
	return &a, src, filepath.Join(share, "photos/20270102/A.JPG"), run
}

func TestIncremental(t *testing.T) {
	a, src, dst, run := cacheFixture(t)
	run(false, 1, 1)
	run(false, 0, 0)
	if p := readProgress(a.dir); p.Done != 1 || p.Total != 1 || p.Copied != 0 || p.Cached != 1 {
		t.Fatal(p)
	}
	run(true, 0, 1)
	run(false, 0, 0)
	if err := os.Remove(dst); err != nil {
		t.Fatal(err)
	}
	run(false, 1, 1)
	put(t, dst, "modified")
	run(false, 1, 1)
	run(false, 0, 0)
	suffix := fmt.Sprintf("A-%x.JPG", sha256.Sum256([]byte("photo")))
	if err := os.Remove(filepath.Join(filepath.Dir(dst), suffix)); err != nil {
		t.Fatal(err)
	}
	run(false, 1, 1)
	put(t, src, "new photo")
	run(false, 1, 1)
	run(false, 0, 0)
	put(t, filepath.Join(a.dir, "verified-"+testUUID+".json"), "{")
	run(false, 1, 1)
	run(false, 0, 0)
}

func TestCachedLegacyAndSidecar(t *testing.T) {
	a, _, _, run := cacheFixture(t)
	put(t, filepath.Join(a.cfg.NAS.Mountpoint, "photos/100/A.JPG"), "photo")
	v, _ := a.card()
	clip := filepath.Join(v.path, "PRIVATE/M4ROOT/CLIP/C")
	put(t, clip+".MP4", "video")
	run(false, 2, 2)
	run(false, 0, 0)
	put(t, clip+"M01.XML", `<NonRealTimeMeta><CreationDate value="2026-12-31T23:59:00-08:00"/></NonRealTimeMeta>`)
	run(false, 1, 1)
	run(false, 0, 0)
	if err := os.Remove(filepath.Join(a.cfg.NAS.Mountpoint, "photos/100/A.JPG")); err != nil {
		t.Fatal(err)
	}
	run(false, 1, 1)
}

func TestCacheScope(t *testing.T) {
	a, _, _, run := cacheFixture(t)
	a.cfg.Behavior.Verify = false
	run(false, 1, 1)
	run(false, 1, 1) // unverified publication must be read back
	run(false, 0, 0)
	a.fullVerify = true
	run(false, 1, 1)
	a.fullVerify = false
	run(false, 0, 0)
	a.cfg.Import.Layout = "2006-01-02"
	run(false, 1, 1)
	for _, id := range []string{"", "invalid", "00000000-0000-0000-0000-000000000000", "11111111-1234-1234-1234-123456789ABC"} {
		a.uuid = func(string) string { return id }
		run(false, 1, 1)
	}
}

func TestCacheSafety(t *testing.T) {
	a, src, dst, run := cacheFixture(t)
	run(false, 1, 1)
	a.inspect = func(*os.File) error { return errOffline }
	a.connect = func() error { return errOffline }
	if err := a.run(false); err == nil {
		t.Fatal("wrong share accepted")
	}
	a.inspect = func(*os.File) error { return nil }
	pending := a.pendingTime(item{src: src, rel: "photos/20270102/A.JPG"}, fmt.Sprintf("%x", sha256.Sum256([]byte("photo"))))
	put(t, pending, "wrong inode")
	if err := a.run(false); err == nil {
		t.Fatal("pending timestamp ignored")
	}
	if err := os.Remove(pending); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Dir(dst), filepath.Dir(dst)+"old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("20270102old", filepath.Dir(dst)); err != nil {
		t.Fatal(err)
	}
	if err := a.run(false); err == nil {
		t.Fatal("symlink accepted")
	}
}

func TestWarmCard(t *testing.T) {
	a, src, dst, run := cacheFixture(t)
	const count = 1587
	for i := 1; i < count; i++ {
		name := fmt.Sprintf("%04d.JPG", i)
		put(t, filepath.Join(filepath.Dir(src), name), "photo")
		put(t, filepath.Join(filepath.Dir(dst), name), "photo")
	}
	run(false, count, count)
	inspections := 0
	a.inspect = func(*os.File) error { inspections++; return nil }
	run(false, 0, 0)
	p := readProgress(a.dir)
	if p.Cached != count || p.Total != count || p.Done != count || p.Copied != 0 || inspections > 4 {
		t.Fatal(p, inspections)
	}
}

func TestDryRunLeavesCacheAlone(t *testing.T) {
	a, _, _, run := cacheFixture(t)
	run(false, 1, 1)
	path := filepath.Join(a.dir, "verified-"+testUUID+".json")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	a.inspect = func(*os.File) error { t.Fatal("dry run inspected share"); return nil }
	a.uuid = func(string) string { t.Fatal("dry run queried UUID"); return "" }
	run(true, 0, 1)
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) || metadata(before) != metadata(after) {
		t.Fatal("dry run modified cache", err)
	}
}

func TestReplacedWithSameSizeAndTime(t *testing.T) {
	_, src, dst, run := cacheFixture(t)
	run(false, 1, 1)
	for _, path := range []string{dst, src} {
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		put(t, path+".replacement", "other")
		if err = os.Chtimes(path+".replacement", st.ModTime(), st.ModTime()); err != nil {
			t.Fatal(err)
		}
		if err = os.Rename(path+".replacement", path); err != nil {
			t.Fatal(err)
		}
		run(false, 1, 1)
	}
}

func TestFullVerifyFailureInvalidatesPriorMatches(t *testing.T) {
	a, _, _, run := cacheFixture(t)
	run(false, 1, 1)
	run(false, 0, 0)
	a.fullVerify = true
	exif := a.exif
	a.exif = func(string) ([]byte, error) { return nil, os.ErrPermission }
	if err := a.run(false); err == nil {
		t.Fatal("expected metadata error")
	}
	a.exif = exif
	a.fullVerify = false
	run(false, 1, 1)
	run(false, 0, 0)
}

func TestSMBDelayedMetadata(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "part")
	put(t, p, "data")
	root, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = root.Close() }()
	for _, unstable := range []bool{false, true} {
		setTestTime(t, p, 1600000000)
		reads := 0
		a := app{hashFile: func(f *os.File) (string, error) {
			reads++
			if reads == 1 || unstable {
				setTestTime(t, p, int64(1600000000+reads))
			}
			return digest(f)
		}}
		_, _, err := a.checkedDigest(root, "part")
		if reads != 2 || (err != nil) != unstable {
			t.Fatalf("reads %d unstable %t: %v", reads, unstable, err)
		}
	}
}

func TestPublishedStamp(t *testing.T) {
	old := stamp{Size: 500, Inode: 42, MtimeNS: 100, CtimeNS: 200}
	after := old
	after.CtimeNS = after.MtimeNS
	if got := publishedStamp(old, after); got != after {
		t.Fatal(got)
	}
	for _, changed := range []stamp{
		{Size: 501, Inode: 42, MtimeNS: 100, CtimeNS: 100},
		{Size: 500, Inode: 45, MtimeNS: 100, CtimeNS: 100},
		{Size: 500, Inode: 42, MtimeNS: 101, CtimeNS: 101},
		{Size: 500, Inode: 42, MtimeNS: 100, CtimeNS: 300},
	} {
		if got := publishedStamp(old, changed); got != old {
			t.Fatal("adopted changed file", got)
		}
	}
}
