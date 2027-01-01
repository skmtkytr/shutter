package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

var errOffline = errors.New("SMB not mounted")

func (a app) check(r *os.Root) error {
	f, err := r.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return a.inspect(f)
}

func (a app) openShare() (*os.Root, error) {
	p := a.cfg.NAS.Mountpoint
	if err := cleanPath(p); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, errOffline
		}
		return nil, err
	}
	r, err := os.OpenRoot(p)
	if err != nil {
		return nil, err
	}
	if err = a.check(r); err != nil {
		_ = r.Close()
		return nil, err
	}
	return r, nil
}

func (a app) share() (*os.Root, error) {
	r, err := a.openShare()
	if !errors.Is(err, errOffline) {
		return r, err
	}
	if err = a.connect(); err != nil {
		return nil, err
	}
	return a.openShare()
}

// Pin each directory before creating anything below it.
func (a app) directory(root *os.Root, path string) (*os.Root, error) {
	dir := root
	for _, part := range strings.Split(path, "/") {
		if err := dir.Mkdir(part, 0755); err != nil && !errors.Is(err, os.ErrExist) {
			if dir != root {
				_ = dir.Close()
			}
			return nil, err
		}
		st, err := dir.Lstat(part)
		if err != nil || !st.IsDir() {
			if dir != root {
				_ = dir.Close()
			}
			return nil, errors.New("unsafe destination directory")
		}
		next, err := dir.OpenRoot(part)
		if dir != root {
			_ = dir.Close()
		}
		if err != nil {
			return nil, err
		}
		if err = a.check(next); err != nil {
			_ = next.Close()
			return nil, err
		}
		dir = next
	}
	return dir, nil
}

func digest(f io.Reader) (string, error) {
	h := sha256.New()
	_, err := io.Copy(h, f)
	return fmt.Sprintf("%x", h.Sum(nil)), err
}

func partName(name, hash string) string {
	return fmt.Sprintf(".shutter-%x.part", sha256.Sum256([]byte(name+"\x00"+hash)))
}

// Only discard a regular partial copy that matches this source's prefix.
func clearPartial(dir *os.Root, tmp string, src *os.File) error {
	st, err := dir.Lstat(tmp)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return errors.New("unsafe partial file")
	}
	want, err := digest(io.NewSectionReader(src, 0, st.Size()))
	if err != nil {
		return err
	}
	if err := verifyTemp(dir, tmp, want); err != nil {
		return err
	}
	return dir.Remove(tmp)
}

func existing(dir *os.Root, name string) (string, error) {
	st, err := dir.Lstat(name)
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", errors.New("unsafe destination file")
	}
	f, err := dir.Open(name)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	return digest(f)
}

func (a app) save(root *os.Root, it item) (bool, error) {
	src, err := os.OpenFile(it.src, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return false, err
	}
	defer func() { _ = src.Close() }()
	same := func() bool {
		st, e := src.Stat()
		return e == nil && it.matches(st)
	}
	if !same() {
		return false, errors.New("source changed")
	}
	hash, err := digest(src)
	if err != nil {
		return false, err
	}
	if match, e := a.legacyMatch(root, it, hash); e != nil {
		return false, e
	} else if match {
		if !same() {
			return false, errors.New("source changed")
		}
		return false, nil
	}
	dir, err := a.directory(root, filepath.Dir(it.rel))
	if err != nil {
		return false, err
	}
	defer func() { _ = dir.Close() }()
	name := filepath.Base(it.rel)
	ext := filepath.Ext(name)
	for i := 0; ; i++ {
		got, e := existing(dir, name)
		if errors.Is(e, os.ErrNotExist) {
			break
		}
		if e != nil {
			return false, e
		}
		if got == hash && same() {
			return false, clearPartial(dir, partName(name, hash), src)
		}
		if i > 0 {
			return false, errors.New("conflict path occupied")
		}
		name = strings.TrimSuffix(name, ext) + "-" + hash + ext
	}
	if _, err = src.Seek(0, 0); err != nil {
		return false, err
	}
	tmp := partName(name, hash)
	if err = clearPartial(dir, tmp, src); err != nil {
		return false, err
	}
	f, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return false, err
	}
	defer func() { _ = dir.Remove(tmp) }()
	n, err := io.Copy(f, src)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return false, err
	}
	if n != it.info.Size() || !same() {
		return false, errors.New("source changed during copy")
	}
	if a.cfg.Behavior.Verify {
		if err = verifyTemp(dir, tmp, hash); err != nil {
			return false, err
		}
	}
	if err = publish(dir, tmp, name); errors.Is(err, syscall.ENOTSUP) {
		err = exclusiveCopy(dir, tmp, name, hash)
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func verifyTemp(dir *os.Root, tmp, want string) error {
	got, err := existing(dir, tmp)
	if err != nil {
		return err
	}
	if got != want {
		return errors.New("SHA256 mismatch")
	}
	return nil
}

func validateMount(c config, fs, mount, from string) error {
	if mount != c.NAS.Mountpoint {
		return errOffline
	}
	if fs != "smbfs" || !sameShare(c.NAS.URL, from) {
		return errors.New("unexpected SMB mount")
	}
	return nil
}

// Some SMB mounts reject both exclusive rename and hard links.
// Create the destination exclusively and verify it after closing it.
// Never remove a name that has since been replaced by another writer.
func exclusiveCopy(dir *os.Root, tmp, name, want string) error {
	in, err := dir.Open(tmp)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	created, err := out.Stat()
	if err == nil {
		_, err = io.Copy(out, in)
	}
	if err == nil {
		err = out.Sync()
	}
	err = errors.Join(err, out.Close())
	if err == nil {
		var got string
		got, err = existing(dir, name)
		if err == nil && got != want {
			err = errors.New("destination SHA256 mismatch")
		}
	}
	if err != nil && created != nil {
		if current, e := dir.Lstat(name); e == nil && os.SameFile(created, current) {
			err = errors.Join(err, dir.Remove(name))
		}
	}
	return err
}
