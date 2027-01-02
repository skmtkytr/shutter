package main

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func readExif(paths []string, embedded bool) ([]byte, error) {
	args := []string{"-config", "", "-j", "-Make", "-Model", "-DateTimeOriginal", "-CreationDate", "-CreateDate", "-MediaCreateDate"}
	if embedded {
		args = append(args, "-ee")
	}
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
	var regular, embedded []string
	for _, it := range items {
		if it.rel == lunaDir && strings.EqualFold(filepath.Ext(it.src), ".mp4") {
			embedded = append(embedded, it.src)
		} else {
			regular = append(regular, it.src)
		}
	}
	rows := make(map[string][]byte, len(items))
	for i, paths := range [][]string{regular, embedded} {
		if len(paths) == 0 {
			continue
		}
		data, e := readExif(paths, i == 1)
		if e != nil {
			return nil, e
		}
		group, e := indexRows(data, paths)
		if e != nil {
			return nil, e
		}
		maps.Copy(rows, group)
	}
	return func(p string) ([]byte, error) { return rows[p], nil }, nil
}

// Older imports used the camera's DCIM directory or a flat video folder.
func (a app) legacyPath(it item) string {
	base := filepath.Base(it.src)
	rel := filepath.Join(a.cfg.Import.Photos, filepath.Base(filepath.Dir(it.src)), base)
	if strings.EqualFold(filepath.Ext(base), ".MP4") {
		rel = filepath.Join(a.cfg.Import.Videos, base)
	}
	return rel
}

func (a app) legacyMatch(root *os.Root, it item, want string) (bool, error) {
	rel := a.legacyPath(it)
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
	got, now, e := a.readDigest(root, rel, st, "保存済み照合")
	if e != nil {
		return false, e
	}
	if got == want && a.verified != nil {
		*a.verified = verification{rel, want, metadata(now)}
	}
	return got == want, nil
}
