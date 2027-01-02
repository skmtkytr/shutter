package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDisplayProgress(t *testing.T) {
	now := time.Unix(1000, 0)
	p := progress{State: "転送中", Total: 16, Transfer: Transfer{
		Phase: "コピー", FileName: "VID_01.mp4", PhaseDone: 2800000000, PhaseTotal: 11200000000,
		TotalBytes: 29173427713, RateBPS: 5600000, ETASeconds: 1500, UpdatedUnix: 999,
	}}
	d := display(p, now)
	if d.Name != "VID_01.mp4" || d.Amount != "2.80 GB / 11.20 GB" || d.Percent != "25%" || d.Speed != "5.6 MB/s" || !strings.Contains(d.ETA, "25分") || d.Index != "1 / 16 件目" {
		t.Fatalf("%+v", d)
	}
	p.BatchETASeconds = 7200
	if display(p, now).Remaining != "全体の残り 約2時間" {
		t.Fatal("missing overall estimate")
	}
	p.UpdatedUnix = 970
	d = display(p, now)
	if d.Speed != "" || d.Remaining != "" || !strings.Contains(d.ETA, "更新待ち") {
		t.Fatal(d)
	}
	p.UpdatedUnix = 1000
	p.PhaseDone = p.PhaseTotal - 1
	if d = display(p, now); d.Percent == "100%" {
		t.Fatal(d)
	}
	p.PhaseDone = p.PhaseTotal
	if d = display(p, now); d.Percent != "100%" || d.Speed != "" {
		t.Fatal(d)
	}
	p.State = "保留"
	if d = display(p, now); d.Amount != "" || d.Name != "" || d.Speed != "" || d.ETA != "" {
		t.Fatal(d)
	}
	p = progress{State: "転送中", Total: 16}
	if d = display(p, now); d.Amount != "" || d.ETA != "" || d.Index != "" {
		t.Fatal(d)
	}
}

func TestDisplayUnits(t *testing.T) {
	for n, want := range map[int64]string{0: "0 B", 640: "640 B", 1234: "1.23 KB", 4321000: "4.32 MB", 11210285996: "11.21 GB", 3200000000000: "3.20 TB"} {
		if got := formatSize(n); got != want {
			t.Error(n, got, want)
		}
	}
	for n, want := range map[int64]string{2: "2秒", 60: "1分", 65: "2分", 3600: "1時間", 5400: "1時間30分"} {
		if got := formatETA(n); got != want {
			t.Error(n, got, want)
		}
	}
}

func TestLegacyTelemetry(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1000, 0)
	original := progress{PID: 42, State: "転送中", Total: 16}
	snapshot := original
	snapshot.Transfer = Transfer{Phase: "コピー", FileName: "clip.mp4", PhaseDone: 1, PhaseTotal: 2, UpdatedUnix: 999}
	path := filepath.Join(dir, "live-42.json")
	if err := writeJSON(path, snapshot); err != nil {
		t.Fatal(err)
	}
	if got := withLiveTransfer(original, dir, now); got != snapshot {
		t.Fatal(got)
	}
	for _, key := range []string{"done", "pid", "total", "stale", "state", "native"} {
		curr := original
		tick := now
		switch key {
		case "done":
			curr.Done++
		case "pid":
			curr.PID++
		case "total":
			curr.Total++
		case "stale":
			tick = tick.Add(time.Minute)
		case "state":
			curr.State = "完了"
		case "native":
			curr.Phase = "SD読み込み"
		}
		if got := withLiveTransfer(curr, dir, tick); got != curr {
			t.Fatal(key, got)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if got := withLiveTransfer(original, dir, now); got != original {
		t.Fatal(got)
	}
}

func TestOverallEstimate(t *testing.T) {
	start := time.Unix(1000, 0)
	m := transferMeter{progress: progress{Transfer: Transfer{TotalBytes: 1500, CompletedBytes: 500}}}
	m.startBatch(start)
	if v := m.batchRemaining(start.Add(time.Minute)); v != 0 {
		t.Fatal(v)
	}
	m.CompletedBytes = 900
	m.completedAt(start.Add(40 * time.Second))
	if v := m.batchRemaining(start.Add(45 * time.Second)); v != 55 {
		t.Fatal(v)
	}
	if v := m.batchRemaining(start.Add(110 * time.Second)); v != 0 {
		t.Fatal(v)
	}
	m.CompletedBytes = 1500
	m.completedAt(start.Add(111 * time.Second))
	if v := m.batchRemaining(start.Add(112 * time.Second)); v != 0 {
		t.Fatal(v)
	}
}
