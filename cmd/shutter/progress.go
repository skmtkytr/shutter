package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type progress struct {
	Local, Ejected bool
	Transfer
	State, Reason               string
	Done, Total, Copied, Cached int
	PID                         int
}

func (p progress) write(dir string) error {
	return writeJSON(filepath.Join(dir, "progress.json"), p)
}

func writeJSON(path string, p any) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	err = json.NewEncoder(f).Encode(p)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func readProgress(dir string) progress {
	return readJobProgress(filepath.Join(dir, "progress.json"), dir)
}

func readJobProgress(path, dir string) progress {
	var p progress
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return progress{State: "待機中"}
	}
	if err != nil || json.Unmarshal(b, &p) != nil || p.State == "" {
		return progress{State: "保留", Reason: "進捗を読み込めません"}
	}
	// Only a running importer owns the directory lock. A PID may be reused.
	if p.State == "確認中" || p.State == "転送中" {
		f, e := os.Open(dir)
		if e != nil {
			return progress{State: "保留", Reason: e.Error()}
		}
		e = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
		_ = f.Close()
		if errors.Is(e, syscall.EWOULDBLOCK) {
			return p
		}
		p.clearPass()
		p.State, p.Reason = "保留", "取り込みが中断されました。再実行してください"
	}
	return p
}

func lastHistory(dir string) string {
	f, err := os.Open(filepath.Join(dir, "history.log"))
	if err != nil {
		return "履歴なし"
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return "履歴なし"
	}
	var tail [512]byte
	n, _ := f.ReadAt(tail[:], max(0, st.Size()-int64(len(tail))))
	lines := strings.Split(string(tail[:n]), "\n")
	for i := len(lines) - 2; i >= 0; i-- {
		var stamp string
		var total, copied int
		if _, err := fmt.Sscanf(lines[i], "%s total=%d copied=%d", &stamp, &total, &copied); err != nil {
			continue
		}
		if d, e := time.Parse(time.RFC3339, stamp); e == nil {
			return fmt.Sprintf("%s　対象 %d 件・新規 %d 件", d.Local().Format("2006/01/02 15:04"), total, copied)
		}
	}
	return "履歴なし"
}
