package main

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type item struct {
	src, rel string
	info     fs.FileInfo
}

type tags struct{ Make, Model, DateTimeOriginal, CreationDate, CreateDate, MediaCreateDate, Error string }

type sidecar struct {
	XMLName xml.Name `xml:"NonRealTimeMeta"`
	Device  struct {
		Make  string `xml:"manufacturer,attr"`
		Model string `xml:"modelName,attr"`
	} `xml:"Device"`
	Date struct {
		Value string `xml:"value,attr"`
	} `xml:"CreationDate"`
}

var sidecarSuffixes = []string{"M01.XML", "M01.xml", ".XML", ".xml"}

func (a app) readTags(path string) (tags, error) {
	var zero tags
	data, err := a.exif(path)
	if err != nil {
		return zero, err
	}
	var rows []tags
	if json.Unmarshal(data, &rows) != nil || len(rows) != 1 || rows[0].Error != "" {
		return zero, errors.New("invalid ExifTool output")
	}
	return rows[0], nil
}

func (a app) capture(path string, video bool) (time.Time, error) {
	var zero time.Time
	t, err := a.readTags(path)
	if err != nil {
		return zero, err
	}
	var x sidecar
	if video {
		side, e := a.sidecarKey(path)
		if e != nil {
			return zero, e
		}
		if side.Suffix != "" {
			p := strings.TrimSuffix(path, filepath.Ext(path)) + side.Suffix
			b, e := os.ReadFile(p)
			if e != nil {
				return zero, e
			}
			if e = xml.Unmarshal(b, &x); e != nil {
				return zero, e
			}
			if t.Model != "" && x.Device.Model != "" && !strings.EqualFold(t.Model, x.Device.Model) {
				return zero, errors.New("conflicting models")
			}
			if x.Device.Make != "" && !strings.EqualFold(x.Device.Make, "Sony") {
				return zero, errors.New("unexpected manufacturer")
			}
			if t.Model == "" {
				t.Model = x.Device.Model
			}
		}
	}
	if t.Make != "" && !strings.EqualFold(t.Make, "Sony") {
		return zero, errors.New("unexpected make")
	}
	for _, model := range a.cfg.Camera.Models {
		if strings.EqualFold(model, lunaModel) || t.Model == "" || (!strings.EqualFold(model, t.Model) && !strings.EqualFold(model, "SONY "+t.Model)) {
			continue
		}
		if video {
			return captureDate(true, x.Date.Value, t.DateTimeOriginal, t.CreationDate, t.CreateDate, t.MediaCreateDate)
		}
		return captureDate(false, t.DateTimeOriginal, t.CreateDate)
	}
	return zero, errors.New("unknown camera")
}

func captureDate(video bool, dates ...string) (time.Time, error) {
nextDate:
	for _, date := range dates {
		if date == "" {
			continue
		}
		for _, layout := range []string{"2006:01:02 15:04:05", "2006-01-02T15:04:05"} {
			if d, err := time.Parse(layout+"Z07:00", date); err == nil && d.Year() > 0 {
				return d, nil
			}
			if d, err := time.Parse(layout, date); err == nil && d.Year() > 0 {
				// QuickTime timestamps without an offset may be UTC or camera-local.
				if video {
					continue nextDate
				}
				return d, nil
			}
		}
		break
	}
	return time.Time{}, errors.New("unknown capture date")
}

func media(root string) ([]item, error) {
	var items []item
	clips := make(map[string]bool)
	var previews []string

	for _, dir := range []string{"DCIM", "PRIVATE/M4ROOT/CLIP"} {
		video := dir != "DCIM"
		base := filepath.Join(root, dir)
		if err := cleanPath(base); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, err
		}
		err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.Type()&os.ModeSymlink != 0 {
				return errors.New("SD symlink")
			}
			if d.IsDir() || strings.HasPrefix(d.Name(), "._") || strings.EqualFold(d.Name(), ".DS_Store") {
				return nil
			}
			ext := strings.ToUpper(filepath.Ext(p))

			source := dir
			rel, e := filepath.Rel(root, p)
			if e != nil {
				return e
			}
			if d.Type().IsRegular() && (strings.EqualFold(rel, "DCIM/fileinfo_list.list") || strings.EqualFold(rel, "DCIM/.editinfo_list.list")) {
				return nil
			}
			if strings.EqualFold(filepath.Dir(rel), lunaDir) {
				source = lunaDir
				stem := strings.ToUpper(strings.TrimSuffix(d.Name(), filepath.Ext(p)))
				switch ext {
				case ".JPG", ".JPEG", ".DNG":
				case ".MP4":
					clips[stem] = true
				case ".LRV":
					previews = append(previews, stem)
					return nil
				default:
					return fmt.Errorf("unknown Luna media: %s", d.Name())
				}
			} else if inLunaFolder(rel) {
				return fmt.Errorf("unexpected Camera01 subfolder: %s", d.Name())
			} else if video {
				if ext == ".XML" {
					return nil
				}
				if ext != ".MP4" {
					return fmt.Errorf("unknown clip: %s", d.Name())
				}
			} else {
				switch ext {
				case ".ARW", ".JPG", ".JPEG", ".HEIF", ".HIF", ".HEIC":
				case ".THM", ".XMP":
					return nil
				default:
					return fmt.Errorf("unknown media: %s", d.Name())
				}
			}
			info, e := d.Info()
			if e != nil {
				return e
			}
			if !info.Mode().IsRegular() || info.Size() == 0 {
				return errors.New("invalid media file")
			}
			items = append(items, item{src: p, rel: source, info: info})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	for _, stem := range previews {
		if !pairedPreview(stem, clips) {
			return nil, fmt.Errorf("missing MP4 for %s.LRV", stem)
		}
	}
	return items, nil
}

func (a app) scan(items []item, checked func(int)) error {
	var err error
	batch := a.exif == nil
	for i, it := range items {
		checked(i)
		if batch && i%64 == 0 {
			a.exif, err = metadataBatch(items[i:min(i+64, len(items))])
			if err != nil {
				return err
			}
		}

		video := strings.EqualFold(filepath.Ext(it.src), ".mp4")
		dest := a.cfg.Import.Photos
		if video {
			dest = a.cfg.Import.Videos
		}
		capture := a.capture
		if it.rel == lunaDir {
			capture = a.lunaCapture
		}
		dt, e := capture(it.src, video)
		if e != nil {
			return fmt.Errorf("%s: %w", filepath.Base(it.src), e)
		}
		day := dt.Format(a.cfg.Import.Layout)
		if !local(day) {
			return errors.New("unsafe date path")
		}
		items[i].rel = filepath.Join(dest, day, filepath.Base(it.src))
	}
	return nil
}

func unchanged(root string, items []item) bool {
	current, err := media(root)
	if err != nil || len(items) != len(current) {
		return false
	}
	for i, it := range items {
		if it.src != current[i].src || !it.matches(current[i].info) {
			return false
		}
	}
	return true
}

func (it item) matches(st fs.FileInfo) bool {
	return os.SameFile(st, it.info) && metadata(st) == metadata(it.info)
}

func cleanPath(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return errors.New("unsafe path")
	}
	dir := "/"
	for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		dir = filepath.Join(dir, part)
		st, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		if !st.IsDir() {
			return errors.New("expected directory without symlinks")
		}
	}
	return nil
}
