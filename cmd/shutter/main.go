package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/pelletier/go-toml/v2"
)

type config struct {
	Camera struct{ Models []string }
	NAS    struct{ URL, Mountpoint string }
	Import struct {
		Photos, Videos string
		Layout         string `toml:"date_format"`
	}
	Behavior struct {
		Verify, Notify bool
		Stage          bool `toml:"stage,omitempty" json:"-"`
		Eject          bool `toml:"auto_eject"`
	}
}

func parse(data []byte) (config, error) {
	var c config
	c.Behavior.Verify = true
	c.Behavior.Notify = true
	c.Import.Layout = "20060102"
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&c); err != nil {
		return c, err
	}
	m := c.NAS.Mountpoint
	if !filepath.IsAbs(m) || filepath.Clean(m) != m || m == "/" {
		return c, errors.New("invalid NAS mountpoint")
	}
	u, err := url.Parse(c.NAS.URL)
	if err != nil || u.Scheme != "smb" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return c, errors.New("invalid NAS URL")
	}
	host, ok := strings.CutSuffix(strings.ToLower(u.Host), "._smb._tcp.local")
	if !ok || host == "" || strings.Count(u.Path, "/") != 1 || !local(strings.TrimPrefix(u.Path, "/")) {
		return c, errors.New("expected smb://HOST._smb._tcp.local/share")
	}
	for _, p := range []*string{&c.Import.Photos, &c.Import.Videos} {
		if filepath.Clean(*p) != *p {
			return c, errors.New("invalid import path")
		}
		if filepath.IsAbs(*p) {
			*p, err = filepath.Rel(m, *p)
		}
		if err != nil || !local(*p) {
			return c, errors.New("import path outside share")
		}
	}
	if len(c.Camera.Models) == 0 || !local(time.Now().Format(c.Import.Layout)) {
		return c, errors.New("invalid models or date_format")
	}
	return c, nil
}

func local(p string) bool { return filepath.IsLocal(p) && p != "." && filepath.Clean(p) == p }

func sameShare(raw, from string) bool {
	u, e := url.Parse(raw)
	v, f := url.Parse(from)
	if e != nil || f != nil || v.Scheme != "" || v.RawQuery != "" || v.Fragment != "" {
		return false
	}
	return strings.EqualFold(u.Host, v.Host) && u.Path == v.Path
}

type volume struct{ path, id string }

type app struct {
	stageDir   string
	freeBytes  func(string) (int64, error)
	staged     *queuedFile
	meter      *transferMeter
	uuid       func(string) string
	fullVerify bool
	fat        bool
	hashFile   func(*os.File) (string, error)
	verified   *verification
	pending    string
	cfg        config
	dir        string
	card       func() (volume, error)
	inspect    func(*os.File) error
	setTimes   func(*os.File, os.FileInfo) error
	connect    func() error
	exif       func(string) ([]byte, error)
	eject      func(string) error
	notify     func(string)
}

func lock(dir string) (*os.File, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("import lock: %w", err)
	}
	return f, nil
}

func (a app) run(dry bool) error {
	err := a.importCard(dry)
	if errors.Is(err, errNoCard) {
		fmt.Println(err)
		return nil
	}
	return err
}

