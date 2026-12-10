package update

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

type Installer interface {
	Check(context.Context, string, func(kind, text string)) (Release, error)
	Apply(string, Release, func(string), func(kind, text string)) error
	Pending() (bool, error)
	Committed(Release) bool
}

type Service struct {
	dir       string
	installer Installer
	online    OnlineConfig
	log       *updateLog
	mux       *http.ServeMux
	mu        sync.Mutex
	status    Status
	closing   bool
}

// SetOnlineConfig overrides GitHub Releases lookup and download settings (primarily for wiring and tests).
func (s *Service) SetOnlineConfig(cfg OnlineConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.online = cfg.withDefaults()
}

func NewService(dir string, installer Installer) (*Service, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	status, err := loadStatus(dir)
	if err != nil {
		return nil, err
	}
	s := &Service{dir: dir, installer: installer, online: (OnlineConfig{}).withDefaults(), log: newUpdateLog(dir), status: status, mux: http.NewServeMux()}
	switch status.State {
	case "checking":
		status.State, status.Reason = "rejected", "interrupted"
	case "installing":
		status = s.finish(status, installer.Committed(status.Release), "")
	}
	if status != s.status {
		if err := s.save(status); err != nil {
			return nil, err
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		matchedUpload, _ := filepath.Match("upload-*", entry.Name())
		matchedDownload, _ := filepath.Match("download-*", entry.Name())
		if matchedUpload || matchedDownload || entry.Name() == "stage" && status.State != "ready" {
			if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
				return nil, err
			}
		}
	}
	s.mux.HandleFunc("POST /upload", s.upload)
	s.mux.HandleFunc("POST /install", s.install)
	s.mux.HandleFunc("POST /check", s.checkOnline)
	s.mux.HandleFunc("POST /fetch", s.fetchOnline)
	s.mux.HandleFunc("GET /status", s.getStatus)
	s.mux.HandleFunc("GET /log", s.getLog)
	return s, nil
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

// BeginRestart keeps jobs attached to the current process until their result is saved.
func (s *Service) BeginRestart() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing || s.status.State == "checking" || s.status.State == "installing" {
		return false
	}
	s.closing = true
	return true
}

// save is called with the mutex held once the service starts serving requests.
func (s *Service) save(status Status) error {
	switch status.State {
	case "installed", "failed", "rolled_back", "rejected":
		finished := time.Now().UTC()
		status.FinishedAt = &finished
	}
	if err := writeStatus(s.dir, status); err != nil {
		log.Printf("save update status: %v", err)
		return err
	}
	s.status = status
	return nil
}

func respond(w http.ResponseWriter, code int, status Status) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(status)
}

func (s *Service) getStatus(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	status := s.status
	status.LogBytes = s.log.Size()
	if status.State != "checking" && status.State != "installing" {
		pending, err := s.installer.Pending()
		switch {
		case pending:
			status.State, status.Reason, status.FinishedAt = "recovery_required", "pending", nil
		case err == nil && status.State == "recovery_required":
			status.State, status.Reason = "failed", "installation_failed"
		}
	}
	respond(w, 200, status)
}

func (s *Service) getLog(w http.ResponseWriter, r *http.Request) {
	var offset int64
	if raw := r.URL.Query().Get("offset"); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed >= 0 {
			offset = parsed
		}
	}
	s.mu.Lock()
	id := s.status.ID
	s.mu.Unlock()

	chunk, err := s.log.ReadChunk(id, offset, maxLogReadSize)
	if err != nil {
		log.Printf("read update log: %v", err)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(500)
		_ = json.NewEncoder(w).Encode(LogChunk{ID: id})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(200)
	_ = json.NewEncoder(w).Encode(chunk)
}

func (s *Service) checkPending(w http.ResponseWriter) bool {
	pending, err := s.installer.Pending()
	if err != nil {
		log.Printf("read deployment state: %v", err)
		respond(w, 500, Status{State: "failed", Reason: "service_error"})
		return false
	}
	if pending {
		out := s.status
		out.State, out.Reason, out.FinishedAt = "recovery_required", "pending", nil
		respond(w, 409, out)
		return false
	}
	return true
}

func (s *Service) beginChecking(w http.ResponseWriter, phase, logTitle string) (Status, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		respond(w, 503, Status{State: "unavailable"})
		return Status{}, false
	}
	if s.status.State == "checking" || s.status.State == "installing" {
		respond(w, 409, s.status)
		return Status{}, false
	}
	if !s.checkPending(w) {
		return Status{}, false
	}
	next := Status{ID: rand.Text(), State: "checking", Phase: phase}
	if err := s.log.Reset(); err != nil {
		log.Printf("reset update log: %v", err)
	}
	s.log.Append("phase", logTitle)
	next.LogBytes = s.log.Size()
	if err := s.save(next); err != nil {
		respond(w, 500, Status{State: "failed", Reason: "service_error"})
		return Status{}, false
	}
	return next, true
}

