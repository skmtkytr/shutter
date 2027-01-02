package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
)

type stamp struct {
	Size, MtimeNS, CtimeNS, BirthNS int64
	Inode                           uint64
}

func metadata(st os.FileInfo) stamp {
	return stamp{Size: st.Size(), MtimeNS: st.ModTime().UnixNano(), CtimeNS: changeTime(st), Inode: st.Sys().(*syscall.Stat_t).Ino}
}

// FAT drivers may synthesize different file IDs and change times on remount.
func (a app) sourceStamp(st os.FileInfo) stamp {
	if a.fat {
		return stamp{Size: st.Size(), MtimeNS: st.ModTime().UnixNano(), BirthNS: birthNS(st)}
	}
	return metadata(st)
}

type verification struct {
	Path, SHA256 string
	Target       stamp
}

type record struct {
	verification
	Planned string
	Source  stamp
	Sidecar sidecarStamp
}

type catalog struct {
	UUID   string
	Config config
	Files  map[string]record
}

func (a app) catalog(v volume, dry bool) (catalog, string) {
	if dry || a.uuid == nil {
		return catalog{}, ""
	}
	return a.catalogFor(a.uuid(v.path))
}
func (a app) catalogFor(id string) (catalog, string) {
	if !volumeID.MatchString(id) || id == "00000000-0000-0000-0000-000000000000" {
		return catalog{}, ""
	}
	return catalog{id, a.cfg, make(map[string]record)}, filepath.Join(a.dir, "verified-"+id+".json")
}

type envelope struct {
	Data   json.RawMessage
	SHA256 string
}

func (c catalog) load(path string) map[string]record {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil || !singleFile(st) || st.Size() > 64<<20 {
		return nil
	}
	var doc envelope
	var old catalog
	b, err := io.ReadAll(io.LimitReader(f, 64<<20))
	if err != nil || json.Unmarshal(b, &doc) != nil || doc.SHA256 != fmt.Sprintf("%x", sha256.Sum256(doc.Data)) ||
		json.Unmarshal(doc.Data, &old) != nil || old.UUID != c.UUID {
		return nil
	}
	old.Config.Behavior.Stage = c.Config.Behavior.Stage
	hadLuna := slices.Contains(old.Config.Camera.Models, lunaModel)
	if !reflect.DeepEqual(old.Config, c.Config) {
		models := c.Config.Camera.Models
		i := slices.Index(models, lunaModel)
		if i < 0 || hadLuna {
			return nil
		}
		c.Config.Camera.Models = slices.Delete(slices.Clone(models), i, i+1)
		if !reflect.DeepEqual(old.Config, c.Config) {
			return nil
		}
	}
	if !hadLuna {
		// v0.3 treated Camera01 JPEG files as ordinary Sony candidates.
		for key := range old.Files {
			if inLunaFolder(key) {
				delete(old.Files, key)
			}
		}
	}
	return old.Files
}

func (c catalog) write(path string) error {
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return writeJSON(path, envelope{data, fmt.Sprintf("%x", sha256.Sum256(data))})
}

type sidecarStamp struct {
	Suffix string
	stamp
}

// Track the first sidecar capture would read, including its absence.
func (a app) sidecarKey(src string) (sidecarStamp, error) {
	ext := filepath.Ext(src)
	if !strings.EqualFold(ext, ".mp4") {
		return sidecarStamp{}, nil
	}
	for _, suffix := range sidecarSuffixes {
		st, err := os.Lstat(strings.TrimSuffix(src, ext) + suffix)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !st.Mode().IsRegular() || st.Size() > 8<<20 {
			return sidecarStamp{}, errors.New("unsafe sidecar")
		}
		return sidecarStamp{suffix, a.sourceStamp(st)}, nil
	}
	return sidecarStamp{}, nil
}

func (a app) candidate(it item, r record, side sidecarStamp) bool {
	hash, err := hex.DecodeString(r.SHA256)
	if err != nil || len(hash) != sha256.Size || !local(r.Path) || !local(r.Planned) || r.Source != a.sourceStamp(it.info) || r.Target.Size != r.Source.Size || r.Sidecar != side {
		return false
	}
	base := filepath.Base(it.src)
	parent := a.cfg.Import.Photos
	if strings.EqualFold(filepath.Ext(base), ".mp4") {
		parent = a.cfg.Import.Videos
	}
	if !strings.HasPrefix(r.Planned, parent+"/") || filepath.Base(r.Planned) != base {
		return false
	}
	ext := filepath.Ext(base)
	conflict := strings.TrimSuffix(r.Planned, ext) + "-" + r.SHA256 + ext
	if r.Path != r.Planned && r.Path != conflict && r.Path != a.legacyPath(it) {
		return false
	}
	it.rel = r.Planned
	_, err = os.Lstat(a.pendingTime(it, r.SHA256))
	return errors.Is(err, os.ErrNotExist)
}

// Check one pinned directory at a time, using bulk attributes when available.
func (a app) hits(root *os.Root, card string, items []item, old map[string]record, next catalog, sides map[string]sidecarStamp, hit func(int64)) error {
	groups := make(map[string][]string)
	for _, it := range items {
		key, _ := filepath.Rel(card, it.src)
		r, ok := old[key]
		if ok && a.candidate(it, r, sides[it.src]) {
			parent := filepath.Dir(r.Path)
			groups[parent] = append(groups[parent], key)
		}
	}
	for parent, keys := range groups {
		dir, err := a.openDirectory(root, parent, false)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		attrs := folderStamps(dir)
		for _, key := range keys {
			r := old[key]
			name := filepath.Base(r.Path)
			actual, present := attrs[name]
			if attrs == nil {
				st, e := dir.Lstat(name)
				if e == nil && singleFile(st) {
					actual, present = metadata(st), true
				}
			}
			if present && actual == r.Target {
				next.Files[key] = r
				hit(r.Source.Size)
			}
		}
		_ = dir.Close()
	}
	return nil
}

// On SMB the directory listing can report mtime as ctime after a write.
// Record the same representation the next import will compare, only for
// new verified files whose identity, size and modification time still match.
func (a app) refreshPublished(root *os.Root, next catalog, groups map[string][]string) {
	for parent, keys := range groups {
		dir, err := a.openDirectory(root, parent, false)
		if err != nil {
			continue
		}
		entries := folderStamps(dir)
		_ = dir.Close()
		for _, key := range keys {
			r := next.Files[key]
			if actual, ok := entries[filepath.Base(r.Path)]; ok {
				r.Target = publishedStamp(r.Target, actual)
				next.Files[key] = r
			}
		}
	}
}

func publishedStamp(verified, listed stamp) stamp {
	candidate := verified
	candidate.CtimeNS = verified.MtimeNS
	if listed == candidate {
		return listed
	}
	return verified
}
