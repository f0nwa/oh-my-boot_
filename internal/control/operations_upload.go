package control

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"slices"
	"sync"
	"time"
)

type ActiveUploadTracker struct {
	mu     sync.Mutex
	active map[string]*uploadOperation
	recent []Operation
	now    func() time.Time
}

type uploadOperation struct {
	op         Operation
	lastSample time.Time
	bytesRead  int64
}

type trackedUploadReader struct {
	io.ReadCloser
	tracker *ActiveUploadTracker
	id      string
}

func newActiveUploadTracker(now func() time.Time) *ActiveUploadTracker {
	return &ActiveUploadTracker{active: make(map[string]*uploadOperation), now: now}
}

func (t *ActiveUploadTracker) WrapReader(category, title, object, author string, body io.ReadCloser, total int64, redact bool) (io.ReadCloser, func(error)) {
	id := "upload:" + rand.Text()
	now := t.now()
	percent := -1
	if total > 0 {
		percent = 0
	}
	t.mu.Lock()
	t.active[id] = &uploadOperation{lastSample: now, op: Operation{
		ID: id, Kind: "upload", Category: category, Title: title, Object: object, Author: author,
		State: "running", Percent: percent, BytesTotal: max(total, 0), StartedAt: operationTime(now),
		redactForNonAdmin: redact,
	}}
	if category == "system" {
		t.active[id].op.Actions = []OperationAction{{Kind: "open", Label: "Перейти в раздел «Система»", Href: "/system"}}
	}
	t.mu.Unlock()
	return &trackedUploadReader{ReadCloser: body, tracker: t, id: id}, func(err error) { t.finish(id, err) }
}

func (r *trackedUploadReader) Read(data []byte) (int, error) {
	n, err := r.ReadCloser.Read(data)
	if n > 0 {
		r.tracker.addBytes(r.id, int64(n))
	}
	if err != nil && !errors.Is(err, io.EOF) {
		r.tracker.finish(r.id, err)
	}
	return n, err
}

func (t *ActiveUploadTracker) addBytes(id string, count int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	entry := t.active[id]
	if entry == nil {
		return
	}
	entry.bytesRead += count
	now := t.now()
	if elapsed := now.Sub(entry.lastSample); elapsed >= 350*time.Millisecond {
		speed := int64(float64(entry.bytesRead-entry.op.BytesDone) / elapsed.Seconds())
		if entry.op.SpeedBPS > 0 {
			speed = (entry.op.SpeedBPS + speed) / 2
		}
		entry.op.SpeedBPS = speed
		entry.lastSample = now
		entry.publishBytes()
	}
}

func (entry *uploadOperation) publishBytes() {
	entry.op.BytesDone = entry.bytesRead
	if entry.op.BytesTotal > 0 {
		entry.op.Percent = min(100, int(float64(entry.bytesRead)*100/float64(entry.op.BytesTotal)))
	}
}

func (t *ActiveUploadTracker) finish(id string, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	entry := t.active[id]
	if entry == nil {
		return
	}
	delete(t.active, id)
	entry.publishBytes()
	op := entry.op
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, io.ErrUnexpectedEOF),
		op.BytesTotal > 0 && op.BytesDone < op.BytesTotal && (err == nil || errors.Is(err, io.EOF)):
		op.State, op.Error = "error", "Передача прервана клиентом"
	case err != nil && !errors.Is(err, io.EOF):
		op.State, op.Error = "error", err.Error()
	default:
		op.State, op.Percent = "done", 100
	}
	op.FinishedAt = operationTime(t.now())
	t.recent = pruneOperationHistory(t.recent, *op.FinishedAt)
	t.recent = append(t.recent, op)
	if len(t.recent) > maxTaskHistory {
		t.recent = slices.Delete(t.recent, 0, len(t.recent)-maxTaskHistory)
	}
}

func (t *ActiveUploadTracker) operations() []Operation {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.recent = pruneOperationHistory(t.recent, t.now())
	items := make([]Operation, 0, len(t.active)+len(t.recent))
	for _, entry := range t.active {
		items = append(items, entry.op.clone())
	}
	for _, op := range t.recent {
		items = append(items, op.clone())
	}
	return items
}
