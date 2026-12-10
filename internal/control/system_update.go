package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"omb/internal/update"
)

const (
	updateUploadRoute  = "POST /system/update/upload"
	updateInstallRoute = "POST /system/update/install"
	updateCheckRoute   = "POST /system/update/check"
	updateFetchRoute   = "POST /system/update/fetch"
	updateIDBodyLimit  = 1024
)

var defaultUpdateClient = &http.Client{Transport: &http.Transport{
	DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		dialer := net.Dialer{Timeout: time.Second}
		return dialer.DialContext(ctx, "unix", "/run/omb-update.sock")
	},
	IdleConnTimeout: 30 * time.Second,
}}

func (s *Server) callUpdate(ctx context.Context, method, path, contentType string, body io.Reader, length int64) (update.Status, int) {
	unavailable := update.Status{State: "unavailable", Reason: "service_unavailable"}
	req, err := http.NewRequestWithContext(ctx, method, "http://omb-update"+path, body)
	if err != nil {
		return unavailable, http.StatusServiceUnavailable
	}
	if body != nil {
		req.ContentLength = length
		req.Header.Set("Content-Type", contentType)
	}
	client := s.updateClient
	if client == nil {
		client = defaultUpdateClient
	}
	res, err := client.Do(req)
	if err != nil {
		var size *http.MaxBytesError
		if errors.As(err, &size) {
			return update.Status{State: "rejected", Reason: "too_large"}, http.StatusRequestEntityTooLarge
		}
		return unavailable, http.StatusServiceUnavailable
	}
	defer res.Body.Close()
	var status update.Status
	if err := json.NewDecoder(io.LimitReader(res.Body, 16<<10)).Decode(&status); err != nil || status.State == "" {
		return unavailable, http.StatusServiceUnavailable
	}
	return status, res.StatusCode
}

func writeUpdateResponse(w http.ResponseWriter, status update.Status, code int) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(status)
}

func (s *Server) currentUpdate(ctx context.Context) (update.Status, int) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return s.callUpdate(ctx, http.MethodGet, "/status", "", nil, 0)
}

func (s *Server) systemUpdateStatus(w http.ResponseWriter, r *http.Request) {
	status, code := s.currentUpdate(r.Context())
	writeUpdateResponse(w, status, code)
}

func (s *Server) systemUpdateLog(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	var offset int64
	if raw := r.URL.Query().Get("offset"); raw != "" {
		if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed >= 0 {
			offset = parsed
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://omb-update/log?offset=%d", offset), nil)
	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(update.LogChunk{})
		return
	}
	client := s.updateClient
	if client == nil {
		client = defaultUpdateClient
	}
	res, err := client.Do(req)
	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(update.LogChunk{})
		return
	}
	defer res.Body.Close()
	var chunk update.LogChunk
	if err := json.NewDecoder(io.LimitReader(res.Body, 128<<10)).Decode(&chunk); err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(update.LogChunk{})
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(res.StatusCode)
	_ = json.NewEncoder(w).Encode(chunk)
}

func (s *Server) systemUpdateUpload(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Content-Type") != "application/gzip" || r.ContentLength == 0 {
		writeUpdateResponse(w, update.Status{State: "rejected", Reason: "invalid_archive"}, http.StatusBadRequest)
		return
	}
	deadline := time.Now().Add(20 * time.Minute)
	response := http.NewResponseController(w)
	_ = response.SetReadDeadline(deadline)
	_ = response.SetWriteDeadline(deadline)
	ctx, cancel := context.WithDeadline(r.Context(), deadline)
	defer cancel()
	length := r.ContentLength
	if length < 0 {
		length = 0
	}
	actor := requestInfo(r).User
	_, params, _ := mime.ParseMediaType(r.Header.Get("Content-Disposition"))
	filename := path.Base(strings.ReplaceAll(params["filename"], "\\", "/"))
	if filename == "." || filename == "/" || len(filename) > 255 || strings.ContainsAny(filename, "\r\n\x00") {
		filename = ""
	}
	center := s.ops()
	body, finish := center.uploads.WrapReader("system", "Загрузка пакета обновления", filename, actor.Username, r.Body, length, true)
	center.NotifyExternal()
	defer center.NotifyExternal()
	status, code := s.callUpdate(ctx, http.MethodPost, "/upload", "application/gzip", body, length)
	if code == http.StatusOK {
		finish(nil)
		_ = s.Store.Audit(r.Context(), actor.ID, "update:verify", "ok", updateAuditDetail(status))
	} else if ctx.Err() != nil {
		finish(ctx.Err())
	} else {
		finish(errors.New("Не удалось загрузить пакет обновления"))
	}
	writeUpdateResponse(w, status, code)
}

