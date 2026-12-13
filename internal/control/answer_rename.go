package control

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

func validAnswerScriptTitle(title string) bool {
	title = strings.TrimSpace(title)
	return title != "" && utf8.ValidString(title) && utf8.RuneCountInString(title) <= 80 && strings.IndexFunc(title, unicode.IsControl) < 0
}

func normalizeAnswerDescription(raw string) (string, bool) {
	desc := strings.ReplaceAll(raw, "\r\n", "\n")
	desc = strings.ReplaceAll(desc, "\r", "\n")
	desc = strings.TrimSpace(desc)
	if !utf8.ValidString(desc) || utf8.RuneCountInString(desc) > 400 {
		return "", false
	}
	for _, r := range desc {
		if unicode.IsControl(r) && r != '\n' {
			return "", false
		}
	}
	return desc, true
}

// safeAnswersReturnURL validates a return_to value targeting /answers and keeps
// only safe list-view query parameters (q, sort, dir), stripping any prior message.
func safeAnswersReturnURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return "/answers"
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Path != "/answers" {
		return "/answers"
	}
	q := u.Query()
	clean := url.Values{}
	for _, key := range []string{"q", "sort", "dir"} {
		if v := strings.TrimSpace(q.Get(key)); v != "" {
			clean.Set(key, v)
		}
	}
	if len(clean) == 0 {
		return "/answers"
	}
	return "/answers?" + clean.Encode()
}

// safeAnswerMetadataReturnURL allows returning either to /answers (preserving list query)
// or to /ubuntu-autoinstall/{id} when editing metadata from the read-only YAML page.
func safeAnswerMetadataReturnURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "/ubuntu-autoinstall/") && !strings.HasPrefix(raw, "//") {
		u, err := url.Parse(raw)
		if err == nil && u.Scheme == "" && u.Host == "" {
			idPart := strings.TrimPrefix(u.Path, "/ubuntu-autoinstall/")
			if id, err := strconv.ParseInt(idPart, 10, 64); err == nil && id > 0 && strconv.FormatInt(id, 10) == idPart {
				return "/ubuntu-autoinstall/" + idPart
			}
		}
	}
	return safeAnswersReturnURL(raw)
}

func (s *Server) answerMetadata(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	if kind != "windows" && kind != "ubuntu" {
		http.Error(w, "Скрипт не найден", http.StatusNotFound)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	title := strings.TrimSpace(r.FormValue("title"))
	if err != nil || id <= 0 || !validAnswerScriptTitle(title) {
		http.Error(w, "Укажите название скрипта: до 80 символов без управляющих знаков", http.StatusBadRequest)
		return
	}
	description, ok := normalizeAnswerDescription(r.FormValue("description"))
	if !ok {
		http.Error(w, "Описание скрипта: до 400 символов без управляющих знаков", http.StatusBadRequest)
		return
	}
	var auditAction string
	_, hasRevStore := s.scriptRevisionStore()
	if kind == "windows" {
		var prevVariant WindowsAnswerVariant
		var hasPrev bool
		if hasRevStore {
			if pv, perr := s.Store.WindowsAnswer(r.Context(), id); perr == nil {
				prevVariant = pv
				hasPrev = true
				s.ensureWindowsAnswerBaseline(r.Context(), pv, nil)
			}
		}
		err = s.Store.SetWindowsAnswerMetadata(r.Context(), id, title, description)
		auditAction = "windows-answer.metadata"
		if err == nil && hasPrev {
			prevVariant.Title = title
			prevVariant.Description = description
			s.recordWindowsAnswerRevision(r.Context(), requestInfo(r).User, prevVariant, nil, ScriptRevMetadata, "", 0, 0)
		}
	} else {
		var prevFile UbuntuAutoinstallFile
		var hasPrev bool
		if hasRevStore {
			if pf, perr := s.Store.UbuntuAutoinstall(r.Context(), id); perr == nil {
				prevFile = pf
				hasPrev = true
				s.ensureUbuntuAutoinstallBaseline(r.Context(), pf)
			}
		}
		err = s.Store.SetUbuntuAutoinstallMetadata(r.Context(), id, title, description)
		auditAction = "ubuntu-autoinstall.metadata"
		if err == nil && hasPrev {
			prevFile.Title = title
			prevFile.Description = description
			s.recordUbuntuAutoinstallRevision(r.Context(), requestInfo(r).User, prevFile, 0, "", ScriptRevMetadata, "", 0, 0)
		}
	}
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, os.ErrNotExist) {
			http.Error(w, "Скрипт не найден", http.StatusNotFound)
			return
		}
		http.Error(w, "Не удалось сохранить свойства скрипта", http.StatusServiceUnavailable)
		return
	}
	_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, auditAction, "ok", fmt.Sprintf("id=%d title=%s", id, title))
	s.InvalidateResourceAuthorsCache()
	msg := fmt.Sprintf("Свойства скрипта «%s» сохранены", title)
	target := safeAnswerMetadataReturnURL(r.FormValue("return_to"))
	sep := "?"
	if strings.Contains(target, "?") {
		sep = "&"
	}
	http.Redirect(w, r, target+sep+"message="+url.QueryEscape(msg), http.StatusSeeOther)
}