func (a app) importCard(dry bool) (err error) {
	l, err := lock(a.dir)
	if err != nil {
		return err
	}
	defer func() { _ = l.Close() }()
	v, err := a.card()
	if errors.Is(err, errNoCard) {
		return err
	}
	p := &transferMeter{
		progress: progress{PID: os.Getpid()},
		now:      time.Now,
		emit: func(snapshot progress) {
			if !dry {
				if e := snapshot.write(a.dir); e != nil {
					fmt.Fprintln(os.Stderr, "progress:", e)
				}
			}
		},
	}
	a.meter = p
	staged := false
	defer func() {
		state := "完了"
		if staged {
			state = "SD取込済み"
		}
		if err != nil {
			state = "保留"
			p.Reason = err.Error()
		}
		p.clearPass()
		p.batchEnd = time.Time{}
		p.State = state
		p.Ejected = err == nil && !dry && a.cfg.Behavior.Eject
		p.report(true)
		msg := fmt.Sprintf("%s 対象 %d 件、新規 %d 件", state, p.Total, p.Copied)
		if staged && err == nil && a.cfg.Behavior.Eject {
			msg += "、SD取り出し済み"
		}
		if p.Cached > 0 {
			msg += fmt.Sprintf("、検証記録と一致 %d 件", p.Cached)
		}
		if dry {
			fmt.Println("dry-run", msg)
			return
		}
		fmt.Println(msg)
		if a.cfg.Behavior.Notify {
			a.notify(msg)
		}
	}()
	if err != nil {
		return err
	}
	p.State = "確認中"
	p.report(true)
	a.fat = fatCard(v.path)
	next, path := a.catalog(v, dry)
	stage := a.cfg.Behavior.Stage && !dry && !a.fullVerify
	if !dry && a.stageDir != "" {
		if err = prepareStage(a.stageDir); err != nil {
			return err
		}
		if !stage {
			writer, e := lock(a.stageDir)
			if e != nil {
				return e
			}
			defer func() { _ = writer.Close() }()
		}
	}
	if a.fullVerify {
		a.cfg.Behavior.Verify = true
		// Do not reuse old matches if this audit fails or is interrupted.
		if path != "" {
			if err = next.write(path); err != nil {
				return fmt.Errorf("invalidate verification records: %w", err)
			}
		}
	}
	items, err := media(v.path)
	if err != nil {
		return err
	}
	total := len(items)
	if total == 0 {
		return errors.New("no supported media")
	}
	p.Total = total
	for _, it := range items {
		p.TotalBytes += it.info.Size()
	}
	p.report(true)
	sides := make(map[string]sidecarStamp)
	if path != "" || stage {
		for _, it := range items {
			side, e := a.sidecarKey(it.src)
			if e != nil {
				return e
			}
			sides[it.src] = side
		}
	}
	if stage {
		staged, err = a.stage(v, items, next, path, sides)
		if staged || err != nil {
			return err
		}
		writer, e := lock(a.stageDir)
		if e != nil {
			return e
		}
		defer func() { _ = writer.Close() }()
		a.cfg.Behavior.Verify = true
	}
	var root *os.Root
	defer func() {
		if root != nil {
			_ = root.Close()
		}
	}()
	if path != "" && !a.fullVerify {
		if old := next.load(path); len(old) > 0 {
			root, err = a.share()
			if err != nil {
				return err
			}
			err = a.hits(root, v.path, items, old, next, sides, func(size int64) {
				p.Cached++
				p.Done = p.Cached
				p.CompletedBytes += size
				p.report(false)
			})
			if err != nil {
				return err
			}
		}
	}
	misses := make([]item, 0, total-p.Cached)
	for _, it := range items {
		key, _ := filepath.Rel(v.path, it.src)
		if _, ok := next.Files[key]; !ok {
			misses = append(misses, it)
		}
	}
	if err = a.scan(misses, func(i int) {
		p.Done = p.Cached + i
		p.FileName = filepath.Base(misses[i].src)
		p.report(i < 2)
	}); err != nil {
		return err
	}
	if dry {
		for _, it := range misses {
			fmt.Println(it.rel)
		}
		return nil
	}
	p.clearPass()
	p.State, p.Done = "転送中", p.Cached
	p.report(true)
	if root == nil {
		root, err = a.share()
		if err != nil {
			return err
		}
	}
	p.startBatch(p.now())
	newFiles := make(map[string][]string)
	for _, it := range misses {
		p.FileName = filepath.Base(it.src)
		var verified verification
		a.verified = &verified
		added, e := a.save(root, it)
		if e != nil {
			return fmt.Errorf("%s: %w", it.rel, e)
		}
		if added {
			p.Copied++
		}
		if path != "" && verified.Path != "" {
			side, e := a.sidecarKey(it.src)
			if e != nil || side != sides[it.src] {
				return errors.New("sidecar changed")
			}
			key, _ := filepath.Rel(v.path, it.src)
			next.Files[key] = record{verified, it.rel, a.sourceStamp(it.info), side}
			if added {
				parent := filepath.Dir(verified.Path)
				newFiles[parent] = append(newFiles[parent], key)
			}
		}
		p.Done++
		p.CompletedBytes += it.info.Size()
		p.completedAt(p.now())
		p.clearPass()
	}
	p.Phase = "最終照合"
	p.report(true)
	a.refreshPublished(root, next, newFiles)
	if err = a.check(root); err != nil {
		return err
	}
	if a.cfg.Behavior.Eject {
		current, e := a.card()
		if e != nil || current != v || (path != "" && a.uuid(v.path) != next.UUID) || !unchanged(v.path, items) {
			return errors.New("SD changed")
		}
	}
	if path != "" {
		if e := next.write(path); e != nil {
			fmt.Fprintln(os.Stderr, "verification cache:", e)
		}
	}
	if err = a.record(p.Total, p.Copied); err != nil {
		return err
	}
	if a.cfg.Behavior.Eject {
		p.Phase = "取り出し"
		p.report(true)
		return a.eject(v.id)
	}
	return nil
}

func (a app) record(count, copied int) error {
	f, err := os.OpenFile(filepath.Join(a.dir, "history.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(f, "%s total=%d copied=%d\n", time.Now().Format(time.RFC3339), count, copied)
	return errors.Join(err, f.Close())
}

func cli(args []string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(home, ".config/shutter")
	cmd := strings.Join(args, " ")
	switch cmd {
	case "menu":
		return menu(dir)
	case "history":
		b, e := os.ReadFile(filepath.Join(dir, "history.log"))
		if errors.Is(e, os.ErrNotExist) {
			return nil
		}
		fmt.Print(string(b))
		return e
	case "upload", "doctor", "status", "import", "import --dry-run", "import --full-verify":
	default:
		return errors.New("usage: shutter import [--dry-run | --full-verify] | upload | doctor | status | history | menu")
	}
	a, err := loadApp(dir)
	if err != nil {
		return err
	}
	if cmd == "upload" {
		return a.upload()
	}
	if cmd == "doctor" || cmd == "status" {
		if cmd == "doctor" {
			if err = dependencies(); err != nil {
				return err
			}
			fmt.Println("config and tools OK")
		}
		v, e := a.card()
		if e == nil {
			fmt.Println("SD", v.id)
		} else if errors.Is(e, errNoCard) {
			fmt.Println(e)
			e = nil
		}
		f, m := a.openShare()
		if m == nil {
			_ = f.Close()
			fmt.Println("SMB OK")
		}
		return errors.Join(e, m)
	}
	a.fullVerify = cmd == "import --full-verify"
	return a.run(cmd == "import --dry-run")
}

func main() {
	if err := cli(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func loadApp(dir string) (app, error) {
	data, err := os.ReadFile(filepath.Join(dir, "config.toml"))
	if err != nil {
		return app{}, err
	}
	c, err := parse(data)
	if err != nil {
		return app{}, err
	}
	return system(c, dir), nil
}
