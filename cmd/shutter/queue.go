package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"syscall"
)

type queuedFile struct {
	Key, Planned, Hash string
	Source, Local      stamp
	Sidecar            sidecarStamp
	File, Folder       fileTimes
	data               string
}

type fileTimes struct{ Birth, Modified int64 }

func timesOf(st os.FileInfo) fileTimes { return fileTimes{birthNS(st), st.ModTime().UnixNano()} }

type batch struct {
	ID, UUID, Card string
	Config         config
	Files          []queuedFile
}

var batchName = regexp.MustCompile(`^[0-9]{19}-[0-9a-f]{32}$`)
var hashName = regexp.MustCompile(`^[0-9a-f]{64}$`)

func syncPath(path string) error {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

func prepareStage(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" {
		return errors.New("unsafe stage directory")
	}
	dir := "/"
	for _, part := range strings.Split(path[1:], "/") {
		parent := dir
		dir = filepath.Join(dir, part)
		st, err := os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			if err = os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return err
			}
			if err = syncPath(parent); err != nil {
				return err
			}
			st, err = os.Lstat(dir)
		}
		if err != nil || !st.IsDir() {
			return errors.New("unsafe stage directory")
		}
	}
	return nil
}

func (a app) queuePath(id string) string { return filepath.Join(a.stageDir, "queue", id+".json") }
func (a app) dataPath(id string, i int) string {
	return filepath.Join(a.stageDir, "staging", fmt.Sprintf("%s-%d", id, i))
}

// Protect a reinsertion snapshot from retirement. The uploader holds this
// only for the local unlink, never during SMB access or while syncing.
func (a app) queueGuard(mode int) (*os.File, error) {
	path := filepath.Join(a.stageDir, "queue")
	if err := prepareStage(path); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), mode); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func (a app) queue() ([]batch, error) {
	for _, dir := range []string{"staging", "queue"} {
		if err := prepareStage(filepath.Join(a.stageDir, dir)); err != nil {
			return nil, err
		}
	}
	entries, err := os.ReadDir(filepath.Join(a.stageDir, "queue"))
	if err != nil {
		return nil, err
	}
	var jobs []batch
	for _, entry := range entries {
		if finderMetadata(entry) {
			continue
		}
		name := entry.Name()
		id, ok := strings.CutSuffix(name, ".json")
		if !ok || !batchName.MatchString(id) {
			return nil, fmt.Errorf("unexpected queue entry %q", name)
		}
		b, e := a.readBatch(id)
		if e != nil {
			return nil, fmt.Errorf("queue %s: %w", id, e)
		}
		jobs = append(jobs, b)
	}
	return jobs, nil
}

const manifestLimit = 64 << 20

func (a app) readBatch(id string) (batch, error) {
	var b batch
	f, err := os.OpenFile(a.queuePath(id), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return b, err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil || !singleFile(st) || st.Size() > manifestLimit {
		return b, errors.New("unsafe manifest")
	}
	data, err := io.ReadAll(io.LimitReader(f, manifestLimit+1))
	var doc envelope
	if err != nil || json.Unmarshal(data, &doc) != nil || fmt.Sprintf("%x", sha256.Sum256(doc.Data)) != doc.SHA256 {
		return b, errors.New("invalid manifest checksum")
	}
	if json.Unmarshal(doc.Data, &b) != nil || b.ID != id || len(b.Files) == 0 ||
		!filepath.IsAbs(b.Card) || filepath.Clean(b.Card) != b.Card || b.UUID != "" && !volumeID.MatchString(b.UUID) {
		return b, errors.New("invalid manifest")
	}
	b.Config.Behavior.Stage = a.cfg.Behavior.Stage
	if !reflect.DeepEqual(b.Config, a.cfg) {
		return b, errors.New("queued configuration changed")
	}
	for i := range b.Files {
		q := &b.Files[i]
		base := filepath.Base(q.Key)
		dest := a.cfg.Import.Photos
		if strings.EqualFold(filepath.Ext(base), ".mp4") {
			dest = a.cfg.Import.Videos
		}
		if !local(q.Key) || (!strings.HasPrefix(q.Key, "DCIM/") && !strings.HasPrefix(q.Key, "PRIVATE/M4ROOT/CLIP/")) ||
			!local(q.Planned) || !strings.HasPrefix(q.Planned, dest+"/") || filepath.Base(q.Planned) != base ||
			!hashName.MatchString(q.Hash) || q.Source.Size <= 0 || q.Source.Size != q.Local.Size {
			return b, errors.New("invalid queued file")
		}
		q.data = a.dataPath(id, i)
		if _, err = q.stat(); err != nil {
			return b, err
		}
	}
	return b, nil
}

func (q queuedFile) stat() (os.FileInfo, error) {
	if err := cleanPath(filepath.Dir(q.data)); err != nil {
		return nil, err
	}
	st, err := os.Lstat(q.data)
	if err != nil || !singleFile(st) || metadata(st) != q.Local {
		return nil, errors.New("staged file missing or changed")
	}
	return st, nil
}

func (a app) commitBatch(b batch) error {
	if err := syncPath(filepath.Join(a.stageDir, "staging")); err != nil {
		return err
	}
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	out, err := json.Marshal(envelope{data, fmt.Sprintf("%x", sha256.Sum256(data))})
	if err != nil || len(out) > manifestLimit {
		return errors.New("cannot encode manifest")
	}
	f, err := os.CreateTemp(a.stageDir, ".queue-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(out)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	path := a.queuePath(b.ID)
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	return syncPath(filepath.Dir(path))
}

func (a app) checkBatch(b batch) error {
	if err := cleanPath(filepath.Join(a.stageDir, "queue")); err != nil {
		return err
	}
	current, err := a.readBatch(b.ID)
	if err != nil || !reflect.DeepEqual(b, current) {
		return errors.New("committed queue changed")
	}
	return nil
}

func (a app) retire(b batch) error {
	// Retire the manifest durably first. A crash can leave unreferenced
	// data, but never a committed job with partially deleted inputs.
	manifest := a.queuePath(b.ID)
	guard, err := a.queueGuard(syscall.LOCK_EX)
	if err != nil {
		return err
	}
	err = os.Remove(manifest)
	_ = guard.Close()
	if err != nil {
		return err
	}
	if err = syncPath(filepath.Dir(manifest)); err != nil {
		return err
	}
	staging, err := os.OpenRoot(filepath.Join(a.stageDir, "staging"))
	if err != nil {
		return err
	}
	defer func() { _ = staging.Close() }()
	for _, q := range b.Files {
		if _, err = q.stat(); err != nil {
			return err
		}
		if err = staging.Remove(filepath.Base(q.data)); err != nil {
			return err
		}
	}
	return nil
}

func finderMetadata(entry os.DirEntry) bool {
	return entry.Name() == ".DS_Store" && entry.Type().IsRegular()
}

func hasQueuedMedia(stageDir string) bool {
	entries, err := os.ReadDir(filepath.Join(stageDir, "queue"))
	if err != nil {
		return !os.IsNotExist(err)
	}
	for _, entry := range entries {
		if !finderMetadata(entry) {
			return true
		}
	}
	return false
}

func supportDir(configDir string) string {
	return filepath.Join(filepath.Dir(filepath.Dir(configDir)), "Library", "Application Support", "shutter")
}