func (s *Service) beginUpload(w http.ResponseWriter) (Status, bool) {
	return s.beginChecking(w, "", "Проверка архива обновления")
}

func (s *Service) upload(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > MaxArchiveBytes {
		respond(w, 413, Status{State: "rejected", Reason: "too_large"})
		return
	}
	next, ok := s.beginUpload(w)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, MaxArchiveBytes)
	release, code, reason, detail := s.stageArchive(r.Context(), r.Body)
	s.mu.Lock()
	defer s.mu.Unlock()
	next.State, next.Reason, next.Detail, next.Release = "ready", reason, detail, release
	if code != 200 {
		next.State = "rejected"
	}
	next.LogBytes = s.log.Size()
	if err := s.save(next); err != nil {
		next.State, next.Reason, next.Detail, code = "failed", "service_error", "", 500
		s.status = next
	}
	respond(w, code, s.status)
}

func (s *Service) install(w http.ResponseWriter, r *http.Request) {
	var request struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&request); err != nil || request.ID == "" {
		respond(w, 400, Status{State: "failed", Reason: "invalid_request"})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		respond(w, 503, Status{State: "unavailable"})
		return
	}
	if s.status.State != "ready" || s.status.ID != request.ID {
		respond(w, 409, s.status)
		return
	}
	if !s.checkPending(w) {
		return
	}
	next := s.status
	next.State, next.Phase, next.Detail = "installing", "preflight", ""
	s.log.Append("phase", fmt.Sprintf("Установка обновления %s -> %s (%s)", next.Release.Current, next.Release.Target, next.Release.Channel))
	next.LogBytes = s.log.Size()
	if err := s.save(next); err != nil {
		respond(w, 500, Status{State: "failed", Reason: "service_error"})
		return
	}
	go s.apply(next)
	respond(w, 202, next)
}

func phaseLogLabel(phase string) string {
	switch phase {
	case "backup":
		return "Этап: резервное копирование"
	case "apply":
		return "Этап: установка пакета и миграции"
	case "verify":
		return "Этап: проверка служб и PXE-меню"
	case "rollback":
		return "Этап: автоматический откат"
	case "rolled_back":
		return "Откат завершён: предыдущая версия восстановлена"
	default:
		return "Этап: " + phase
	}
}

func (s *Service) apply(status Status) {
	err := s.installer.Apply(filepath.Join(s.dir, "stage", "apt-repo"), status.Release, func(phase string) {
		if phase == "rolled_back" {
			s.log.Append("ok", phaseLogLabel(phase))
		} else {
			s.log.Append("phase", phaseLogLabel(phase))
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		status.Phase = phase
		status.LogBytes = s.log.Size()
		if err := s.save(status); err != nil {
			s.status = status
		}
	}, s.log.Append)
	if err != nil {
		log.Printf("install OMB update %s: %v", status.ID, err)
		if detail := ErrorDetail(err); detail != "" {
			s.log.Append("err", "Update failed: "+detail)
		} else {
			s.log.Append("err", "Update failed: "+err.Error())
		}
	} else {
		s.log.Append("ok", fmt.Sprintf("Обновление установлено: %s.", status.Release.Target))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	status = s.finish(status, err == nil, ErrorDetail(err))
	status.LogBytes = s.log.Size()
	if err := s.save(status); err != nil {
		s.status = status
	}
	if err := os.RemoveAll(filepath.Join(s.dir, "stage")); err != nil {
		log.Printf("remove applied update archive: %v", err)
	}
}

func (s *Service) finish(status Status, installed bool, detail string) Status {
	pending, err := s.installer.Pending()
	status.Reason = ""
	status.Detail = ""
	switch {
	case pending || err != nil:
		status.State, status.Reason, status.Detail = "recovery_required", "pending", detail
	case installed:
		status.State = "installed"
	case status.Phase == "rolled_back":
		status.State, status.Detail = "rolled_back", detail
	default:
		status.State, status.Reason, status.Detail = "failed", "installation_failed", detail
	}
	status.Phase = ""
	return status
}

func archiveFailure(err error) (int, string) {
	var size *http.MaxBytesError
	if errors.Is(err, errArchiveSize) || errors.As(err, &size) {
		return 413, "too_large"
	}
	return 422, "invalid_archive"
}
