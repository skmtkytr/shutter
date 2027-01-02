package main

import (
	"fmt"
	"time"
)

type jobRow struct {
	State, Counts, Overall, Reason string
	Done, Total                    int
}

type jobSnapshot struct {
	Card, NAS                  jobRow
	CardBusy, NASBusy, Pending bool
	Focus, Detail, History     string
	Transfer
	Display transferDisplay
}

func busy(p progress) bool { return p.State == "確認中" || p.State == "転送中" }

func row(p progress, now time.Time) jobRow {
	r := jobRow{State: p.State, Reason: p.Reason, Done: p.Done, Total: p.Total, Overall: display(p, now).Overall}
	if p.Total != 0 {
		r.Counts = fmt.Sprintf("%d / %d 件", p.Done, p.Total)
		if p.Cached > 0 {
			r.Counts += fmt.Sprintf("　照合済み %d 件", p.Cached)
		} else if p.Copied > 0 {
			r.Counts += fmt.Sprintf("　新規 %d 件", p.Copied)
		}
	}
	return r
}

func menuJobs(card, nas progress, pending bool, now time.Time) jobSnapshot {
	m := jobSnapshot{Card: row(card, now), NAS: row(nas, now), CardBusy: busy(card), NASBusy: busy(nas), Pending: pending}
	if card.Ejected {
		m.Card.State = "取り出し済み"
	} else if card.State == "SD取込済み" {
		m.Card.State = "Mac に保存済み"
	} else if card.State == "転送中" {
		if card.Local {
			m.Card.State = "Mac に取り込み中"
		} else {
			m.Card.State = "NAS に直接転送中"
		}
	}
	if pending && !m.NASBusy && nas.State != "保留" {
		m.NAS = jobRow{State: "送信待ち"}
	}
	if m.CardBusy || m.NASBusy {
		job := card
		m.Focus = "SD"
		if !m.CardBusy {
			job = nas
			m.Focus = "NAS"
		}
		m.Display = display(job, now)
		m.Transfer = job.Transfer
	}
	switch {
	case m.CardBusy:
		m.Detail = "取り出しが完了するまでカードを抜かないでください。"
	case card.State == "保留":
		m.Detail = "SD　" + card.Reason
	case nas.State == "保留":
		m.Detail = "NAS　" + nas.Reason
	case pending || m.NASBusy:
		m.Detail = "NAS への保存が終わるまでカードを初期化しないでください。"
	case card.State == "SD取込済み" && nas.State == "完了":
		m.Detail = "NAS への保存と照合が完了しました。"
	}
	if m.Display.Remaining != "" {
		m.Detail = m.Display.Remaining + "\n" + m.Detail
	}
	return m
}
