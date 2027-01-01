package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLegacy(t *testing.T) {
	for _, tc := range []struct {
		dest, legacy, data string
		skip               bool
	}{
		{"photos/20270102/X.JPG", "photos/13570102/X.JPG", "photo", true},
		{"photos/20270102/X.JPG", "photos/13570102/X.JPG", "other", false},
		{"video/20270102/X.MP4", "video/X.MP4", "photo", true},
	} {
		dir := t.TempDir()
		src := filepath.Join(dir, "card/DCIM/13570102", filepath.Base(tc.dest))
		put(t, src, "photo")
		put(t, filepath.Join(dir, tc.legacy), tc.data)
		st, e := os.Stat(src)
		if e != nil {
			t.Fatal(e)
		}
		r, e := os.OpenRoot(dir)
		if e != nil {
			t.Fatal(e)
		}
		a := app{inspect: func(*os.File) error { return nil }}
		a.cfg.Import.Photos = "photos"
		a.cfg.Import.Videos = "video"
		added, e := a.save(r, item{src: src, rel: tc.dest, info: st})
		_ = r.Close()
		if e != nil || added == tc.skip {
			t.Errorf("%s added=%v err=%v", tc.legacy, added, e)
		}
	}
}
