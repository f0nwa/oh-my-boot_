package control

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

//go:embed linux_answer_editor.js
var linuxAnswerEditorScriptBytes []byte

func linuxAnswerEditorScript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(linuxAnswerEditorScriptBytes)
}

// linuxAnswerStore is an optional Store capability for linux_answers CRUD.
type linuxAnswerStore interface {
	ListLinuxAnswers(ctx context.Context) ([]LinuxAnswerRecord, error)
	LinuxAnswerByID(ctx context.Context, id int64) (LinuxAnswerRecord, error)
	CreateLinuxAnswer(ctx context.Context, rec LinuxAnswerRecord) (LinuxAnswerRecord, error)
	UpdateLinuxAnswer(ctx context.Context, rec LinuxAnswerRecord) (LinuxAnswerRecord, error)
	DeleteLinuxAnswer(ctx context.Context, id int64) error
}

func (s *Server) linuxAnswerStore() (linuxAnswerStore, bool) {
	if s == nil || s.Store == nil {
		return nil, false
	}
	st, ok := s.Store.(linuxAnswerStore)
	return st, ok
}

type linuxAnswerEditorData struct {
	IsNew       bool
	Answer      LinuxAnswerRecord
	Templates   []LinuxPreseedTemplate
	Error       string
	InUseCount  int
}

func (s *Server) recordLinuxAnswerRevision(ctx context.Context, actor User, rec LinuxAnswerRecord, kind, note string, restoredFrom int64) {
	rs, ok := s.scriptRevisionStore()
	if !ok || rec.ID <= 0 {
		return
	}
	content := rec.Content
	_, _ = rs.RecordScriptRevision(ctx, ScriptRevision{
		EntityKind:          ScriptEntityLinuxAnswer,
		EntityID:            rec.ID,
		ActorID:             actor.ID,
		ActorName:           actor.Username,
		Kind:                kind,
		RestoredFromVersion: restoredFrom,
		Note:                note,
		Title:               rec.Title,
		Description:         rec.Description,
		Meta:                marshalRevMeta(map[string]any{"format": rec.Format, "wipes_disk": rec.WipesDisk}),
		Content:             &content,
		SHA256:              rec.SHA256,
	})
}

