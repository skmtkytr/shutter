package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTransferRateAndReset(t *testing.T) {
	now := time.Now()
	var snapshots []progress
	m := transferMeter{
		progress: progress{State: "転送中", Transfer: Transfer{FileName: "clip.MP4", TotalBytes: 12 << 30, CompletedBytes: 3 << 30}},
		now:      func() time.Time { return now },
		emit:     func(p progress) { snapshots = append(snapshots, p) },
	}
	m.begin("コピー", 9<<30)
	now = now.Add(100 * time.Millisecond)
	m.advance(1 << 30)
	if m.RateBPS != 0 || m.ETASeconds != 0 || len(snapshots) != 1 {
		t.Fatal(m.progress, snapshots)
	}
	now = now.Add(900 * time.Millisecond)
	m.advance(4 << 30)
	p := snapshots[len(snapshots)-1]
	if p.PhaseDone != 5<<30 || p.PhaseTotal != 9<<30 || p.RateBPS != 5<<30 || p.ETASeconds != 1 || p.UpdatedUnix != now.Unix() {
		t.Fatal(p)
	}
	data, err := json.Marshal(p)
	if err != nil || !strings.Contains(string(data), `"PhaseDone":5368709120`) {
		t.Fatal(string(data), err)
	}
	now = now.Add(2 * time.Second)
	m.advance(1 << 30)
	if m.RateBPS <= 1<<29 || m.RateBPS >= 5<<30 || m.ETASeconds < 1 {
		t.Fatal(m.progress)
	}
	m.begin("コピー照合", 9<<30)
	if m.PhaseDone != 0 || m.RateBPS != 0 || m.ETASeconds != 0 || m.CompletedBytes != 3<<30 || m.TotalBytes != 12<<30 {
		t.Fatal(m.progress)
	}
}

