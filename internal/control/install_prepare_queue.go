package control

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed install_prepare.js
var installPrepareJS []byte

func (s *Server) installPrepareScript(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(installPrepareJS)
}

const (
	installPrepareJobTTL    = 30 * time.Minute
	installPrepareMaxRecent = 12
)

type InstallPrepareJob struct {
	ID             string     `json:"id"`
	InstallationID int64      `json:"installation_id"`
	Key            string     `json:"key"`
	Title          string     `json:"title"`
	State          string     `json:"state"` // queued | running | done | error
	Stage          string     `json:"stage"` // queued | iso | install_wim | winpe | ubuntu_iso | ubuntu_check
	StageLabel     string     `json:"stage_label"`
	Error          string     `json:"error,omitempty"`
	Author         string     `json:"author,omitempty"`
	QueuedAt       time.Time  `json:"queued_at"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`
	ElapsedSec     int64      `json:"elapsed_sec"`
}

type InstallPrepareSnapshot struct {
	Active      *InstallPrepareJob  `json:"active,omitempty"`
	Queue       []InstallPrepareJob `json:"queue"`
	Recent      []InstallPrepareJob `json:"recent"`
	ActiveCount int                 `json:"active_count"`
	QueuedCount int                 `json:"queued_count"`
}

func (s InstallPrepareSnapshot) HasItems() bool {
	return s.Active != nil || len(s.Queue) > 0 || len(s.Recent) > 0
}

func (s InstallPrepareSnapshot) QueuedInstallationIDs() map[int64]bool {
	if len(s.Queue) == 0 {
		return nil
	}
	out := make(map[int64]bool, len(s.Queue))
	for _, j := range s.Queue {
		out[j.InstallationID] = true
	}
	return out
}

func (s InstallPrepareSnapshot) RunningInstallationID() int64 {
	if s.Active == nil {
		return 0
	}
	return s.Active.InstallationID
}

func (s InstallPrepareSnapshot) Signature() string {
	parts := make([]string, 0, 1+len(s.Queue)+len(s.Recent))
	if s.Active != nil {
		parts = append(parts, "a:"+s.Active.ID+":"+s.Active.Stage)
	}
	for _, j := range s.Queue {
		parts = append(parts, "q:"+j.ID)
	}
	for _, j := range s.Recent {
		parts = append(parts, "r:"+j.ID+":"+j.State)
	}
	return strings.Join(parts, "|")
}

type installPrepareEntry struct {
	job    InstallPrepareJob
	runner func(ctx context.Context, setStage func(string)) error
	cancel context.CancelFunc
}

type InstallPrepareManager struct {
	mu            sync.Mutex
	idleCond      *sync.Cond
	active        *installPrepareEntry
	queue         []*installPrepareEntry
	recent        []InstallPrepareJob
	workerRunning bool
}

func NewInstallPrepareManager() *InstallPrepareManager {
	m := &InstallPrepareManager{}
	m.idleCond = sync.NewCond(&m.mu)
	return m
}

func (s *Server) installPrepareManager() *InstallPrepareManager {
	s.prepareQueueOnce.Do(func() {
		if s.prepareQueue == nil {
			s.prepareQueue = NewInstallPrepareManager()
		}
	})
	return s.prepareQueue
}

func prepareStageLabel(stage string) string {
	switch stage {
	case "iso":
		return "Подготовка ISO"
	case "install_wim":
		return "Подготовка install.wim"
	case "winpe":
		return "Сборка WinPE с драйверами"
	case "ubuntu_iso":
		return "Подготовка Ubuntu ISO"
	case "ubuntu_check":
		return "Проверка источника Ubuntu"
	default:
		return "В очереди"
	}
}

func (m *InstallPrepareManager) cleanupLocked(now time.Time) {
	if len(m.recent) == 0 {
		return
	}
	kept := m.recent[:0]
	for _, j := range m.recent {
		if j.FinishedAt != nil && now.Sub(*j.FinishedAt) > installPrepareJobTTL {
			continue
		}
		kept = append(kept, j)
	}
	m.recent = kept
}