func (s *Server) linuxAnswerNewPage(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	if info.User.Role == "observer" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format != "kickstart" && format != "alterator" {
		format = "preseed"
	}
	templates := linuxTemplatesForFormat(format)
	initialContent := ""
	initialTitle := ""
	tplID := strings.TrimSpace(r.URL.Query().Get("template"))
	if tplID != "" {
		for _, tpl := range templates {
			if tpl.ID == tplID {
				initialContent = tpl.Content
				if info.User.Language == "en" {
					initialTitle = tpl.TitleEN
				} else {
					initialTitle = tpl.TitleRU
				}
				break
			}
		}
	}
	data := pageData{
		Info:    info,
		Message: r.URL.Query().Get("message"),
		Error:   r.URL.Query().Get("error"),
		LinuxAnswerEditor: &linuxAnswerEditorData{
			IsNew: true,
			Answer: LinuxAnswerRecord{
				Format:  format,
				Title:   initialTitle,
				Content: initialContent,
			},
			Templates: templates,
		},
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	render(w, "linux_answer_editor", data)
}

func (s *Server) linuxAnswerEditPage(w http.ResponseWriter, r *http.Request) {
	st, ok := s.linuxAnswerStore()
	if !ok {
		http.Error(w, "linux answers unavailable", http.StatusServiceUnavailable)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	rec, err := st.LinuxAnswerByID(r.Context(), id)
	if err != nil {
		if err == pgx.ErrNoRows {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "failed to load linux answer", http.StatusInternalServerError)
		return
	}
	inUse := 0
	if installs, ierr := s.Store.Installations(r.Context()); ierr == nil {
		for _, inst := range installs {
			if inst.LinuxAnswerID == rec.ID {
				inUse++
			}
		}
	}
	templates := linuxTemplatesForFormat(rec.Format)
	data := pageData{
		Info:    requestInfo(r),
		Message: r.URL.Query().Get("message"),
		Error:   r.URL.Query().Get("error"),
		LinuxAnswerEditor: &linuxAnswerEditorData{
			IsNew:      false,
			Answer:     rec,
			Templates:  templates,
			InUseCount: inUse,
		},
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	render(w, "linux_answer_editor", data)
}

func (s *Server) createLinuxAnswer(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	if info.User.Role == "observer" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	st, ok := s.linuxAnswerStore()
	if !ok {
		http.Error(w, "linux answers unavailable", http.StatusServiceUnavailable)
		return
	}

	var format, title, desc, content string
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			redirectWithNotice(w, r, "/answers?tab=linux", "Не удалось прочитать загруженный файл Preseed")
			return
		}
		format = strings.ToLower(strings.TrimSpace(r.FormValue("format")))
		title = strings.TrimSpace(r.FormValue("title"))
		desc = strings.TrimSpace(r.FormValue("description"))
		file, hdr, err := r.FormFile("file")
		if err != nil {
			redirectWithNotice(w, r, "/answers?tab=linux", "Выберите файл Preseed (.cfg)")
			return
		}
		defer file.Close()
		raw, readErr := io.ReadAll(io.LimitReader(file, maxLinuxAnswerBytes+1))
		if readErr != nil || len(raw) == 0 || len(raw) > maxLinuxAnswerBytes {
			redirectWithNotice(w, r, "/answers?tab=linux", "Файл Preseed пуст или превышает 256 КБ")
			return
		}
		content = string(raw)
		if title == "" && hdr != nil {
			title = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(hdr.Filename, ".cfg"), ".ks"), ".scm")
		}
	} else {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		format = strings.ToLower(strings.TrimSpace(r.FormValue("format")))
		title = strings.TrimSpace(r.FormValue("title"))
		desc = strings.TrimSpace(r.FormValue("description"))
		content = r.FormValue("content")
	}
	if format != "kickstart" && format != "alterator" {
		format = "preseed"
	}
	templates := linuxTemplatesForFormat(format)

	if title == "" || strings.TrimSpace(content) == "" {
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
			redirectWithNotice(w, r, "/answers?tab=linux", "Укажите название и непустое содержимое Preseed")
			return
		}
		data := pageData{
			Info: info,
			LinuxAnswerEditor: &linuxAnswerEditorData{
				IsNew: true,
				Answer: LinuxAnswerRecord{
					Format:      format,
					Title:       title,
					Description: desc,
					Content:     content,
				},
				Templates: templates,
				Error:     "Укажите название и содержимое файла Preseed.",
			},
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		render(w, "linux_answer_editor", data)
		return
	}

	uid := info.User.ID
	saved, err := st.CreateLinuxAnswer(r.Context(), LinuxAnswerRecord{
		Format:      format,
		Title:       title,
		Description: desc,
		Content:     content,
		CreatedBy:   &uid,
		UpdatedBy:   &uid,
	})
	if err != nil {
		redirectWithNotice(w, r, "/answers?tab=linux", "Не удалось сохранить скрипт Preseed")
		return
	}
	s.recordLinuxAnswerRevision(r.Context(), info.User, saved, ScriptRevCreated, "", 0)
	_ = s.Store.Audit(r.Context(), info.User.ID, "linux-answer.create", "ok", fmt.Sprintf("id=%d title=%q", saved.ID, saved.Title))
	s.InvalidateResourceAuthorsCache()
	redirectWithNotice(w, r, "/answers?tab=linux", "Скрипт Linux (Preseed) сохранён")
}

