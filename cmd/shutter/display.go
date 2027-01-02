package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type transferDisplay struct {
	Name, Index, Amount, Percent, Speed, ETA, Overall, Remaining string
}

func formatSize(n int64) string {
	if n < 1000 {
		return fmt.Sprintf("%d B", max(n, 0))
	}
	v := float64(n)
	for _, unit := range []string{"KB", "MB", "GB", "TB", "PB", "EB"} {
		v /= 1000
		if v < 999.995 {
			return fmt.Sprintf("%.2f %s", v, unit)
		}
	}
	return ""
}

func formatETA(seconds int64) string {
	if seconds < 60 {
		return fmt.Sprintf("%d秒", seconds)
	}
	minutes := 1 + (seconds-1)/60
	if minutes < 60 {
		return fmt.Sprintf("%d分", minutes)
	}
	if minutes%60 == 0 {
		return fmt.Sprintf("%d時間", minutes/60)
	}
	return fmt.Sprintf("%d時間%d分", minutes/60, minutes%60)
}

func display(p progress, now time.Time) transferDisplay {
	var d transferDisplay
	if p.TotalBytes > 0 {
		d.Overall = fmt.Sprintf("%s / %s", formatSize(p.CompletedBytes), formatSize(p.TotalBytes))
	}
	if p.State != "転送中" || p.FileName == "" || p.Phase == "" || p.Done >= p.Total {
		return d
	}
	d.Name = strings.Join(strings.Fields(filepath.Base(p.FileName)), " ")
	if p.BatchETASeconds > 0 && p.BatchETASeconds >= p.ETASeconds && now.Unix()-p.UpdatedUnix <= 10 {
		d.Remaining = "全体の残り 約" + formatETA(p.BatchETASeconds)
	}
	d.Index = fmt.Sprintf("%d / %d 件目", p.Done+1, p.Total)
	if p.PhaseTotal <= 0 {
		return d
	}
	done := min(max(p.PhaseDone, 0), p.PhaseTotal)
	d.Amount = fmt.Sprintf("%s / %s", formatSize(done), formatSize(p.PhaseTotal))
	d.Percent = fmt.Sprintf("%d%%", min(99, int(100*float64(done)/float64(p.PhaseTotal))))
	switch {
	case done == p.PhaseTotal:
		d.Percent = "100%"
		d.ETA = "処理中…"
	case now.Unix()-p.UpdatedUnix > 10:
		d.ETA = "進捗の更新待ち"
	case p.RateBPS <= 0 || p.ETASeconds <= 0:
		d.ETA = "速度を計測中…"
	default:
		d.Speed = fmt.Sprintf("%.1f MB/s", float64(p.RateBPS)/1e6)
		if p.RateBPS < 100000 {
			d.Speed = formatSize(p.RateBPS) + "/s"
		}
		d.ETA = "この工程の残り 約" + formatETA(p.ETASeconds)
	}
	return d
}

// A pre-upgrade importer only reports file counts. Accept optional live
// samples for that exact job and file without touching its progress file.
func withLiveTransfer(p progress, dir string, now time.Time) progress {
	if p.State != "転送中" || p.PID <= 0 || p.Transfer != (Transfer{}) {
		return p
	}
	path := filepath.Join(dir, fmt.Sprintf("live-%d.json", p.PID))
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return p
	}
	defer func() { _ = f.Close() }()
	var sample progress
	if err := json.NewDecoder(io.LimitReader(f, 8192)).Decode(&sample); err != nil {
		return p
	}
	age := now.Unix() - sample.UpdatedUnix
	if sample.PID == p.PID && sample.Done == p.Done && sample.Total == p.Total && sample.State == p.State && age >= 0 && age < 30 {
		p.Transfer = sample.Transfer
	}
	return p
}
