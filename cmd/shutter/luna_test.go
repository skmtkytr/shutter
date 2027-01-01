package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const lunaName = "Insta360 Luna Ultra"

func TestLunaImport(t *testing.T) {
	a, _, _, run := cacheFixture(t)
	run(false, 1, 1)
	a.cfg.Camera.Models = []string{lunaName, "ILCE-7CM2"}
	run(false, 0, 0)
	v, _ := a.card()
	dir := filepath.Join(v.path, "DCIM/Camera01")
	const stem = "VID_20261231_235959_00_001"
	for _, name := range []string{"A.JPG", "B.jpeg", "C.DNG", stem + ".mp4", stem + ".LRV"} {
		put(t, filepath.Join(dir, name), name)
	}
	a.cfg.Behavior.Eject = true
	ejected := 0
	a.eject = func(string) error { ejected++; return nil }
	calls := 0
	a.exif = func(p string) ([]byte, error) {
		calls++
		if strings.HasSuffix(p, ".mp4") {
			return []byte(`[{"Model":"Insta360 Luna Ultra","CreateDate":"2026:12:31 14:59:59"}]`), nil
		}
		if filepath.Dir(p) == dir {
			return []byte(`[{"Make":"INSTA360","Model":" luna   ULTRA ","CreateDate":"2027:01:01 00:00:00"}]`), nil
		}
		return []byte(`[{"Make":"SONY","Model":"ILCE-7CM2","CreateDate":"2027:01:02 15:00:00"}]`), nil
	}
	for range 2 {
		if err := a.run(false); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 5 || ejected != 2 || readProgress(a.dir).Cached != 5 {
		t.Fatal(calls, ejected, readProgress(a.dir))
	}
	for _, p := range []string{"photos/20270101/A.JPG", "photos/20270101/B.jpeg", "photos/20270101/C.DNG", "videos/20261231/" + stem + ".mp4"} {
		if b, err := os.ReadFile(filepath.Join(a.cfg.NAS.Mountpoint, p)); err != nil || string(b) != filepath.Base(p) {
			t.Fatal(p, err)
		}
	}
	if err := os.Rename(filepath.Join(dir, stem+".mp4"), filepath.Join(dir, "renamed.mp4")); err != nil {
		t.Fatal(err)
	}
	if a.run(false) == nil || ejected != 2 {
		t.Fatal("orphan preview")
	}
}

func TestLunaScan(t *testing.T) {
	const vid = "DCIM/Camera01/VID_20240229_010203.MP4"
	const zoned = "2027:01:01 00:30:00+09:00"
	for _, tc := range []struct{ path, make, model, date, config, want string }{
		{vid, "", lunaName, "", lunaName, "videos/20240229"},
		{vid, "Insta360", "Luna Ultra", zoned, lunaName, "videos/20270101"},
		{vid, "", "Luna Ultra", zoned, lunaName, ""},
		{vid, "Sony", lunaName, zoned, lunaName, ""},
		{"DCIM/Camera01/A.JPG", "Sony", lunaName, zoned, lunaName, ""},
		{vid, "Insta360", "Luna", zoned, lunaName, ""},
		{vid, "Insta360", "", "", lunaName, ""},
		{vid, "", "ILCE-7CM2", zoned, lunaName, ""},
		{vid, "", lunaName, zoned, "insta360 luna ultra", ""},
		{"DCIM/Camera01/renamed.mp4", "", lunaName, "", lunaName, ""},
		{"DCIM/Camera01/renamed.mp4", "", lunaName, zoned, lunaName, "videos/20270101"},
		{"DCIM/Camera01/VID_20250229_010203.mp4", "", lunaName, "", lunaName, ""},
		{"DCIM/Camera01/VID_20240229_240000.mp4", "", lunaName, "", lunaName, ""},
		{"DCIM/Camera01/A.LRV", "", lunaName, zoned, lunaName, ""},
		{"DCIM/Camera01/A.ARW", "", lunaName, zoned, lunaName, ""},
		{"DCIM/100/A.JPG", "", lunaName, zoned, lunaName, ""},
		{"DCIM/foo/DCIM/Camera01/A.JPG", "", lunaName, zoned, lunaName, ""},
		{"DCIM/Camera01/sub/A.DNG", "", lunaName, zoned, lunaName, ""},
		{"PRIVATE/M4ROOT/CLIP/A.MP4", "", lunaName, zoned, lunaName, ""},
		{"PRIVATE/M4ROOT/CLIP/VID_20240229_010203.MP4", "Sony", "ILCE-7CM2", "", lunaName, ""},
		{"DCIM/100/A.JPG", "Insta360", "ILCE-7CM2", zoned, lunaName, ""},
	} {
		root, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		put(t, filepath.Join(root, tc.path), "data")
		c, err := parse([]byte(sample))
		if err != nil {
			t.Fatal(err)
		}
		c.Camera.Models = append(c.Camera.Models, tc.config)
		a := app{cfg: c, exif: func(string) ([]byte, error) {
			return fmt.Appendf(nil, `[{"Make":%q,"Model":%q,"CreateDate":%q}]`, tc.make, tc.model, tc.date), nil
		}}
		items, err := media(root)
		if err == nil {
			err = a.scan(items, func(int) {})
		}
		if tc.want == "" {
			if err == nil {
				t.Errorf("accepted %+v", tc)
			}
		} else if err != nil || len(items) != 1 || filepath.Dir(items[0].rel) != tc.want {
			t.Errorf("%+v: %v %v", tc, items, err)
		}
	}
}

func TestLunaMigration(t *testing.T) {
	a, _, _, _ := cacheFixture(t)
	v, _ := a.card()
	c, p := a.catalog(v, false)
	c.Files["DCIM/100/A.JPG"] = record{}
	c.Files["DCIM/Camera01/A.JPG"] = record{}
	if err := c.write(p); err != nil {
		t.Fatal(err)
	}
	c.Config.Camera.Models = append(c.Config.Camera.Models, lunaName)
	files := c.load(p)
	if _, ok := files["DCIM/100/A.JPG"]; !ok || len(files) != 1 {
		t.Fatal(files)
	}
	c.Config.Import.Layout = "2006"
	if len(c.load(p)) != 0 {
		t.Fatal("changed layout")
	}
	c.Config.Import.Layout = "20060102"
	c.Config.Camera.Models = append(c.Config.Camera.Models, "other")
	if len(c.load(p)) != 0 {
		t.Fatal("changed models")
	}
}

func TestLunaEmbeddedBatch(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "exiftool")
	put(t, exe, `#!/bin/sh
ee=no
for arg do
 case "$arg" in
 -ee) ee=yes ;;
 */Camera01/*.mp4|*/Camera01/*.MP4) [ "$ee" = yes ] || exit 1 ;;
 /*) [ "$ee" = no ] || exit 1 ;;
 esac
done
printf '['
sep=''
for arg do
 case "$arg" in
 /*) printf '%s{"SourceFile":"%s"}' "$sep" "$arg"; sep=, ;;
 esac
done
printf ']'
`)
	if err := os.Chmod(exe, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	items := []item{
		{src: "/card/DCIM/Camera01/A.mp4", rel: "DCIM/Camera01"},
		{src: "/card/DCIM/Camera01/C.MP4", rel: "DCIM/Camera01"},
		{src: "/card/DCIM/Camera01/B.DNG", rel: "DCIM/Camera01"},
		{src: "/card/PRIVATE/M4ROOT/CLIP/A.MP4", rel: "PRIVATE/M4ROOT/CLIP"},
	}
	read, err := metadataBatch(items)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		row, err := read(it.src)
		if err != nil || !strings.Contains(string(row), it.src) {
			t.Fatal(string(row), err)
		}
	}
}