func (s *Server) updateLinuxAnswer(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	if info.User.Role == "observer" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	st, ok := s.linuxAnswerStore()
	if !ok {
		http.Error(w, "linux answers unavailable", http.StatusServiceUnavailable)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	cur, err := st.LinuxAnswerByID(r.Context(), id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	title := strings.TrimSpace(r.FormValue("title"))
	desc := strings.TrimSpace(r.FormValue("description"))
	content := r.FormValue("content")
	note := strings.TrimSpace(r.FormValue("revision_note"))

	if title == "" || strings.TrimSpace(content) == "" {
		data := pageData{
			Info: info,
			LinuxAnswerEditor: &linuxAnswerEditorData{
				IsNew: false,
				Answer: LinuxAnswerRecord{
					ID:          id,
					Format:      cur.Format,
					Title:       title,
					Description: desc,
					Content:     content,
				},
				Templates: LinuxPreseedTemplates(),
				Error:     "Название и содержимое файла Preseed не могут быть пустыми.",
			},
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		render(w, "linux_answer_editor", data)
		return
	}

	uid := info.User.ID
	updated, err := st.UpdateLinuxAnswer(r.Context(), LinuxAnswerRecord{
		ID:          id,
		Title:       title,
		Description: desc,
		Content:     content,
		UpdatedBy:   &uid,
	})
	if err != nil {
		redirectWithNotice(w, r, fmt.Sprintf("/linux-answers/%d/edit", id), "Не удалось сохранить изменения")
		return
	}
	revKind := ScriptRevEdited
	if updated.SHA256 == cur.SHA256 {
		revKind = ScriptRevMetadata
	}
	s.recordLinuxAnswerRevision(r.Context(), info.User, updated, revKind, note, 0)
	_ = s.Store.Audit(r.Context(), info.User.ID, "linux-answer.update", "ok", fmt.Sprintf("id=%d", updated.ID))
	s.InvalidateResourceAuthorsCache()
	redirectWithNotice(w, r, fmt.Sprintf("/linux-answers/%d/edit", id), "Изменения сохранены")
}

func (s *Server) deleteLinuxAnswer(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	if info.User.Role != "admin" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	st, ok := s.linuxAnswerStore()
	if !ok {
		http.Error(w, "linux answers unavailable", http.StatusServiceUnavailable)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	if err := st.DeleteLinuxAnswer(r.Context(), id); err != nil {
		redirectWithNotice(w, r, "/answers?tab=linux", "Нельзя удалить скрипт: он используется загрузкой")
		return
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "linux-answer.delete", "ok", fmt.Sprintf("id=%d", id))
	s.InvalidateResourceAuthorsCache()
	redirectWithNotice(w, r, "/answers?tab=linux", "Скрипт Linux удалён")
}

func (s *Server) downloadLinuxAnswer(w http.ResponseWriter, r *http.Request) {
	st, ok := s.linuxAnswerStore()
	if !ok {
		http.Error(w, "linux answers unavailable", http.StatusServiceUnavailable)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	rec, err := st.LinuxAnswerByID(r.Context(), id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	fname := fmt.Sprintf("preseed-%d.cfg", rec.ID)
	switch rec.Format {
	case "kickstart":
		fname = fmt.Sprintf("kickstart-%d.ks", rec.ID)
	case "alterator":
		fname = fmt.Sprintf("autoinstall-%d.scm", rec.ID)
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, fname))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(rec.Content))
}

func linuxTemplatesForFormat(format string) []LinuxPreseedTemplate {
	switch format {
	case "kickstart":
		return LinuxKickstartTemplates()
	case "alterator":
		return LinuxAlteratorTemplates()
	default:
		return LinuxPreseedTemplates()
	}
}

// Helper for JSON template data in HTML data-* attributes.
func linuxTemplatesJSON(tpls []LinuxPreseedTemplate) string {
	m := make(map[string]map[string]any, len(tpls))
	for _, t := range tpls {
		m[t.ID] = map[string]any{
			"title_ru": t.TitleRU,
			"title_en": t.TitleEN,
			"content":  t.Content,
		}
	}
	b, _ := json.Marshal(m)
	return string(b)
}