func TestTransferPasses(t *testing.T) {
	a, src, dst, _ := cacheFixture(t)
	a.hashFile = nil
	data := strings.Repeat("abcdefg", 400000)
	put(t, src, data)
	put(t, dst, "conflict")
	put(t, filepath.Join(a.cfg.NAS.Mountpoint, "photos/100/A.JPG"), strings.Repeat("x", len(data)))
	st, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	root, err := a.share()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	now := time.Now()
	var snapshots []progress
	a.meter = &transferMeter{
		progress: progress{State: "転送中", Total: 1, Transfer: Transfer{TotalBytes: st.Size(), FileName: "A.JPG"}},
		now:      func() time.Time { now = now.Add(time.Second); return now },
		emit:     func(p progress) { snapshots = append(snapshots, p) },
	}
	it := item{src, "photos/20270102/A.JPG", st}
	if added, e := a.save(root, it); e != nil || !added {
		t.Fatal(added, e)
	}
	check := func(phase string, size int64) {
		t.Helper()
		var partial, full bool
		for _, p := range snapshots {
			if p.Phase != phase || p.PhaseTotal != size {
				continue
			}
			if p.PhaseDone > size || p.CompletedBytes != 0 || p.FileName != "A.JPG" || p.Done != 0 || p.State != "転送中" {
				t.Fatal(p)
			}
			partial = partial || (p.PhaseDone > 0 && p.PhaseDone < size && p.RateBPS > 0 && p.ETASeconds > 0)
			full = full || (p.PhaseDone == size && p.ETASeconds == 0)
		}
		if !full || (size == st.Size() && !partial) {
			t.Fatalf("%s (%d) partial=%t full=%t", phase, size, partial, full)
		}
	}
	check("SD読み込み", st.Size())
	check("保存済み照合", st.Size())
	check("保存済み照合", int64(len("conflict")))
	check("コピー", st.Size())
	check("コピー照合", st.Size())

	snapshots = nil
	put(t, filepath.Join(a.cfg.NAS.Mountpoint, "stage"), data)
	hash, err := digest(strings.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if err = a.exclusiveCopy(root, "stage", "final", hash, st); err != nil {
		t.Fatal(err)
	}
	check("保存処理", st.Size())
	check("最終照合", st.Size())
}

func TestTransferImport(t *testing.T) {
	a, src, _, run := cacheFixture(t)
	a.cfg.Behavior.Eject = true
	a.eject = func(string) error { return nil }
	run(false, 1, 1)
	put(t, filepath.Join(filepath.Dir(src), "B.JPG"), "second")
	a.hashFile = func(f *os.File) (string, error) {
		p := readProgress(a.dir)
		if p.State != "転送中" || p.Phase != "SD読み込み" || p.FileName != "B.JPG" || p.Done != 1 || p.Cached != 1 || p.CompletedBytes != 5 || p.TotalBytes != 11 || p.PhaseTotal != 6 {
			t.Fatal(p)
		}
		return digest(f)
	}
	a.eject = func(string) error {
		p := readProgress(a.dir)
		if p.State != "転送中" || p.Phase != "取り出し" || p.FileName != "" || p.PhaseTotal != 0 || p.Done != 2 || p.CompletedBytes != 11 {
			t.Fatal(p)
		}
		return nil
	}
	if err := a.run(false); err != nil {
		t.Fatal(err)
	}
	p := readProgress(a.dir)
	if p.State != "完了" || p.Done != 2 || p.Total != 2 || p.Copied != 1 || p.Cached != 1 || p.CompletedBytes != 11 || p.TotalBytes != 11 || p.UpdatedUnix == 0 {
		t.Fatal(p)
	}
	if p.Transfer != (Transfer{CompletedBytes: 11, TotalBytes: 11, UpdatedUnix: p.UpdatedUnix}) {
		t.Fatal(p)
	}
}

func TestTransferFailedAndInterrupted(t *testing.T) {
	a, src, _, run := cacheFixture(t)
	run(false, 1, 1)
	put(t, filepath.Join(filepath.Dir(src), "B.JPG"), "second")
	a.hashFile = func(*os.File) (string, error) { return "", io.ErrUnexpectedEOF }
	if err := a.run(false); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		p := readProgress(a.dir)
		if p.State != "保留" || p.Done != 1 || p.Cached != 1 || p.Copied != 0 || p.Reason == "" ||
			p.Transfer != (Transfer{CompletedBytes: 5, TotalBytes: 11, UpdatedUnix: p.UpdatedUnix}) {
			t.Fatal(p)
		}
	}
	check()
	p := readProgress(a.dir)
	p.State, p.Reason = "転送中", ""
	p.FileName, p.Phase = "B.JPG", "コピー"
	p.PhaseDone, p.PhaseTotal, p.RateBPS, p.ETASeconds = 3, 6, 2, 2
	if err := p.write(a.dir); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestTransferTinyFiles(t *testing.T) {
	now := time.Now()
	writes := 0
	m := transferMeter{
		now:  func() time.Time { return now },
		emit: func(progress) { writes++ },
	}
	for range 1000 {
		m.begin("SD読み込み", 5)
		m.advance(5)
		m.begin("コピー", 5)
		m.advance(5)
		m.clearPass()
		m.Done++
		now = now.Add(time.Millisecond)
	}
	if writes == 0 || writes > 4 {
		t.Fatal(writes)
	}
}

type shortTransferWriter struct{ err error }

func (w shortTransferWriter) Write([]byte) (int, error) { return 2, w.err }

func TestTransferShortWrite(t *testing.T) {
	m := transferMeter{now: time.Now, emit: func(progress) {}}
	for _, err := range []error{nil, os.ErrPermission} {
		m.begin("コピー", 6)
		n, got := m.copy(shortTransferWriter{err}, strings.NewReader("abcdef"))
		if err == nil {
			err = io.ErrShortWrite
		}
		if !errors.Is(got, err) || n != 2 || m.PhaseDone != 2 || m.CompletedBytes != 0 {
			t.Fatal(got, n, m.progress)
		}
	}
}