func (m *InstallPrepareManager) Enqueue(item Installation, author string, runner func(ctx context.Context, setStage func(string)) error) (InstallPrepareJob, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.cleanupLocked(now)
	if m.active != nil && m.active.job.InstallationID == item.ID {
		return m.active.job, false
	}
	for _, entry := range m.queue {
		if entry.job.InstallationID == item.ID {
			return entry.job, false
		}
	}
	// Remove stale recent entry for this installation so a retry replaces it cleanly.
	if len(m.recent) > 0 {
		kept := m.recent[:0]
		for _, j := range m.recent {
			if j.InstallationID != item.ID {
				kept = append(kept, j)
			}
		}
		m.recent = kept
	}
	job := InstallPrepareJob{
		ID:             newDownloadJobID(),
		InstallationID: item.ID,
		Key:            fmt.Sprintf("install_%d", item.ID),
		Title:          item.Title,
		State:          "queued",
		Stage:          "queued",
		StageLabel:     prepareStageLabel("queued"),
		Author:         author,
		QueuedAt:       now,
	}
	m.queue = append(m.queue, &installPrepareEntry{job: job, runner: runner})
	if !m.workerRunning {
		m.workerRunning = true
		go m.runLoop()
	}
	return job, true
}

func (m *InstallPrepareManager) runLoop() {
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
		ctx, cancel := context.WithTimeout(context.Background(), 21*time.Minute)
		entry.job.State = "running"
		entry.job.Stage = "iso"
		entry.job.StageLabel = prepareStageLabel("iso")
		entry.job.StartedAt = &now
		entry.cancel = cancel
		m.active = entry
		m.mu.Unlock()

		setStage := func(stage string) {
			m.mu.Lock()
			if m.active == entry {
				entry.job.Stage = stage
				entry.job.StageLabel = prepareStageLabel(stage)
			}
			m.mu.Unlock()
		}

		err := entry.runner(ctx, setStage)
		cancel()

		doneAt := time.Now()
		m.mu.Lock()
		if err != nil {
			entry.job.State = "error"
			entry.job.Error = err.Error()
		} else {
			entry.job.State = "done"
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
		m.recent = append([]InstallPrepareJob{entry.job}, m.recent...)
		if len(m.recent) > installPrepareMaxRecent {
			m.recent = m.recent[:installPrepareMaxRecent]
		}
		m.active = nil
		m.cleanupLocked(doneAt)
		if len(m.queue) == 0 {
			m.idleCond.Broadcast()
		}
		m.mu.Unlock()
	}
}

