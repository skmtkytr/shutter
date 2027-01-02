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
	"time"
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
	return a.openDirectory(root, path, true)
}

func (a app) openDirectory(root *os.Root, path string, create bool) (*os.Root, error) {
	dir := root
	for _, part := range strings.Split(path, "/") {
		if create {
			if err := dir.Mkdir(part, 0755); err != nil && !errors.Is(err, os.ErrExist) {
				if dir != root {
					_ = dir.Close()
				}
				return nil, err
			}
		}
		st, err := dir.Lstat(part)
		if err != nil || !st.IsDir() {
			if dir != root {
				_ = dir.Close()
			}
			return nil, errors.Join(errors.New("unsafe destination directory"), err)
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
	return (app{}).digest(f)
}

func (a app) digest(f io.Reader) (string, error) {
	h := sha256.New()
	_, err := a.meter.copy(h, f)
	return fmt.Sprintf("%x", h.Sum(nil)), err
}

func partName(name, hash string) string {
	return fmt.Sprintf(".shutter-%x.part", sha256.Sum256([]byte(name+"\x00"+hash)))
}

// Only discard a regular partial copy that matches this source's prefix.
func (a app) clearPartial(dir *os.Root, tmp string, src *os.File) error {
	st, err := dir.Lstat(tmp)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !singleFile(st) {
		return errors.New("unsafe partial file")
	}
	a.meter.begin("SD読み込み", st.Size())
	want, err := a.digest(io.NewSectionReader(src, 0, st.Size()))
	if err != nil {
		return err
	}
	if err := a.verifyTemp(dir, tmp, want); err != nil {
		return err
	}
	return removeCreated(dir, tmp, st)
}

func existing(dir *os.Root, name string) (string, error) {
	hash, _, err := (app{}).checkedDigest(dir, name)
	return hash, err
}

func (a app) fileDigest(f *os.File, phase string, size int64) (string, error) {
	a.meter.begin(phase, size)
	if a.hashFile != nil {
		return a.hashFile(f)
	}
	return a.digest(f)
}

func (a app) checkedDigest(dir *os.Root, name string) (string, os.FileInfo, error) {
	return a.digestAt(dir, name, "保存済み照合")
}

func (a app) digestAt(dir *os.Root, name, phase string) (string, os.FileInfo, error) {
	st, err := dir.Lstat(name)
	if err != nil {
		return "", nil, err
	}
	if !st.Mode().IsRegular() {
		return "", nil, errors.New("unsafe destination file")
	}
	return a.readDigest(dir, name, st, phase)
}

func (a app) readDigest(dir *os.Root, name string, st os.FileInfo, phase string) (string, os.FileInfo, error) {
	f, err := dir.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = f.Close() }()
	if a.inspect != nil {
		if err = a.inspect(f); err != nil {
			return "", nil, err
		}
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(st, opened) {
		return "", nil, errors.New("destination replaced")
	}
	// SMB can report a delayed timestamp update after closing the writer.
	// Accept only a full read bracketed by two identical snapshots.
	for attempt := 0; attempt < 2; attempt++ {
		hash, err := a.fileDigest(f, phase, st.Size())
		if err != nil {
			return "", nil, err
		}
		now, err := dir.Lstat(name)
		if err != nil || !os.SameFile(st, now) || st.Size() != now.Size() {
			return "", nil, errors.New("destination changed")
		}
		if metadata(st) == metadata(now) {
			return hash, now, nil
		}
		if attempt == 0 {
			if _, err = f.Seek(0, io.SeekStart); err != nil {
				return "", nil, err
			}
			st = now
		}
	}
	return "", nil, errors.New("destination changed")
}

func (a app) save(root *os.Root, it item) (bool, error) {
	source, phase := it.src, "SD読み込み"
	if a.staged != nil {
		a.cfg.Behavior.Verify = true
		source, phase = a.staged.data, "Mac照合"
	}
	src, err := os.OpenFile(source, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false, err
	}
	defer func() { _ = src.Close() }()
	physical := it
	if a.staged != nil {
		it.info = a.staged.File.restore(it.info)
	}
	same := func() bool {
		st, e := src.Stat()
		return e == nil && physical.matches(st)
	}
	if !same() {
		return false, errors.New("source changed")
	}
	hash, err := a.fileDigest(src, phase, it.info.Size())
	if err != nil {
		return false, err
	}
	if a.staged != nil && hash != a.staged.Hash {
		return false, errors.New("staged SHA256 mismatch")
	}
	a.meter.begin("保存済み照合", 0)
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
	a.pending = a.pendingTime(it, hash)
	name := filepath.Base(it.rel)
	ext := filepath.Ext(name)
	for i := 0; ; i++ {
		got, st, e := a.checkedDigest(dir, name)
		if errors.Is(e, os.ErrNotExist) {
			break
		}
		if e != nil {
			return false, e
		}
		if got == hash && same() {
			if e := a.clearPartial(dir, partName(name, hash), src); e != nil {
				return false, e
			}
			a.meter.begin("保存処理", 0)
			if e := a.resumeTimes(dir, name, it, hash); e != nil {
				return false, e
			}
			if a.staged != nil && st.ModTime().UnixMicro() != it.info.ModTime().UnixMicro() {
				// A pending timestamp retry can change the verified stamp.
				got, st, e = a.checkedDigest(dir, name)
				if e != nil || got != hash {
					return false, errors.New("resumed file changed")
				}
			}
			if a.verified != nil {
				*a.verified = verification{filepath.Join(filepath.Dir(it.rel), name), hash, metadata(st)}
			}
			return false, nil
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
	created, err := a.preparePart(dir, tmp, src, it, hash, same)
	if err != nil {
		return false, err
	}
	a.meter.begin("保存処理", 0)
	if _, err = statCreated(dir, tmp, created); err != nil {
		return false, err
	}
	if err = a.markPending(created); err != nil {
		return false, err
	}
	if err = publish(dir, tmp, name); errors.Is(err, syscall.ENOTSUP) {
		err = a.exclusiveCopy(dir, tmp, name, hash, it.info)
	} else if err == nil {
		err = a.finishCopy(dir, name, created, it.info, "")
	}
	if err != nil {
		return false, err
	}
	// Deleting the staging file also changes the directory mtime.
	if err = removeCreated(dir, tmp, created); err != nil {
		return false, err
	}
	if err = a.completeFolder(dir, it); err != nil {
		return false, err
	}
	if a.verified != nil && a.cfg.Behavior.Verify {
		a.verified.Path = filepath.Join(filepath.Dir(it.rel), name)
		a.verified.SHA256 = hash
	}
	return true, nil
}

// A prior direct import may have finished writing the entire temporary
// file. Verify it before reuse, even when its length matches.
func (a app) preparePart(dir *os.Root, tmp string, src *os.File, it item, hash string, same func() bool) (os.FileInfo, error) {
	if st, e := dir.Lstat(tmp); e == nil && singleFile(st) && st.Size() == it.info.Size() {
		got, now, e := a.digestAt(dir, tmp, "コピー照合")
		if e != nil {
			return nil, e
		}
		if got != hash || !same() || !singleFile(now) || !os.SameFile(st, now) {
			return nil, errors.New("temporary copy mismatch")
		}
		return now, nil
	}
	if err := a.clearPartial(dir, tmp, src); err != nil {
		return nil, err
	}
	f, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	created, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	defer func() {
		if tmp != "" {
			_ = removeCreated(dir, tmp, created)
		}
	}()
	a.meter.begin("コピー", it.info.Size())
	n, err := a.meter.copy(f, src)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return nil, err
	}
	if n != it.info.Size() || !same() {
		return nil, errors.New("source changed during copy")
	}
	if a.cfg.Behavior.Verify {
		if err = a.verifyTemp(dir, tmp, hash); err != nil {
			return nil, err
		}
	}
	tmp = ""
	return created, nil
}

func (a app) restoreFolderTimes(dir *os.Root, source string) error {
	var original os.FileInfo
	var err error
	if a.staged != nil {
		original, err = dir.Stat(".")
		if err == nil {
			original = a.staged.Folder.restore(original)
		}
	} else {
		original, err = os.Lstat(source)
	}
	if err != nil {
		return err
	}
	if !original.IsDir() {
		return errors.New("source directory changed")
	}
	f, err := dir.Open(".")
	if err != nil {
		return err
	}
	if a.setTimes == nil {
		a.setTimes = setFileTimes
	}
	if err = errors.Join(a.setTimes(f, original), f.Close()); err != nil {
		return err
	}
	st, err := dir.Stat(".")
	if err != nil {
		return err
	}
	if st.ModTime().UnixMicro() != original.ModTime().UnixMicro() {
		return fmt.Errorf("mtime mismatch: got %v, want %v", st.ModTime(), original.ModTime())
	}
	return nil
}

func verifyTemp(dir *os.Root, tmp, want string) error {
	return (app{}).verifyTemp(dir, tmp, want)
}

func (a app) verifyTemp(dir *os.Root, tmp, want string) error {
	// Staging checks use the real digest independently of source and destination hooks.
	got, _, err := (app{meter: a.meter}).digestAt(dir, tmp, "コピー照合")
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
func (a app) exclusiveCopy(dir *os.Root, tmp, name, want string, source os.FileInfo) error {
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
		err = a.markPending(created)
	}
	if err == nil {
		a.meter.begin("保存処理", source.Size())
		_, err = a.meter.copy(out, in)
	}
	if err == nil {
		err = out.Sync()
	}
	err = errors.Join(err, out.Close())
	if err != nil {
		return errors.Join(err, removeCreated(dir, name, created))
	}
	return a.finishCopy(dir, name, created, source, want)
}

func removeCreated(dir *os.Root, name string, created os.FileInfo) error {
	st, err := dir.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if created != nil && singleFile(st) && os.SameFile(created, st) {
		return dir.Remove(name)
	}
	return nil
}

func singleFile(st os.FileInfo) bool {
	return st.Mode().IsRegular() && st.Sys().(*syscall.Stat_t).Nlink == 1
}

func checkCreated(st, created os.FileInfo) error {
	if !singleFile(st) || !os.SameFile(st, created) {
		return errors.New("destination replaced or linked")
	}
	return nil
}

func statCreated(dir *os.Root, name string, created os.FileInfo) (os.FileInfo, error) {
	st, err := dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	return st, checkCreated(st, created)
}

// SMB may replace mtime when the data writer closes. Use a fresh descriptor
// for metadata and read back the final name only after that descriptor closes.
func (a app) finishCopy(dir *os.Root, name string, created, source os.FileInfo, want string) (err error) {
	defer func() {
		if err != nil {
			err = errors.Join(err, removeCreated(dir, name, created))
		}
	}()
	if _, err = statCreated(dir, name, created); err != nil {
		return err
	}
	f, err := dir.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	err = a.verifyAndSetTimes(f, created, source, want)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	st, err := statCreated(dir, name, created)
	if err != nil {
		return err
	}
	if st.ModTime().UnixMicro() != source.ModTime().UnixMicro() {
		return fmt.Errorf("mtime mismatch: got %v, want %v", st.ModTime(), source.ModTime())
	}
	if a.verified != nil {
		a.verified.Target = metadata(st)
	}
	return nil
}

func (a app) verifyAndSetTimes(f *os.File, created, source os.FileInfo, want string) error {
	check := func() error {
		st, err := f.Stat()
		if err != nil {
			return err
		}
		return checkCreated(st, created)
	}
	if err := check(); err != nil {
		return err
	}
	if want != "" {
		got, err := a.fileDigest(f, "最終照合", source.Size())
		if err != nil {
			return err
		}
		if got != want {
			return errors.New("destination SHA256 mismatch")
		}
		if err := check(); err != nil {
			return err
		}
		a.meter.begin("保存処理", 0)
	}
	if a.setTimes == nil {
		a.setTimes = setFileTimes
	}
	return a.setTimes(f, source)
}

func setMtime(f *os.File, mtime time.Time) error {
	tv := syscall.NsecToTimeval(mtime.Truncate(time.Microsecond).UnixNano())
	return syscall.Futimes(int(f.Fd()), []syscall.Timeval{syscall.NsecToTimeval(time.Now().UnixNano()), tv})
}
