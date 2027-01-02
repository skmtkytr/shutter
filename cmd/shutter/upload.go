package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

type originalInfo struct {
	os.FileInfo
	modified time.Time
	stat     syscall.Stat_t
}

func (i originalInfo) ModTime() time.Time { return i.modified }
func (i originalInfo) Sys() any           { return &i.stat }
func (t fileTimes) restore(st os.FileInfo) os.FileInfo {
	s := *st.Sys().(*syscall.Stat_t)
	restoreBirth(&s, t.Birth)
	return originalInfo{st, time.Unix(0, t.Modified), s}
}

func (a app) upload() (err error) {
	// The option controls new imports. Finish any batches already queued.
	if !hasQueuedMedia(a.stageDir) {
		return nil
	}
	if err = prepareStage(a.stageDir); err != nil {
		return err
	}
	writer, err := lock(a.stageDir)
	if err != nil {
		return err
	}
	defer func() { _ = writer.Close() }()
	jobs, err := a.queue()
	if err == nil && len(jobs) == 0 {
		return nil
	}
	prior := readUpload(a.dir, a.stageDir)
	p := &transferMeter{progress: progress{State: "確認中", PID: os.Getpid()}, now: time.Now, emit: func(s progress) {
		if e := s.writeUpload(a.dir); e != nil {
			fmt.Fprintln(os.Stderr, "upload progress:", e)
		}
	}}
	a.meter = p
	defer func() {
		p.clearPass()
		p.batchEnd = time.Time{}
		p.State = "完了"
		if err != nil {
			p.State, p.Reason = "保留", err.Error()
		}
		p.report(true)
		msg := fmt.Sprintf("NAS転送%s 対象 %d 件、照合済み %d 件、新規 %d 件", p.State, p.Total, p.Done, p.Copied)
		fmt.Println(msg)
		repeat := p.State == "保留" && prior.State == p.State && prior.Reason == p.Reason && prior.Total == p.Total && prior.Done == p.Done
		if a.cfg.Behavior.Notify && !repeat {
			a.notify(msg)
		}
	}()
	if err != nil {
		return err
	}
	for _, b := range jobs {
		p.Total += len(b.Files)
		for _, q := range b.Files {
			p.TotalBytes += q.Source.Size
		}
	}
	p.report(true)
	root, err := a.share()
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	p.State = "転送中"
	p.startBatch(p.now())
	p.report(true)
	for _, b := range jobs {
		if err = a.uploadBatch(root, b); err != nil {
			return fmt.Errorf("batch %s: %w", b.ID, err)
		}
	}
	return nil
}

func (a app) uploadBatch(root *os.Root, b batch) error {
	next, path := a.catalogFor(b.UUID)
	if path != "" {
		if old := next.load(path); old != nil {
			next.Files = old
		}
	}
	p := a.meter
	before := p.Copied
	addedFiles := make(map[string][]string)
	targets := make(map[string]stamp)
	for _, q := range b.Files {
		st, err := q.stat()
		if err != nil {
			return err
		}
		it := item{src: filepath.Join(b.Card, q.Key), rel: q.Planned, info: st}
		p.FileName = filepath.Base(q.Key)
		var verified verification
		a.staged, a.verified = &q, &verified
		added, err := a.save(root, it)
		if err != nil {
			return fmt.Errorf("%s: %w", q.Key, err)
		}
		if added {
			got, st, e := a.digestAt(root, verified.Path, "最終照合")
			if e != nil {
				return e
			}
			if got != q.Hash || !singleFile(st) || metadata(st).Inode != verified.Target.Inode {
				return errors.New("published NAS file changed")
			}
			verified.Target = metadata(st)
		}
		if verified.SHA256 != q.Hash || verified.Target.Size != q.Source.Size {
			return errors.New("unverified NAS copy")
		}
		targets[verified.Path] = verified.Target
		if path != "" {
			next.Files[q.Key] = record{verified, q.Planned, q.Source, q.Sidecar}
		}
		if added {
			p.Copied++
			parent := filepath.Dir(verified.Path)
			addedFiles[parent] = append(addedFiles[parent], q.Key)
		}
		p.Done++
		p.CompletedBytes += q.Source.Size
		p.completedAt(p.now())
		p.clearPass()
	}
	p.Phase = "最終照合"
	p.report(false)
	// A later copy may have outlived an earlier verified destination.
	for name, want := range targets {
		st, e := root.Lstat(name)
		if e != nil || !singleFile(st) || metadata(st) != want {
			return fmt.Errorf("NAS destination changed: %s", name)
		}
	}
	if err := a.check(root); err != nil {
		return err
	}
	if err := a.checkBatch(b); err != nil {
		return err
	}
	var err error
	if path != "" {
		a.refreshPublished(root, next, addedFiles)
		if err = next.write(path); err != nil {
			return err
		}
		if err = syncPath(path); err != nil {
			return err
		}
	}
	if err = a.record(len(b.Files), p.Copied-before); err != nil {
		return err
	}
	if err = syncPath(filepath.Join(a.dir, "history.log")); err != nil {
		return err
	}
	if err = syncPath(a.dir); err != nil {
		return err
	}
	return a.retire(b)
}
