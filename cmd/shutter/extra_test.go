package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExclusiveCopy(t *testing.T) {
	p := t.TempDir()
	r, err := os.OpenRoot(p)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	put(t, filepath.Join(p, "source"), "data")
	want := setTestTime(t, filepath.Join(p, "source"), 1600000000)
	src, err := r.Stat("source")
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(p, "old"), "keep")
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte("data")))
	if err = (app{}).exclusiveCopy(r, "source", "old", hash, src); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	if b, e := os.ReadFile(filepath.Join(p, "old")); e != nil || string(b) != "keep" {
		t.Fatal(e)
	}
	if err = (app{}).exclusiveCopy(r, "source", "new", "wrong", src); err == nil {
		t.Fatal("missing integrity check")
	}
	if err = (app{}).exclusiveCopy(r, "source", "new", hash, src); err != nil {
		t.Fatal(err)
	}
	checkTime(t, filepath.Join(p, "new"), want)
	ignored := app{setTimes: func(*os.File, os.FileInfo) error { return nil }}
	if err := ignored.exclusiveCopy(r, "source", "ignored", hash, src); err == nil || !strings.Contains(err.Error(), "mtime mismatch") {
		t.Fatal(err)
	}
	if _, err := r.Lstat("ignored"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed copy remains", err)
	}
}

func setTestTime(t *testing.T, path string, sec int64) time.Time {
	t.Helper()
	want := time.Unix(sec, 123456000)
	if err := os.Chtimes(path, want, want); err != nil {
		t.Fatal(err)
	}
	return want
}

func checkTime(t *testing.T, path string, want time.Time) {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !st.ModTime().Equal(want) {
		t.Errorf("%s mtime = %v, want %v", path, st.ModTime(), want)
	}
}

func TestSaveTimes(t *testing.T) {
	p := t.TempDir()
	r, err := os.OpenRoot(p)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	src := filepath.Join(p, "source")
	put(t, src, "photo")
	want := setTestTime(t, src, 1600000000)
	st, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	a := app{inspect: func(*os.File) error { return nil }}
	it := item{src: src, rel: "photos/day/A.JPG", info: st}
	old := filepath.Join(p, it.rel)
	put(t, old, "other")
	before := setTestTime(t, old, 1500000000)
	if added, err := a.save(r, it); err != nil || !added {
		t.Fatal(added, err)
	}
	dst := filepath.Join(filepath.Dir(old), fmt.Sprintf("A-%x.JPG", sha256.Sum256([]byte("photo"))))
	checkTime(t, dst, want)
	changed := setTestTime(t, dst, 1700000000)
	if added, err := a.save(r, it); err != nil || added {
		t.Fatal(added, err)
	}
	checkTime(t, dst, changed)
	checkTime(t, old, before)
	checkTime(t, src, want)
}

func TestTimeReadbackFailureHoldsCard(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c, err := parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	card := filepath.Join(dir, "card")
	src := filepath.Join(card, "DCIM/A.JPG")
	put(t, src, "photo")
	setTestTime(t, src, 1600000000)
	c.NAS.Mountpoint = filepath.Join(dir, "share")
	if err := os.Mkdir(c.NAS.Mountpoint, 0700); err != nil {
		t.Fatal(err)
	}
	c.Behavior.Verify = false
	a := app{cfg: c, dir: dir,
		card:    func() (volume, error) { return volume{card, "disk4"}, nil },
		inspect: func(*os.File) error { return nil },
		exif: func(string) ([]byte, error) {
			return []byte(`[{"Model":"ILCE-7CM2","CreateDate":"2027:01:02 15:00:00"}]`), nil
		},
		notify:   func(string) {},
		eject:    func(string) error { t.Fatal("ejected on mtime mismatch"); return nil },
		setTimes: func(*os.File, os.FileInfo) error { return nil },
	}
	if err := a.run(false); err == nil || !strings.Contains(err.Error(), "mtime mismatch") {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(filepath.Join(c.NAS.Mountpoint, "photos/20270102")); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
}

func TestFinishCopyRejectsReplacementAndLinks(t *testing.T) {
	for _, kind := range []string{"replacement", "symlink", "hardlink"} {
		t.Run(kind, func(t *testing.T) {
			p := t.TempDir()
			r, err := os.OpenRoot(p)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			put(t, filepath.Join(p, "new"), "photo")
			src := filepath.Join(p, "src")
			put(t, src, "photo")
			setTestTime(t, src, 1600000000)
			source, err := r.Stat("src")
			if err != nil {
				t.Fatal(err)
			}
			created, err := r.Stat("new")
			if err != nil {
				t.Fatal(err)
			}
			other := filepath.Join(p, "other")
			if kind == "hardlink" {
				err = r.Link("new", "other")
			} else {
				if err = r.Rename("new", "saved"); err != nil {
					t.Fatal(err)
				}
				put(t, other, "photo")
				if kind == "symlink" {
					err = r.Symlink("other", "new")
				} else {
					err = r.Rename("other", "new")
					other = filepath.Join(p, "new")
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			before := setTestTime(t, other, 1500000000)
			if err := (app{}).finishCopy(r, "new", created, source, ""); err == nil {
				t.Fatal("accepted unsafe name")
			}
			checkTime(t, other, before)
			if _, err := r.Lstat("new"); err != nil {
				t.Fatal("unsafe name removed", err)
			}
			if kind == "symlink" {
				if target, err := r.Readlink("new"); err != nil || target != "other" {
					t.Fatal(target, err)
				}
			}
		})
	}
}

func TestDirectoryTimeAfterLastWrite(t *testing.T) {
	d := t.TempDir()
	root, err := os.OpenRoot(d)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	folder := filepath.Join(d, "DCIM", "100MSDCF")
	put(t, filepath.Join(folder, "A.JPG"), "a")
	put(t, filepath.Join(folder, "B.JPG"), "b")
	want := setTestTime(t, folder, 1600000000)
	a := app{inspect: func(*os.File) error { return nil }}
	dest := filepath.Join(d, "photos", "day")
	for _, file := range []string{"A.JPG", "B.JPG", "B.JPG"} {
		src := filepath.Join(folder, file)
		st, e := os.Stat(src)
		if e != nil {
			t.Fatal(e)
		}
		added, e := a.save(root, item{src, filepath.Join("photos", "day", file), st})
		if e != nil {
			t.Fatal(e)
		}
		checkTime(t, dest, want)
		if added && file == "B.JPG" {
			want = setTestTime(t, dest, 1700000000)
		}
	}
}

func TestRetryFolderTime(t *testing.T) {
	d := t.TempDir()
	root, err := os.OpenRoot(d)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	src := filepath.Join(d, "card", "A.JPG")
	put(t, src, "photo")
	want := setTestTime(t, filepath.Dir(src), 1600000000)
	st, _ := os.Stat(src)
	it := item{src, "photos/day/A.JPG", st}
	a := app{dir: d, inspect: func(*os.File) error { return nil }}
	a.setTimes = func(f *os.File, original os.FileInfo) error {
		if original.IsDir() {
			return errors.New("folder offline")
		}
		return setFileTimes(f, original)
	}
	for range 2 {
		if _, err = a.save(root, it); err == nil {
			t.Fatal("missing failure")
		}
	}
	a.setTimes = nil
	if _, err = a.save(root, it); err != nil {
		t.Fatal(err)
	}
	checkTime(t, filepath.Join(d, "photos/day"), want)
}
