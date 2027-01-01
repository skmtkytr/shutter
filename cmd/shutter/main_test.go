package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func put(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

const sample = `[camera]
models=["ILCE-7CM2"]
[nas]
url="smb://camera._smb._tcp.local/media"
mountpoint="/Volumes/media"
[import]
photos="photos"
videos="videos"
date_format="20060102"
[behavior]
verify=true
auto_eject=true
notify=true
`

func TestConfig(t *testing.T) {
	for _, bad := range []string{"../photos", "/tmp/out", ".", "photos/../out"} {
		if _, err := parse([]byte(strings.Replace(sample, "photos\"", bad+"\"", 1))); err == nil {
			t.Fatal(bad)
		}
	}
	c, err := parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"//user@other/media", "//camera._smb._tcp.local/other", "//camera._smb._tcp.local/media/sub"} {
		if sameShare(c.NAS.URL, s) {
			t.Fatal(s)
		}
	}
	if !sameShare(c.NAS.URL, "//user@CAMERA._smb._tcp.local/media") {
		t.Fatal("SMB")
	}
}

func TestCard(t *testing.T) {
	d := disk{Internal: true, Removable: true, BusProtocol: "Secure Digital", Whole: true, DeviceIdentifier: "disk4"}
	if !d.sd() {
		t.Fatal(d)
	}
	d.BusProtocol = "USB"
	if d.sd() {
		t.Fatal("USB")
	}
	d.BusProtocol = "Secure Digital"
	d.Internal = false
	if d.sd() {
		t.Fatal("external")
	}
}

func TestCardFromDiskInfo(t *testing.T) {
	var d disk
	if err := json.Unmarshal([]byte(`{"DeviceIdentifier":"disk4","Internal":true,"RemovableMedia":true,"WholeDisk":true,"BusProtocol":"Secure Digital"}`), &d); err != nil {
		t.Fatal(err)
	}
	if !d.sd() {
		t.Fatalf("internal SD rejected: %+v", d)
	}
	if err := json.Unmarshal([]byte(`{"WholeDisk":false}`), &d); err != nil || d.sd() {
		t.Fatalf("partition accepted: %+v, %v", d, err)
	}
}

func TestVideoWithoutZoneIsHeld(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c, err := parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	card := filepath.Join(dir, "card")
	clip := filepath.Join(card, "PRIVATE/M4ROOT/CLIP/C0001")
	put(t, clip+".MP4", "video")
	put(t, clip+"M01.XML", `<NonRealTimeMeta><Device modelName="ILCE-7CM2"/></NonRealTimeMeta>`)
	c.NAS.Mountpoint = filepath.Join(dir, "share")
	for _, tag := range []string{"DateTimeOriginal", "CreationDate", "CreateDate", "MediaCreateDate"} {
		t.Run(tag, func(t *testing.T) {
			var message string
			a := app{cfg: c, dir: dir, card: func() (volume, error) { return volume{card, "disk4"}, nil },
				exif: func(string) ([]byte, error) {
					return fmt.Appendf(nil, `[{"%s":"2027:01:01 23:00:00"}]`, tag), nil
				},
				connect: func() error { t.Fatal("unexpected mount"); return nil },
				eject:   func(string) error { t.Fatal("unexpected eject"); return nil },
				notify:  func(s string) { message = s }}
			if err := a.run(false); err == nil || !strings.Contains(message, "保留") {
				t.Fatal(err, message)
			}
		})
	}
}

func TestVideoCaptureDay(t *testing.T) {
	c, err := parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	clip := filepath.Join(t.TempDir(), "C0001")
	a := app{cfg: c, exif: func(string) ([]byte, error) {
		return []byte(`[{"Model":"ILCE-7CM2","DateTimeOriginal":"2027:01:01 23:00:00","CreationDate":"2027:01:02 08:00:00+09:00"}]`), nil
	}}
	if d, err := a.capture(clip+".MP4", true); err != nil || d.Format(c.Import.Layout) != "20270102" {
		t.Fatal(d, err)
	}
	put(t, clip+"M01.XML", `<NonRealTimeMeta><CreationDate value="2027-02-30T00:00:00+09:00"/></NonRealTimeMeta>`)
	if _, err := a.capture(clip+".MP4", true); err == nil {
		t.Fatal("invalid sidecar date ignored")
	}
}