func (m *InstallPrepareManager) WaitIdle(timeout time.Duration) bool {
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

func (m *InstallPrepareManager) Cancel(id string) (found bool, canceled bool) {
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

// CancelForInstallation drops any queued or recent preparation jobs for
// installationID and cancels the active preparation run if it targets it.
func (m *InstallPrepareManager) CancelForInstallation(installationID int64) {
	if m == nil || installationID <= 0 {
		return
	}
	m.mu.Lock()
	var cancelActive context.CancelFunc
	if m.active != nil && m.active.job.InstallationID == installationID && m.active.cancel != nil {
		cancelActive = m.active.cancel
	}
	if len(m.queue) > 0 {
		kept := m.queue[:0]
		for _, entry := range m.queue {
			if entry.job.InstallationID != installationID {
				kept = append(kept, entry)
			}
		}
		m.queue = kept
	}
	if len(m.recent) > 0 {
		keptRecent := m.recent[:0]
		for _, j := range m.recent {
			if j.InstallationID != installationID {
				keptRecent = append(keptRecent, j)
			}
		}
		m.recent = keptRecent
	}
	if m.active == nil && len(m.queue) == 0 && !m.workerRunning {
		m.idleCond.Broadcast()
	}
	m.mu.Unlock()
	if cancelActive != nil {
		cancelActive()
	}
}

func (m *InstallPrepareManager) Dismiss(id string) bool {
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

func (m *InstallPrepareManager) Snapshot(lang string) InstallPrepareSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.cleanupLocked(now)
	snap := InstallPrepareSnapshot{
		Queue:  make([]InstallPrepareJob, 0, len(m.queue)),
		Recent: make([]InstallPrepareJob, 0, len(m.recent)),
	}
	localize := func(j InstallPrepareJob) InstallPrepareJob {
		j.StageLabel = translate(lang, j.StageLabel)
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

func (s *Server) enqueueDownloadPreparation(item Installation, actor User) (InstallPrepareJob, bool) {
	return s.enqueueDownloadPreparationWithMenu(item, actor, false)
}

func (s *Server) enqueueDownloadPreparationWithMenu(item Installation, actor User, addToMenu bool) (InstallPrepareJob, bool) {
	mgr := s.installPrepareManager()
	return mgr.Enqueue(item, actor.Username, func(ctx context.Context, setStage func(string)) error {
		err := s.prepareDownloadWithStage(ctx, item, actor.ID, setStage)
		if err != nil {
			s.recordSystemEvent(ctx, SystemEvent{
				Severity:  "error",
				Category:  "task",
				SourceKey: fmt.Sprintf("prepare:%d", item.ID),
				Title:     fmt.Sprintf("Ошибка подготовки загрузки «%s»", item.Title),
				Detail:    err.Error(),
				Link:      "/installations",
			})
			return err
		}
		s.resolveSystemEventsByKey(ctx, fmt.Sprintf("prepare:%d", item.ID))
		if addToMenu {
			if addErr := s.addPreparedInstallationToMenuDraft(ctx, item.ID, actor.ID); addErr != nil {
				s.recordSystemEvent(ctx, SystemEvent{
					Severity:  "warning",
					Category:  "task",
					SourceKey: fmt.Sprintf("prepare-menu:%d", item.ID),
					Title:     fmt.Sprintf("Не удалось добавить загрузку «%s» в черновик меню", item.Title),
					Detail:    addErr.Error(),
					Link:      "/installations",
				})
			} else {
				s.resolveSystemEventsByKey(ctx, fmt.Sprintf("prepare-menu:%d", item.ID))
			}
		}
		return nil
	})
}

func (s *Server) installationsPrepareStatus(w http.ResponseWriter, r *http.Request) {
	lang := requestLang(r)
	snap := s.installPrepareManager().Snapshot(lang)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(snap)
}

func (s *Server) installationsPrepareCancel(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	found, canceled := s.installPrepareManager().Cancel(id)
	if !found {
		http.Error(w, "Задача не найдена", http.StatusNotFound)
		return
	}
	if !canceled {
		http.Error(w, "Подготовка уже выполняется и не может быть отменена", http.StatusConflict)
		return
	}
	if acceptsJSON(r) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(`{"ok":true}`))
		return
	}
	http.Redirect(w, r, "/installations?message="+url.QueryEscape("Задача убрана из очереди"), http.StatusSeeOther)
}

func (s *Server) installationsPrepareDismiss(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if !s.installPrepareManager().Dismiss(id) {
		http.Error(w, "Запись не найдена", http.StatusNotFound)
		return
	}
	if acceptsJSON(r) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(`{"ok":true}`))
		return
	}
	http.Redirect(w, r, "/installations", http.StatusSeeOther)
}

func requestLang(r *http.Request) string {
	return normalizeLanguage(requestInfo(r).User.Language)
}

func acceptsJSON(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "application/json")
}

func formatPrepareDuration(sec int64, lang string) string {
	if sec < 0 {
		sec = 0
	}
	if sec < 60 {
		if lang == "en" {
			return strconv.FormatInt(sec, 10) + "s"
		}
		return strconv.FormatInt(sec, 10) + " с"
	}
	m := sec / 60
	s := sec % 60
	if lang == "en" {
		return fmt.Sprintf("%dm %ds", m, s)
	}
	return fmt.Sprintf("%d мин %d с", m, s)
}