func (s *Server) systemUpdateInstall(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	payload, err := io.ReadAll(r.Body)
	var request struct {
		ID string `json:"id"`
	}
	if err != nil || json.Unmarshal(payload, &request) != nil || request.ID == "" {
		writeUpdateResponse(w, update.Status{State: "failed", Reason: "invalid_request"}, http.StatusBadRequest)
		return
	}
	status, code := s.currentUpdate(ctx)
	if code != http.StatusOK {
		writeUpdateResponse(w, status, code)
		return
	}
	if status.State != "ready" || status.ID != request.ID {
		writeUpdateResponse(w, status, http.StatusConflict)
		return
	}
	_ = s.Store.Audit(ctx, requestInfo(r).User.ID, "update:install", "requested", updateAuditDetail(status))
	status, code = s.callUpdate(ctx, http.MethodPost, "/install", "application/json", bytes.NewReader(payload), int64(len(payload)))
	if code == http.StatusAccepted {
		s.ops().NotifyExternal()
	}
	writeUpdateResponse(w, status, code)
}

func (s *Server) systemUpdateCheck(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	unavailable := update.OnlineCheckResult{State: "unreachable", Error: "service_unavailable"}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://omb-update/check", nil)
	if err != nil {
		writeOnlineCheckResponse(w, unavailable, http.StatusServiceUnavailable)
		return
	}
	client := s.updateClient
	if client == nil {
		client = defaultUpdateClient
	}
	res, err := client.Do(req)
	if err != nil {
		writeOnlineCheckResponse(w, unavailable, http.StatusServiceUnavailable)
		return
	}
	defer res.Body.Close()
	var out update.OnlineCheckResult
	if err := json.NewDecoder(io.LimitReader(res.Body, 32<<10)).Decode(&out); err != nil || out.State == "" {
		writeOnlineCheckResponse(w, unavailable, http.StatusServiceUnavailable)
		return
	}
	detail := out.Repo
	if out.Tag != "" {
		detail = fmt.Sprintf("%s (%s)", out.Repo, out.Tag)
	}
	_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "update:check", out.State, detail)
	writeOnlineCheckResponse(w, out, res.StatusCode)
}

func writeOnlineCheckResponse(w http.ResponseWriter, result update.OnlineCheckResult, code int) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(result)
}

func (s *Server) systemUpdateFetch(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	payload, err := io.ReadAll(r.Body)
	var request struct {
		Tag string `json:"tag"`
	}
	if err != nil || json.Unmarshal(payload, &request) != nil || strings.TrimSpace(request.Tag) == "" {
		writeUpdateResponse(w, update.Status{State: "rejected", Reason: "invalid_request"}, http.StatusBadRequest)
		return
	}
	_ = s.Store.Audit(ctx, requestInfo(r).User.ID, "update:fetch", "requested", strings.TrimSpace(request.Tag))
	status, code := s.callUpdate(ctx, http.MethodPost, "/fetch", "application/json", bytes.NewReader(payload), int64(len(payload)))
	if code == http.StatusAccepted {
		s.ops().NotifyExternal()
	}
	writeUpdateResponse(w, status, code)
}

func updateAuditDetail(status update.Status) string {
	return fmt.Sprintf("%s (%s → %s)", status.ID, status.Release.Current, status.Release.Target)
}