func TestFinderMetadata(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"DCIM/.DS_Store", "PRIVATE/M4ROOT/CLIP/.DS_Store", "PRIVATE/M4ROOT/CLIP/C0001.MP4"} {
		put(t, filepath.Join(dir, path), "data")
	}
	items, err := media(dir)
	if err != nil || len(items) != 1 || filepath.Base(items[0].src) != "C0001.MP4" {
		t.Fatal(items, err)
	}
	put(t, filepath.Join(dir, "PRIVATE/M4ROOT/CLIP/other.DS_Store"), "unknown")
	if _, err := media(dir); err == nil {
		t.Fatal("unknown clip ignored")
	}
}

func TestRetryInterruptedCopy(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "C0001.MP4")
	put(t, src, "video")
	info, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	it := item{src: src, rel: "videos/20270102/C0001.MP4", info: info}
	dest := filepath.Join(dir, filepath.Dir(it.rel))
	part := filepath.Join(dest, partName("C0001.MP4", fmt.Sprintf("%x", sha256.Sum256([]byte("video")))))
	other := filepath.Join(dest, ".shutter-unrelated.part")
	put(t, other, "vid")
	put(t, part, "vid")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	a := app{inspect: func(*os.File) error { return nil }}
	a.cfg.Behavior.Verify = true
	if added, err := a.save(root, it); err != nil || !added {
		t.Fatal(added, err)
	}
	if _, err := os.Lstat(part); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("interrupted file remains: %v", err)
	}
	if data, err := root.ReadFile(it.rel); err != nil || string(data) != "video" {
		t.Fatal(string(data), err)
	}
	if data, err := os.ReadFile(other); err != nil || string(data) != "vid" {
		t.Fatal("unrelated part changed", err)
	}
	put(t, part, "video")
	if added, err := a.save(root, it); err != nil || added {
		t.Fatal(added, err)
	}
	if _, err := os.Lstat(part); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("published file still has a partial copy: %v", err)
	}
	if err := os.Symlink(other, part); err != nil {
		t.Fatal(err)
	}
	if _, err := a.save(root, it); err == nil {
		t.Fatal("accepted partial symlink")
	}
	if target, err := os.Readlink(part); err != nil || target != other {
		t.Fatal("symlink changed", err)
	}
	if err := os.Remove(part); err != nil {
		t.Fatal(err)
	}
	put(t, part, "xyz")
	if _, err := a.save(root, it); err == nil {
		t.Fatal("accepted unrelated content")
	}
	if data, err := os.ReadFile(part); err != nil || string(data) != "xyz" {
		t.Fatal("unrelated content changed", err)
	}
}