func TestCamera01RequiresOptInEvenWithOldCache(t *testing.T) {
	a, _, _, _ := cacheFixture(t)
	v, _ := a.card()
	c, p := a.catalog(v, false)
	c.Files["DCIM/Camera01/A.JPG"] = record{}
	if err := c.write(p); err != nil {
		t.Fatal(err)
	}
	if len(c.load(p)) != 0 {
		t.Fatal("reused a pre-Luna Camera01 entry without opt-in")
	}
}

func TestLunaPreviewPair(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "DCIM/Camera01")
	put(t, filepath.Join(dir, "LRV_20261231_235959_00_001.lrv"), "preview")
	put(t, filepath.Join(dir, "VID_20261231_235959_00_002.mp4"), "unrelated")
	if _, err := media(root); err == nil {
		t.Fatal("unrelated MP4 accepted")
	}
	put(t, filepath.Join(dir, "VID_20261231_235959_00_001.MP4"), "original")
	if items, err := media(root); err != nil || len(items) != 2 {
		t.Fatal(items, err)
	}
}

func TestCamera01CaseAndLRV(t *testing.T) {
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	dir := filepath.Join(root, "DCIM", "CAMERA01")
	put(t, filepath.Join(dir, "LRV_20260704_123000_01_003.lrv"), "preview")
	put(t, filepath.Join(dir, "VID_20260704_123000_00_003.mp4"), "master")
	items, e := media(root)
	if e != nil || len(items) != 1 || items[0].rel != lunaDir {
		t.Fatal(items, e)
	}
	if e = os.Rename(filepath.Join(dir, "VID_20260704_123000_00_003.mp4"), filepath.Join(dir, "VID_20260704_123000_00_004.mp4")); e != nil {
		t.Fatal(e)
	}
	if _, e = media(root); e == nil {
		t.Fatal("unmatched preview")
	}
}

func TestLunaIndex(t *testing.T) {
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	put(t, filepath.Join(root, lunaDir, "A.JPG"), "photo")
	put(t, filepath.Join(root, "DCIM", "fileinfo_list.list"), "index")
	put(t, filepath.Join(root, "DCIM", ".editinfo_list.list"), "index")
	if items, e := media(root); e != nil || len(items) != 1 {
		t.Fatal(items, e)
	}
	put(t, filepath.Join(root, "DCIM", "other.list"), "unknown")
	if _, e := media(root); e == nil {
		t.Fatal("ignored unrelated file")
	}
}
