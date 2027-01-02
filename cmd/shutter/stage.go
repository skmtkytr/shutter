package main

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unicode/utf8"
)

func available(dir string) (int64, error) {
	var s syscall.Statfs_t
	err := syscall.Statfs(dir, &s)
	return int64(s.Bavail) * int64(s.Bsize), err
}

// Cache lookup is optional. Even a mounted SMB volume may have gone offline.
func (a app) mountedHits(v volume, items []item, next catalog, path string, sides map[string]sidecarStamp) map[string]record {
	if path == "" {
		return nil
	}
	old := next.load(path)
	if len(old) == 0 {
		return nil
	}
	result := make(chan map[string]record, 1)
	opened := make(chan struct{})
	cancel := make(chan struct{})
	defer close(cancel)
	go func() {
		root, err := a.openShare()
		if err != nil {
			result <- nil
			return
		}
		defer func() { _ = root.Close() }()
		select {
		case opened <- struct{}{}:
		case <-cancel:
			return
		}
		next.Files = make(map[string]record)
		if a.hits(root, v.path, items, old, next, sides, func(int64) {}) != nil || a.check(root) != nil {
			result <- nil
			return
		}
		result <- next.Files
	}()
	select {
	case hits := <-result:
		return hits
	case <-opened:
		// A reachable share may take a while to list a large existing library.
		// Distinguish this from waiting on an unavailable mount.
		select {
		case hits := <-result:
			return hits
		case <-time.After(time.Minute):
			return nil
		}
	case <-time.After(2 * time.Second):
		return nil
	}
}

// A nil slice requests verified direct transfer under the writer lock.
func (a app) stagePlan(v volume, items []item, next catalog, path string, sides map[string]sidecarStamp) ([]item, error) {
	guard, err := a.queueGuard(syscall.LOCK_SH)
	if err != nil {
		return nil, err
	}
	defer func() { _ = guard.Close() }()
	jobs, err := a.queue()
	if err != nil {
		return nil, err
	}
	pending := map[string]queuedFile{}
	for _, b := range jobs {
		if b.UUID == next.UUID && (b.UUID != "" || b.Card == v.path) {
			for _, q := range b.Files {
				pending[q.Key] = q
			}
		}
	}
	hits := a.mountedHits(v, items, next, path, sides)
	p := a.meter
	misses := make([]item, 0, len(items))
	var needed int64
	var reused []queuedFile
	for _, it := range items {
		key, _ := filepath.Rel(v.path, it.src)
		q, ok := pending[key]
		if _, hit := hits[key]; hit {
			p.Cached++
		} else {
			match := ok && q.Source == a.sourceStamp(it.info) && q.Sidecar == sides[it.src]
			if match && next.UUID == "" {
				// Different cards can share both a mountpoint and FAT timestamps.
				match, err = a.sameContent(it, q)
				if err != nil {
					return nil, err
				}
			}
			if !match {
				misses = append(misses, it)
				needed += it.info.Size()
				continue
			}
			reused = append(reused, q)
		}
		p.Done++
		p.CompletedBytes += it.info.Size()
	}
	if a.freeBytes == nil {
		a.freeBytes = available
	}
	if needed > 0 {
		// Bavail already excludes all allocated pending data.
		free, e := a.freeBytes(a.stageDir)
		if e != nil {
			return nil, e
		}
		if free-(10<<30) < needed {
			p.Cached, p.Done, p.CompletedBytes = 0, 0, 0
			return nil, nil
		}
	}
	for _, q := range reused {
		p.FileName = filepath.Base(q.Key)
		if err = a.verifyLocal(q); err != nil {
			return nil, err
		}
	}
	return misses, nil
}