func TestImport(t *testing.T) {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	card := filepath.Join(dir, "card")
	dest := filepath.Join(dir, "share")
	src := filepath.Join(card, "DCIM/100/IMG.ARW")
	clip := filepath.Join(card, "PRIVATE/M4ROOT/CLIP/C0001.MP4")
	put(t, src, "original")
	put(t, clip, "video")
	put(t, strings.TrimSuffix(clip, ".MP4")+"M01.XML", `<NonRealTimeMeta><CreationDate value="2026-12-31T23:59:00-08:00"/><Device manufacturer="Sony" modelName="ILCE-7CM2"/></NonRealTimeMeta>`)
	original := filepath.Join(dest, "photos/20270101/IMG.ARW")
	put(t, original, "existing")
	c, err := parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	c.NAS.Mountpoint = dest
	unknown := true
	ejected, connected, notified := 0, 0, 0
	a := app{cfg: c, dir: dir, card: func() (volume, error) { return volume{card, "disk4"}, nil },
		inspect: func(f *os.File) error { return nil },
		connect: func() error { connected++; return nil },
		notify:  func(string) { notified++ }, eject: func(string) error { ejected++; return nil },
		exif: func(p string) ([]byte, error) {
			if strings.HasSuffix(p, "MP4") || unknown {
				return []byte("[{}]"), nil
			}
			return []byte(`[{"Make":"SONY","Model":"ILCE-7CM2","DateTimeOriginal":"2027:01:01 00:01:02+09:00"}]`), nil
		}}
	if err := a.run(false); err == nil || ejected != 0 || notified != 1 {
		t.Fatal(err, ejected, notified)
	}
	unknown = false
	if err := a.run(true); err != nil || ejected != 0 || connected != 0 || notified != 1 {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "videos")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	for range 2 {
		if err := a.run(false); err != nil {
			t.Fatal(err)
		}
	}
	if ejected != 2 {
		t.Fatal(ejected)
	}
	for p, want := range map[string]string{src: "original", original: "existing", filepath.Join(dest, "videos/20261231/C0001.MP4"): "video"} {
		b, err := os.ReadFile(p)
		if err != nil || string(b) != want {
			t.Fatal(p, err, string(b))
		}
	}
	files, _ := os.ReadDir(filepath.Dir(original))
	if len(files) != 2 {
		t.Fatal(files)
	}
	for _, f := range files {
		if f.Name() != "IMG.ARW" {
			b, _ := os.ReadFile(filepath.Join(filepath.Dir(original), f.Name()))
			if string(b) != "original" {
				t.Fatal(f)
			}
		}
	}
	a.inspect = func(*os.File) error { return errors.New("wrong share") }
	if err := a.run(false); err == nil || connected != 0 || ejected != 2 {
		t.Fatal(err)
	}
}

func TestSafety(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	l, err := lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if second, e := lock(dir); e == nil {
		_ = second.Close()
		t.Fatal("second import acquired lock")
	}
	_ = l.Close()
	c, err := parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	c.NAS.Mountpoint = filepath.Join(dir, "share")
	a := app{cfg: c, dir: dir, inspect: func(*os.File) error { return nil }, connect: func() error { t.Fatal("unexpected mount"); return nil }}
	if err = os.Symlink("missing", c.NAS.Mountpoint); err != nil {
		t.Fatal(err)
	}
	if _, err = a.share(); err == nil {
		t.Fatal("dangling symlink")
	}
}

func TestPublish(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "part"), "new")
	put(t, filepath.Join(dir, "final"), "old")
	r, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if err = publish(r, "part", "final"); err == nil {
		t.Fatal("overwritten")
	}
	b, err := r.ReadFile("final")
	if err != nil || string(b) != "old" {
		t.Fatal(err)
	}
	if err = r.Symlink("final", "link"); err != nil {
		t.Fatal(err)
	}
	if _, err = existing(r, "link"); err == nil {
		t.Fatal("followed file link")
	}
	if err = r.Symlink(".", "photos"); err != nil {
		t.Fatal(err)
	}
	if _, err = (app{}).directory(r, "photos/20270101"); err == nil {
		t.Fatal("followed folder link")
	}
}

func TestChangedBeforeEject(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c, err := parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	c.NAS.Mountpoint = filepath.Join(dir, "share")
	card := filepath.Join(dir, "card")
	put(t, filepath.Join(card, "DCIM/A.HIF"), "photo")
	connected := 0
	a := app{cfg: c, dir: dir, card: func() (volume, error) { return volume{card, "disk4"}, nil },
		connect: func() error { connected++; return os.Mkdir(c.NAS.Mountpoint, 0700) },
		inspect: func(*os.File) error { return nil },
		exif: func(string) ([]byte, error) {
			put(t, filepath.Join(card, "DCIM/B.jpg"), "late")
			return []byte(`[{"Model":"ILCE-7CM2","CreateDate":"2027:01:02 15:00:00"}]`), nil
		},
		notify: func(string) {}, eject: func(string) error { t.Fatal("card changed"); return nil }}
	if err = a.run(false); err == nil || connected != 1 {
		t.Fatal(err, connected)
	}
}

