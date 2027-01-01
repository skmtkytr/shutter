package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

func readExif(paths []string) ([]byte, error) {
	args := []string{"-config", "", "-j", "-Make", "-Model", "-DateTimeOriginal", "-CreationDate", "-CreateDate", "-MediaCreateDate"}
	return exec.Command("exiftool", append(args, paths...)...).Output()
}

func indexRows(data []byte, paths []string) (map[string][]byte, error) {
	var rows []json.RawMessage
	if json.Unmarshal(data, &rows) != nil || len(rows) != len(paths) {
		return nil, errors.New("incomplete ExifTool result")
	}
	out := make(map[string][]byte, len(rows))
	for _, row := range rows {
		var id struct{ SourceFile string }
		if json.Unmarshal(row, &id) != nil || out[id.SourceFile] != nil {
			return nil, errors.New("ambiguous ExifTool result")
		}
		out[id.SourceFile] = []byte("[" + string(row) + "]")
	}
	for _, p := range paths {
		if out[p] == nil {
			return nil, errors.New("missing ExifTool result")
		}
	}
	return out, nil
}
func metadataBatch(items []item) (func(string) ([]byte, error), error) {
	paths := make([]string, len(items))
	for i, it := range items {
		paths[i] = it.src
	}
	data, e := readExif(paths)
	if e != nil {
		return nil, e
	}
	rows, e := indexRows(data, paths)
	if e != nil {
		return nil, e
	}
	return func(p string) ([]byte, error) { return rows[p], nil }, nil
}

// Older imports used the camera's DCIM directory or a flat video folder.
func (a app) legacyMatch(root *os.Root, it item, want string) (bool, error) {
	base := filepath.Base(it.src)
	rel := filepath.Join(a.cfg.Import.Photos, filepath.Base(filepath.Dir(it.src)), base)
	if strings.EqualFold(filepath.Ext(base), ".MP4") {
		rel = filepath.Join(a.cfg.Import.Videos, base)
	}
	if rel == it.rel || !local(rel) || a.cfg.Import.Photos == "" || a.cfg.Import.Videos == "" {
		return false, nil
	}
	var prefix string
	for _, part := range strings.Split(filepath.Dir(rel), "/") {
		prefix = filepath.Join(prefix, part)
		st, e := root.Lstat(prefix)
		if errors.Is(e, os.ErrNotExist) {
			return false, nil
		}
		if e != nil {
			return false, e
		}
		if !st.IsDir() {
			return false, errors.New("unsafe legacy folder")
		}
	}
	st, e := root.Lstat(rel)
	if errors.Is(e, os.ErrNotExist) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	if !st.Mode().IsRegular() {
		return false, errors.New("unsafe legacy file")
	}
	if st.Size() != it.info.Size() {
		return false, nil
	}
	f, e := root.OpenFile(rel, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if e != nil {
		return false, e
	}
	defer func() { _ = f.Close() }()
	if e = a.inspect(f); e != nil {
		return false, e
	}
	got, e := digest(f)
	if e != nil {
		return false, e
	}
	now, e := root.Lstat(rel)
	if e != nil {
		return false, e
	}
	if !os.SameFile(st, now) || st.Size() != now.Size() || !st.ModTime().Equal(now.ModTime()) {
		return false, errors.New("legacy file changed")
	}
	return got == want, nil
}
