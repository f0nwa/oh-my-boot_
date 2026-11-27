package control

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	imageInspectJobTTL    = 30 * time.Minute
	imageInspectMaxRecent = 12
)

type ImageInspectJob struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind"` // iso | boot_wim | install_wim
	KindLabel   string     `json:"kind_label"`
	StorageID   int64      `json:"storage_id"`
	StorageName string     `json:"storage_name,omitempty"`
	Path        string     `json:"path"`
	Title       string     `json:"title"`
	State       string     `json:"state"` // queued | running | done | error
	ResultKind  string     `json:"result_kind,omitempty"`
	ResultURL   string     `json:"result_url,omitempty"`
	Summary     string     `json:"summary,omitempty"`
	Error       string     `json:"error,omitempty"`
	Author      string     `json:"author,omitempty"`
	QueuedAt    time.Time  `json:"queued_at"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
	ElapsedSec  int64      `json:"elapsed_sec"`
}

type ImageInspectResult struct {
	ResultKind string
	ResultURL  string
	Summary    string
}

type ImageInspectSnapshot struct {
	Active      *ImageInspectJob  `json:"active,omitempty"`
	Queue       []ImageInspectJob `json:"queue"`
	Recent      []ImageInspectJob `json:"recent"`
	ActiveCount int               `json:"active_count"`
	QueuedCount int               `json:"queued_count"`
}

func (s ImageInspectSnapshot) HasItems() bool {
	return s.Active != nil || len(s.Queue) > 0 || len(s.Recent) > 0
}

func (s ImageInspectSnapshot) ISOState(storageID int64, relPath string) string {
	if s.Active != nil && s.Active.Kind == "iso" && s.Active.StorageID == storageID && s.Active.Path == relPath {
		return "running"
	}
	for _, j := range s.Queue {
		if j.Kind == "iso" && j.StorageID == storageID && j.Path == relPath {
			return "queued"
		}
	}
	return ""
}

type imageInspectEntry struct {
	key    string
	job    ImageInspectJob
	runner func(ctx context.Context) (ImageInspectResult, error)
}

type ImageInspectManager struct {
	mu            sync.Mutex
	idleCond      *sync.Cond
	active        *imageInspectEntry
	queue         []*imageInspectEntry
	recent        []ImageInspectJob
	workerRunning bool
}

func NewImageInspectManager() *ImageInspectManager {
	m := &ImageInspectManager{}
	m.idleCond = sync.NewCond(&m.mu)
	return m
}

func (s *Server) imageInspectManager() *ImageInspectManager {
	s.inspectQueueOnce.Do(func() {
		if s.inspectQueue == nil {
			s.inspectQueue = NewImageInspectManager()
		}
	})
	return s.inspectQueue
}

func imageInspectKey(kind string, storageID int64, relPath string) string {
	return fmt.Sprintf("%s:%d:%s", kind, storageID, relPath)
}

func imageInspectKindLabel(kind string) string {
	switch kind {
	case "boot_wim":
		return "Проверка boot.wim"
	case "install_wim":
		return "Проверка install.wim"
	default:
		return "Проверка ISO"
	}
}

func (m *ImageInspectManager) cleanupLocked(now time.Time) {
	if len(m.recent) == 0 {
		return
	}
	kept := m.recent[:0]
	for _, j := range m.recent {
		if j.FinishedAt != nil && now.Sub(*j.FinishedAt) > imageInspectJobTTL {
			continue
		}
		kept = append(kept, j)
	}
	m.recent = kept
}

func (m *ImageInspectManager) Enqueue(job ImageInspectJob, runner func(ctx context.Context) (ImageInspectResult, error)) (ImageInspectJob, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.cleanupLocked(now)
	key := imageInspectKey(job.Kind, job.StorageID, job.Path)
	if m.active != nil && m.active.key == key {
		return m.active.job, false
	}
	for _, entry := range m.queue {
		if entry.key == key {
			return entry.job, false
		}
	}
	if len(m.recent) > 0 {
		kept := m.recent[:0]
		for _, j := range m.recent {
			if imageInspectKey(j.Kind, j.StorageID, j.Path) != key {
				kept = append(kept, j)
			}
		}
		m.recent = kept
	}
	job.ID = newDownloadJobID()
	job.State = "queued"
	job.KindLabel = imageInspectKindLabel(job.Kind)
	job.QueuedAt = now
	if job.Title == "" {
		job.Title = job.Path
	}
	m.queue = append(m.queue, &imageInspectEntry{key: key, job: job, runner: runner})
	if !m.workerRunning {
		m.workerRunning = true
		go m.runLoop()
	}
	return job, true
}

func (m *ImageInspectManager) runLoop() {
	for {
		m.mu.Lock()
		if len(m.queue) == 0 {
			m.workerRunning = false
			m.idleCond.Broadcast()
			m.mu.Unlock()
			return
		}
		entry := m.queue[0]
		m.queue = m.queue[1:]
		now := time.Now()
		entry.job.State = "running"
		entry.job.StartedAt = &now
		m.active = entry
		m.mu.Unlock()

		timeout := 15 * time.Minute
		if entry.job.Kind == "boot_wim" || entry.job.Kind == "install_wim" {
			timeout = 10 * time.Minute
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		res, err := entry.runner(ctx)
		cancel()

		doneAt := time.Now()
		m.mu.Lock()
		if err != nil {
			entry.job.State = "error"
			entry.job.Error = err.Error()
		} else {
			entry.job.State = "done"
			entry.job.ResultKind = res.ResultKind
			entry.job.ResultURL = res.ResultURL
			entry.job.Summary = res.Summary
			entry.job.Error = ""
		}
		entry.job.FinishedAt = &doneAt
		if entry.job.StartedAt != nil {
			sec := int64(doneAt.Sub(*entry.job.StartedAt).Seconds())
			if sec < 0 {
				sec = 0
			}
			entry.job.ElapsedSec = sec
		}
		m.recent = append([]ImageInspectJob{entry.job}, m.recent...)
		if len(m.recent) > imageInspectMaxRecent {
			m.recent = m.recent[:imageInspectMaxRecent]
		}
		m.active = nil
		m.cleanupLocked(doneAt)
		if len(m.queue) == 0 {
			m.idleCond.Broadcast()
		}
		m.mu.Unlock()
	}
}

func (m *ImageInspectManager) WaitIdle(timeout time.Duration) bool {
	done := make(chan struct{})
	go func() {
		m.mu.Lock()
		for m.active != nil || len(m.queue) > 0 || m.workerRunning {
			m.idleCond.Wait()
		}
		m.mu.Unlock()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		return false
	}
}

func (m *ImageInspectManager) Cancel(id string) (found bool, canceled bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active != nil && m.active.job.ID == id {
		return true, false
	}
	for i, entry := range m.queue {
		if entry.job.ID == id {
			m.queue = append(m.queue[:i], m.queue[i+1:]...)
			if m.active == nil && len(m.queue) == 0 && !m.workerRunning {
				m.idleCond.Broadcast()
			}
			return true, true
		}
	}
	return false, false
}

func (m *ImageInspectManager) Dismiss(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, j := range m.recent {
		if j.ID == id {
			m.recent = append(m.recent[:i], m.recent[i+1:]...)
			return true
		}
	}
	return false
}

func (m *ImageInspectManager) Snapshot(lang string) ImageInspectSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.cleanupLocked(now)
	snap := ImageInspectSnapshot{
		Queue:  make([]ImageInspectJob, 0, len(m.queue)),
		Recent: make([]ImageInspectJob, 0, len(m.recent)),
	}
	localize := func(j ImageInspectJob) ImageInspectJob {
		j.KindLabel = translate(lang, j.KindLabel)
		if j.Summary != "" {
			j.Summary = translate(lang, j.Summary)
		}
		if j.Error != "" {
			j.Error = translate(lang, j.Error)
		}
		if j.State == "running" && j.StartedAt != nil {
			sec := int64(now.Sub(*j.StartedAt).Seconds())
			if sec < 0 {
				sec = 0
			}
			j.ElapsedSec = sec
		}
		return j
	}
	if m.active != nil {
		j := localize(m.active.job)
		snap.Active = &j
		snap.ActiveCount = 1
	}
	for _, entry := range m.queue {
		snap.Queue = append(snap.Queue, localize(entry.job))
	}
	snap.QueuedCount = len(snap.Queue)
	for _, j := range m.recent {
		snap.Recent = append(snap.Recent, localize(j))
	}
	return snap
}

func (s *Server) imagesInspectStatus(w http.ResponseWriter, r *http.Request) {
	lang := requestLang(r)
	snap := s.imageInspectManager().Snapshot(lang)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(snap)
}

func (s *Server) imagesInspectCancel(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	found, canceled := s.imageInspectManager().Cancel(id)
	if !found {
		http.Error(w, "Задача не найдена", http.StatusNotFound)
		return
	}
	if !canceled {
		http.Error(w, "Проверка уже выполняется и не может быть отменена", http.StatusConflict)
		return
	}
	if acceptsJSON(r) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(`{"ok":true}`))
		return
	}
	http.Redirect(w, r, "/images", http.StatusSeeOther)
}

func (s *Server) imagesInspectDismiss(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if !s.imageInspectManager().Dismiss(id) {
		http.Error(w, "Запись не найдена", http.StatusNotFound)
		return
	}
	if acceptsJSON(r) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(`{"ok":true}`))
		return
	}
	http.Redirect(w, r, "/images", http.StatusSeeOther)
}
