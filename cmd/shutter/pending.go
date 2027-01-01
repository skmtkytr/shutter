package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// Track only our own unfinished metadata writes. An ordinary duplicate must
// never cause a file or folder to be retimed.
func (a app) pendingTime(it item, hash string) string {
	if a.dir == "" {
		return ""
	}
	key := fmt.Sprintf("%s\x00%s\x00%s\x00%s", a.cfg.NAS.URL, it.rel, hash, it.src)
	return filepath.Join(a.dir, fmt.Sprintf(".times-%x", sha256.Sum256([]byte(key))))
}

func (a app) markPending(st os.FileInfo) error {
	if a.pending == "" {
		return nil
	}
	f, err := os.CreateTemp(a.dir, ".stamp-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = fmt.Fprint(f, st.Sys().(*syscall.Stat_t).Ino)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), a.pending)
}

func (a app) completeFolder(dir *os.Root, it item) error {
	if err := a.restoreFolderTimes(dir, filepath.Dir(it.src)); err != nil {
		return fmt.Errorf("folder timestamps: %w", err)
	}
	if a.pending != "" {
		return os.Remove(a.pending)
	}
	return nil
}

func (a app) resumeTimes(dir *os.Root, name string, it item, hash string) error {
	if a.pending == "" {
		return nil
	}
	id, err := os.ReadFile(a.pending)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	st, err := dir.Lstat(name)
	if err != nil {
		return err
	}
	if !singleFile(st) || fmt.Sprint(st.Sys().(*syscall.Stat_t).Ino) != string(id) {
		return errors.New("pending timestamp destination changed")
	}
	if st.ModTime().UnixMicro() != it.info.ModTime().UnixMicro() {
		f, e := dir.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
		if e != nil {
			return e
		}
		if e = errors.Join(a.verifyAndSetTimes(f, st, it.info, hash), f.Close()); e != nil {
			return e
		}
		current, e := statCreated(dir, name, st)
		if e != nil {
			return e
		}
		if current.ModTime().UnixMicro() != it.info.ModTime().UnixMicro() {
			return errors.New("pending mtime mismatch")
		}
	}
	return a.completeFolder(dir, it)
}
