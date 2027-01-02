package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIndependentMenuJobs(t *testing.T) {
	now := time.Unix(1000, 0)
	card := progress{Ejected: true, State: "SD取込済み", Done: 3, Total: 3, Transfer: Transfer{UpdatedUnix: 998}}
	nas := progress{State: "待機中"}
	m := menuJobs(card, nas, true, now)
	if m.Card.State != "取り出し済み" || m.CardBusy || m.NASBusy || !strings.Contains(m.NAS.State, "待ち") || !strings.Contains(m.Detail, "初期化") {
		t.Fatal(m)
	}
	nas = progress{State: "転送中", Total: 3, Done: 1, Transfer: Transfer{Phase: "コピー", FileName: "video.mp4", PhaseTotal: 18, PhaseDone: 9, UpdatedUnix: 1000}}
	m = menuJobs(card, nas, true, now)
	if !m.NASBusy || m.CardBusy || m.Display.Name != "video.mp4" || m.Display.Percent != "50%" || strings.Contains(m.Detail, "抜かない") {
		t.Fatal(m)
	}
	card = progress{State: "転送中", Total: 1, Transfer: Transfer{Phase: "Macへコピー", FileName: "next.JPG", PhaseTotal: 10}}
	m = menuJobs(card, nas, true, now)
	if !m.CardBusy || !m.NASBusy || m.Display.Name != "next.JPG" || !strings.Contains(m.Detail, "抜かない") {
		t.Fatal(m)
	}
	nas = progress{State: "保留", Reason: "offline"}
	m = menuJobs(card, nas, true, now)
	if m.NAS.Reason != "offline" || !m.CardBusy || m.NASBusy {
		t.Fatal(m)
	}
	card = progress{State: "SD取込済み"}
	m = menuJobs(card, nas, true, now)
	if !strings.Contains(m.Detail, "offline") || m.CardBusy {
		t.Fatal(m)
	}
	nas = progress{State: "完了", Done: 3, Total: 3}
	m = menuJobs(card, nas, true, now)
	if m.NAS.State == "完了" {
		t.Fatal("stale completion while queued")
	}
	m = menuJobs(card, nas, false, now)
	if m.NAS.State != "完了" || m.Display.Name != "" || m.CardBusy || m.NASBusy {
		t.Fatal(m)
	}
}

func TestLegacyImportInMenu(t *testing.T) {
	m := menuJobs(progress{State: "転送中", Total: 16, Transfer: Transfer{Phase: "コピー", FileName: "clip.mp4", PhaseTotal: 10}}, progress{State: "待機中"}, false, time.Now())
	if !m.CardBusy || m.NASBusy || m.Display.Name != "clip.mp4" || m.Card.State != "NAS に直接転送中" {
		t.Fatal(m)
	}
}

func TestQueueVisible(t *testing.T) {
	root := t.TempDir()
	if hasQueuedMedia(root) {
		t.Fatal("new install")
	}
	if err := os.Mkdir(filepath.Join(root, "queue"), 0700); err != nil {
		t.Fatal(err)
	}
	if hasQueuedMedia(root) {
		t.Fatal("empty queue")
	}
	put(t, filepath.Join(root, "queue", "batch.json"), "{}")
	if !hasQueuedMedia(root) {
		t.Fatal("job hidden")
	}
}
