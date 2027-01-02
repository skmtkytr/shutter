package main

import (
	"io"
	"math"
	"time"
)

type Transfer struct {
	BatchETASeconds                  int64
	Phase, FileName                  string
	PhaseDone, PhaseTotal            int64
	CompletedBytes, TotalBytes       int64
	RateBPS, ETASeconds, UpdatedUnix int64
}

func (t *Transfer) clearPass() {
	t.Phase, t.FileName = "", ""
	t.BatchETASeconds = 0
	t.PhaseDone, t.PhaseTotal, t.RateBPS, t.ETASeconds = 0, 0, 0, 0
}

const progressInterval = 500 * time.Millisecond

// One importer processes all passes serially. Only progress is persisted.
type transferMeter struct {
	batchStart, batchEnd time.Time
	cachedBytes          int64
	progress
	now                func() time.Time
	emit               func(progress)
	started, lastWrite time.Time
	buf                []byte
}

func (m *transferMeter) report(force bool) {
	now := m.now()
	if !force && now.Sub(m.lastWrite) < progressInterval {
		return
	}
	// A cumulative average within this pass smooths short I/O bursts.
	if elapsed := now.Sub(m.started); m.PhaseDone > 0 && elapsed >= progressInterval {
		m.RateBPS = int64(float64(m.PhaseDone) / elapsed.Seconds())
		if remaining := m.PhaseTotal - m.PhaseDone; remaining > 0 && m.RateBPS > 0 {
			m.ETASeconds = 1 + (remaining-1)/m.RateBPS
		} else {
			m.ETASeconds = 0
		}
	}
	m.BatchETASeconds = m.batchRemaining(now)
	m.lastWrite = now
	m.UpdatedUnix = now.Unix()
	m.emit(m.progress)
}

func (m *transferMeter) begin(phase string, size int64) {
	if m == nil {
		return
	}
	// Show the first file and first completion immediately, then coalesce
	// rapid file and pass changes under the same write limit as byte updates.
	first := m.Phase == "" && m.Done-m.Cached < 2
	m.Phase, m.PhaseTotal = phase, size
	m.PhaseDone, m.RateBPS, m.ETASeconds = 0, 0, 0
	m.started = m.now()
	m.report(first)
}

func (m *transferMeter) advance(n int64) {
	m.PhaseDone += n
	m.report(false)
}

type progressWriter struct {
	dst   io.Writer
	meter *transferMeter
}

func (w progressWriter) Write(b []byte) (int, error) {
	n, err := w.dst.Write(b)
	if n > 0 {
		w.meter.advance(int64(n))
	}
	return n, err
}

func (m *transferMeter) copy(dst io.Writer, src io.Reader) (int64, error) {
	if m == nil {
		return io.Copy(dst, src)
	}
	if m.buf == nil {
		m.buf = make([]byte, 256<<10)
	}
	// Hide WriterTo and ReaderFrom so each successful write is observable.
	return io.CopyBuffer(progressWriter{dst, m}, struct{ io.Reader }{src}, m.buf)
}

func (m *transferMeter) startBatch(now time.Time) {
	m.batchStart, m.cachedBytes = now, m.CompletedBytes
}

// Extrapolate only from whole files that went through the uncached path.
// Include all their passes, and count each file's logical size just once.
func (m *transferMeter) completedAt(now time.Time) {
	m.batchEnd = time.Time{}
	processed := m.CompletedBytes - m.cachedBytes
	elapsed := now.Sub(m.batchStart)
	if m.batchStart.IsZero() || elapsed < time.Second || processed <= 0 || m.TotalBytes <= m.CompletedBytes {
		return
	}
	projected := float64(elapsed) * float64(m.TotalBytes-m.cachedBytes) / float64(processed)
	if projected < float64(math.MaxInt64) {
		m.batchEnd = m.batchStart.Add(time.Duration(projected))
	}
}

func (m *transferMeter) batchRemaining(now time.Time) int64 {
	if m.batchEnd.IsZero() || !m.batchEnd.After(now) {
		return 0
	}
	return int64(math.Ceil(m.batchEnd.Sub(now).Seconds()))
}