func (a app) stage(v volume, items []item, next catalog, path string, sides map[string]sidecarStamp) (bool, error) {
	misses, err := a.stagePlan(v, items, next, path, sides)
	if misses == nil || err != nil {
		return false, err
	}
	p := a.meter
	done := p.Done
	if err = a.scan(misses, func(i int) {
		p.Done = done + i
		p.FileName = filepath.Base(misses[i].src)
		p.report(i < 2)
	}); err != nil {
		return false, err
	}
	p.clearPass()
	p.Local = true
	p.State, p.Done = "転送中", done
	p.startBatch(p.now())
	p.report(true)
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return false, err
	}
	b := batch{ID: fmt.Sprintf("%019d-%x", time.Now().UnixNano(), nonce), Card: v.path, UUID: next.UUID, Config: a.cfg}
	// Only remove files created by this attempt before the queue owns them.
	staging, err := os.OpenRoot(filepath.Join(a.stageDir, "staging"))
	if err != nil {
		return false, err
	}
	defer func() { _ = staging.Close() }()
	createdFiles := make(map[string]os.FileInfo)
	defer func() {
		for name, st := range createdFiles {
			_ = removeCreated(staging, name, st)
		}
	}()
	for i, it := range misses {
		p.FileName = filepath.Base(it.src)
		key, _ := filepath.Rel(v.path, it.src)
		if !utf8.ValidString(it.src) || !utf8.ValidString(it.rel) {
			return false, errors.New("invalid media path")
		}
		q := queuedFile{Key: key, Planned: it.rel, Source: a.sourceStamp(it.info), Sidecar: sides[it.src], File: timesOf(it.info), data: a.dataPath(b.ID, i)}
		if err = a.copyLocal(it, &q, staging, createdFiles); err != nil {
			return false, fmt.Errorf("%s: %w", key, err)
		}
		b.Files = append(b.Files, q)
		p.Copied++
		p.Done++
		p.CompletedBytes += it.info.Size()
		p.completedAt(p.now())
		p.clearPass()
	}
	p.Phase = "最終照合"
	p.report(true)
	if err = a.checkSD(v, next, items, sides); err != nil {
		return false, err
	}
	if len(b.Files) > 0 {
		guard, e := a.queueGuard(syscall.LOCK_SH)
		if e != nil {
			return false, e
		}
		defer func() { _ = guard.Close() }()
		for _, q := range b.Files {
			if _, err = q.stat(); err != nil {
				return false, err
			}
		}
		if err = a.commitBatch(b); err != nil {
			if _, e := os.Lstat(a.queuePath(b.ID)); !errors.Is(e, os.ErrNotExist) {
				createdFiles = nil
			}
			return false, err
		}
		createdFiles = nil
	}
	if a.cfg.Behavior.Eject {
		if err = a.checkSD(v, next, items, sides); err != nil {
			return true, err
		}
		if len(b.Files) > 0 {
			if err = a.checkBatch(b); err != nil {
				return true, err
			}
		}
		p.Phase = "取り出し"
		p.report(true)
		return true, a.eject(v.id)
	}
	return true, nil
}

func (a app) checkSD(v volume, next catalog, items []item, sides map[string]sidecarStamp) error {
	current, err := a.card()
	if err != nil || current != v || next.UUID != "" && a.uuid(v.path) != next.UUID || !unchanged(v.path, items) {
		return errors.New("SD changed")
	}
	for _, it := range items {
		side, e := a.sidecarKey(it.src)
		if e != nil || side != sides[it.src] {
			return errors.New("sidecar changed")
		}
	}
	return nil
}

func (a app) copyLocal(it item, q *queuedFile, staging *os.Root, createdFiles map[string]os.FileInfo) error {
	folder, err := os.Lstat(filepath.Dir(it.src))
	if err != nil || !folder.IsDir() {
		return errors.New("source folder changed")
	}
	q.Folder = timesOf(folder)
	if err = cleanPath(filepath.Dir(q.data)); err != nil {
		return err
	}
	src, err := os.OpenFile(it.src, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	st, err := src.Stat()
	if err != nil || !it.matches(st) {
		return errors.New("source changed")
	}
	name := filepath.Base(q.data)
	f, err := staging.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	created, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	createdFiles[name] = created
	h := sha256.New()
	a.meter.begin("Macへコピー", st.Size())
	n, err := a.meter.copy(io.MultiWriter(f, h), src)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if n != st.Size() {
		return errors.New("source length changed")
	}
	q.Hash = fmt.Sprintf("%x", h.Sum(nil))
	st, err = os.Lstat(q.data)
	if err != nil || !singleFile(st) {
		return errors.New("unsafe staged file")
	}
	q.Local = metadata(st)
	return a.verifyLocal(*q)
}

func (a app) verifyLocal(q queuedFile) error {
	dir, err := os.OpenRoot(filepath.Dir(q.data))
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	got, st, err := (app{meter: a.meter, hashFile: a.hashFile}).digestAt(dir, filepath.Base(q.data), "Mac照合")
	if err != nil {
		return err
	}
	if got != q.Hash || !singleFile(st) || metadata(st) != q.Local {
		return errors.New("staged SHA256 or identity mismatch")
	}
	return nil
}

func (a app) sameContent(it item, q queuedFile) (bool, error) {
	dir, err := os.OpenRoot(filepath.Dir(it.src))
	if err != nil {
		return false, err
	}
	defer func() { _ = dir.Close() }()
	got, st, err := (app{meter: a.meter}).digestAt(dir, filepath.Base(it.src), "SD読み込み")
	if err != nil {
		return false, err
	}
	return it.matches(st) && got == q.Hash, nil
}