func TestRejectedMetadata(t *testing.T) {
	c, err := parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{`[]`, `[{"Model":"ILCE-7CM2"}]`, `[{"Model":"other","CreateDate":"2027:01:02 15:00:00"}]`, `[{"Model":"ILCE-7CM2","CreateDate":"2027:02:29 15:00:00"}]`} {
		a := app{cfg: c, exif: func(string) ([]byte, error) { return []byte(data), nil }}
		if _, err = a.capture("image.jpg", false); err == nil {
			t.Fatal(data)
		}
	}
}

func TestOfflineRetryAndHistory(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c, err := parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	c.NAS.Mountpoint = filepath.Join(dir, "share")
	c.Behavior.Notify = false
	c.Behavior.Eject = false
	card := filepath.Join(dir, "card")
	put(t, filepath.Join(card, "DCIM/A.heif"), "photo")
	put(t, filepath.Join(card, "DCIM/B.jpeg"), "photo2")
	connected := 0
	a := app{cfg: c, dir: dir, card: func() (volume, error) { return volume{card, "disk4"}, nil },
		connect: func() error { connected++; return os.Mkdir(c.NAS.Mountpoint, 0700) },
		inspect: func(*os.File) error { return errOffline },
		exif: func(string) ([]byte, error) {
			return []byte(`[{"Model":"ILCE-7CM2","CreateDate":"2027:01:02 15:00:00"}]`), nil
		}}
	if err = a.run(true); err != nil || connected != 0 {
		t.Fatal(err)
	}
	if err = a.run(false); !errors.Is(err, errOffline) || connected != 1 {
		t.Fatal(err)
	}
	if files, e := os.ReadDir(c.NAS.Mountpoint); e != nil || len(files) != 0 {
		t.Fatal(files, e)
	}
	a.inspect = func(*os.File) error { return nil }
	dest := filepath.Join(c.NAS.Mountpoint, "photos/20270102")
	if err = os.MkdirAll(dest, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink("missing", filepath.Join(dest, "B.jpeg")); err != nil {
		t.Fatal(err)
	}
	if err = a.run(false); err == nil {
		t.Fatal("symlink accepted")
	}
	if err = os.Remove(filepath.Join(dest, "B.jpeg")); err != nil {
		t.Fatal(err)
	}
	if err = a.run(false); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "history.log"))
	if err != nil || !strings.Contains(string(b), "total=2 copied=1") {
		t.Fatal(string(b), err)
	}
}

func TestBadURL(t *testing.T) {
	for _, bad := range []string{"._smb._tcp.local/media", "user@camera._smb._tcp.local/media", "camera._smb._tcp.local/media%2Fmore", "camera._smb._tcp.local/media?x"} {
		if _, err := parse([]byte(strings.Replace(sample, "camera._smb._tcp.local/media", bad, 1))); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestVerificationRejectsCorruptTemp(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "tmp"), "abc")
	r, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	const want = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	if err = verifyTemp(r, "tmp", want); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(dir, "tmp"), "abd")
	if err = verifyTemp(r, "tmp", want); err == nil {
		t.Fatal("accepted corrupt file")
	}
}

func TestMount(t *testing.T) {
	c, err := parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	const from = "//user@camera._smb._tcp.local/media"
	if err = validateMount(c, "smbfs", "/Volumes/media", from); err != nil {
		t.Fatal(err)
	}
	if err = validateMount(c, "apfs", "/Volumes/media", from); err == nil {
		t.Fatal("local filesystem")
	}
	if err = validateMount(c, "smbfs", "/Volumes/media-1", from); err == nil {
		t.Fatal("wrong directory")
	}
	if err = validateMount(c, "smbfs", "/Volumes/media", from+"2"); err == nil || errors.Is(err, errOffline) {
		t.Fatal("wrong share")
	}
}
