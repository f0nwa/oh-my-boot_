package control

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"omb/internal/agent"
	"omb/internal/autoinstall"
	"omb/internal/unattend"
)

type postScriptUsageRow struct {
	TargetKey    string // "windows:13" | "ubuntu:4"
	AnswerKind   string // "windows" | "ubuntu"
	AnswerID     int64
	Title        string
	EditHref     string
	InMenu       bool
	Outdated     bool
	LocalEdits   bool
	DefaultCheck bool // checked by default in sync dialog
}

type postScriptRow struct {
	ID            int64
	OSKind        string
	OSLabel       string
	Name          string
	Description   string
	ScriptType    string
	Phase         string
	PhaseLabel    string
	Content       string
	SHA256        string
	ShortSHA      string
	Lines         int
	Bytes         int
	Author        string
	CreatedAt     time.Time
	UpdatedBy     string
	EditedAt      time.Time
	Usages        []postScriptUsageRow
	OutdatedCount int
	LocalCount    int
}

type postScriptsPageData struct {
	Info          requestContext
	Message       string
	Error         string
	Show          string // "all" | "windows" | "ubuntu" | "outdated"
	Query         string
	CanEdit       bool
	CanDelete     bool
	TotalAll      int
	TotalWindows  int
	TotalUbuntu   int
	TotalOutdated int
	Rows          []postScriptRow
}

func postScriptPhaseLabel(osKind, phase string) string {
	if osKind == "ubuntu" {
		return "После установки (root)"
	}
	switch phase {
	case "System":
		return "При установке, от системы"
	case "FirstLogon":
		return "При первом входе"
	case "UserOnce":
		return "При первом входе каждого пользователя"
	case "DefaultUser":
		return "В профиль по умолчанию"
	default:
		return "При установке, от системы"
	}
}

func (s *Server) postScriptsPage(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	pd := pageData{
		Info:    info,
		Message: strings.TrimSpace(r.URL.Query().Get("message")),
		Error:   strings.TrimSpace(r.URL.Query().Get("error")),
	}

	psStore, ok := s.postScriptStore()
	if !ok {
		pd.Error = "Раздел пост-скриптов недоступен"
		pd.PostScripts = &postScriptsPageData{Show: "all"}
		render(w, "post_scripts", pd)
		return
	}

	ctx := r.Context()
	scripts, err := psStore.ListPostScripts(ctx, "")
	if err != nil {
		pd.Error = "Не удалось загрузить список пост-скриптов"
		pd.PostScripts = &postScriptsPageData{Show: "all"}
		render(w, "post_scripts", pd)
		return
	}
	links, _ := psStore.ListPostScriptLinks(ctx, 0)

	winTitles := map[int64]string{}
	if winList, err := s.Store.WindowsAnswers(ctx); err == nil {
		for _, a := range winList {
			winTitles[a.ID] = a.Title
		}
	}
	ubTitles := map[int64]string{}
	if ubList, err := s.Store.UbuntuAutoinstalls(ctx); err == nil {
		for _, a := range ubList {
			ubTitles[a.ID] = a.Title
		}
	}
	usage := s.loadAnswerFileUsage(ctx)

	linksByScript := map[int64][]PostScriptLink{}
	for _, l := range links {
		linksByScript[l.PostScriptID] = append(linksByScript[l.PostScriptID], l)
	}

	userNames := map[int64]string{}
	if users, err := s.Store.Users(ctx); err == nil {
		for _, u := range users {
			userNames[u.ID] = u.Username
		}
	}

	show := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("show")))
	switch show {
	case "windows", "ubuntu", "outdated":
	default:
		show = "all"
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))

	data := postScriptsPageData{
		Info:      info,
		Message:   strings.TrimSpace(r.URL.Query().Get("message")),
		Error:     strings.TrimSpace(r.URL.Query().Get("error")),
		Show:      show,
		Query:     query,
		CanEdit:   Allowed(info.User.Role, "images"),
		CanDelete: Allowed(info.User.Role, "delete"),
	}

	for _, ps := range scripts {
		data.TotalAll++
		if ps.OSKind == "ubuntu" {
			data.TotalUbuntu++
		} else {
			data.TotalWindows++
		}

		// Deduplicate multiple slots of the same answer file.
		type aggKey struct {
			kind string
			id   int64
		}
		aggOrder := []aggKey{}
		aggMap := map[aggKey]*postScriptUsageRow{}
		for _, l := range linksByScript[ps.ID] {
			k := aggKey{kind: l.AnswerKind, id: l.AnswerID}
			u, exists := aggMap[k]
			if !exists {
				title := ""
				href := ""
				inMenu := false
				if l.AnswerKind == "windows" {
					t, ok := winTitles[l.AnswerID]
					if !ok {
						continue
					}
					title = t
					href = fmt.Sprintf("/answers/%d/edit", l.AnswerID)
					inMenu = usage.Windows[l.AnswerID].Published > 0
				} else {
					t, ok := ubTitles[l.AnswerID]
					if !ok {
						continue
					}
					title = t
					href = fmt.Sprintf("/ubuntu-autoinstall/%d/edit", l.AnswerID)
					inMenu = usage.Ubuntu[l.AnswerID].Published > 0
				}
				u = &postScriptUsageRow{
					TargetKey:  fmt.Sprintf("%s:%d", l.AnswerKind, l.AnswerID),
					AnswerKind: l.AnswerKind,
					AnswerID:   l.AnswerID,
					Title:      title,
					EditHref:   href,
					InMenu:     inMenu,
				}
				aggMap[k] = u
				aggOrder = append(aggOrder, k)
			}
			localEdits := l.ContentSHA256 != l.SyncedSHA256
			outdated := l.ContentSHA256 != ps.SHA256
			if localEdits {
				u.LocalEdits = true
			}
			if outdated {
				u.Outdated = true
			}
		}

		var usages []postScriptUsageRow
		outdatedCount := 0
		localCount := 0
		for _, k := range aggOrder {
			u := aggMap[k]
			if u.Outdated {
				outdatedCount++
				u.DefaultCheck = !u.LocalEdits
			}
			if u.LocalEdits {
				localCount++
			}
			usages = append(usages, *u)
		}
		if outdatedCount > 0 {
			data.TotalOutdated++
		}

		if show == "windows" && ps.OSKind != "windows" {
			continue
		}
		if show == "ubuntu" && ps.OSKind != "ubuntu" {
			continue
		}
		if show == "outdated" && outdatedCount == 0 {
			continue
		}
		osLabel := "Windows"
		if ps.OSKind == "ubuntu" {
			osLabel = "Ubuntu"
		}
		phaseLabel := postScriptPhaseLabel(ps.OSKind, ps.Phase)
		author := userNames[ps.CreatedBy]
		var updatedBy string
		var editedAt time.Time
		if !ps.UpdatedAt.IsZero() && (ps.CreatedAt.IsZero() || ps.UpdatedAt.After(ps.CreatedAt.Add(time.Second))) {
			editedAt = ps.UpdatedAt
			updatedBy = userNames[ps.UpdatedBy]
		}
		if query != "" {
			fields := []string{
				ps.Name, ps.Description, ps.ScriptType, "." + ps.ScriptType,
				ps.Content, ps.OSKind, osLabel, ps.Phase, phaseLabel, translate(langEN, phaseLabel),
				author, updatedBy,
			}
			for _, u := range usages {
				fields = append(fields, u.Title, fmt.Sprintf("#%d", u.AnswerID))
			}
			if !matchQueryTokensWith(query, []string{ps.SHA256}, nil, fields...) {
				continue
			}
		}

		lines := strings.Count(ps.Content, "\n") + 1
		shortSHA := ps.SHA256
		if len(shortSHA) > 8 {
			shortSHA = shortSHA[:8]
		}
		data.Rows = append(data.Rows, postScriptRow{
			ID:            ps.ID,
			OSKind:        ps.OSKind,
			OSLabel:       osLabel,
			Name:          ps.Name,
			Description:   ps.Description,
			ScriptType:    ps.ScriptType,
			Phase:         ps.Phase,
			PhaseLabel:    phaseLabel,
			Content:       ps.Content,
			SHA256:        ps.SHA256,
			ShortSHA:      shortSHA,
			Lines:         lines,
			Bytes:         len(ps.Content),
			Author:        author,
			CreatedAt:     ps.CreatedAt,
			UpdatedBy:     updatedBy,
			EditedAt:      editedAt,
			Usages:        usages,
			OutdatedCount: outdatedCount,
			LocalCount:    localCount,
		})
	}

	pd.PostScripts = &data
	render(w, "post_scripts", pd)
}

type postScriptAPIItem struct {
	ID          int64  `json:"id"`
	OSKind      string `json:"os_kind"`
	Name        string `json:"name"`
	Description string `json:"description"`
	ScriptType  string `json:"script_type"`
	Phase       string `json:"phase"`
	Content     string `json:"content"`
	SHA256      string `json:"sha256"`
	Lines       int    `json:"lines"`
	Bytes       int    `json:"bytes"`
}

func (s *Server) postScriptsAPI(w http.ResponseWriter, r *http.Request) {
	psStore, ok := s.postScriptStore()
	if !ok {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(`{"scripts":[]}`))
		return
	}
	osKind := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("os")))
	if osKind != "windows" && osKind != "ubuntu" {
		osKind = ""
	}
	list, err := psStore.ListPostScripts(r.Context(), osKind)
	if err != nil {
		http.Error(w, "failed to load post scripts", http.StatusServiceUnavailable)
		return
	}
	out := make([]postScriptAPIItem, 0, len(list))
	for _, ps := range list {
		out = append(out, postScriptAPIItem{
			ID:          ps.ID,
			OSKind:      ps.OSKind,
			Name:        ps.Name,
			Description: ps.Description,
			ScriptType:  ps.ScriptType,
			Phase:       ps.Phase,
			Content:     ps.Content,
			SHA256:      ps.SHA256,
			Lines:       strings.Count(ps.Content, "\n") + 1,
			Bytes:       len(ps.Content),
		})
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{"scripts": out})
}

func (s *Server) postScriptSave(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	wantsJSON := strings.Contains(r.Header.Get("Accept"), "application/json")
	respondErr := func(status int, msg string) {
		locMsg := translate(info.User.Language, msg)
		if wantsJSON {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "detail": locMsg})
			return
		}
		http.Redirect(w, r, "/scripts?error="+url.QueryEscape(locMsg), http.StatusSeeOther)
	}

	psStore, ok := s.postScriptStore()
	if !ok {
		respondErr(http.StatusServiceUnavailable, "Раздел пост-скриптов недоступен")
		return
	}

	id, _ := strconv.ParseInt(strings.TrimSpace(r.PostFormValue("id")), 10, 64)
	in := PostScript{
		ID:          id,
		OSKind:      r.PostFormValue("os_kind"),
		Name:        r.PostFormValue("name"),
		Description: r.PostFormValue("description"),
		ScriptType:  r.PostFormValue("script_type"),
		Phase:       r.PostFormValue("phase"),
		Content:     r.PostFormValue("content"),
		CreatedBy:   info.User.ID,
		UpdatedBy:   info.User.ID,
	}
	norm, errMsg := normalizePostScript(in)
	if errMsg != "" {
		respondErr(http.StatusBadRequest, errMsg)
		return
	}

	var (
		saved  PostScript
		err    error
		action string
	)
	if id > 0 {
		if prevPS, perr := psStore.PostScript(r.Context(), id); perr == nil {
			s.ensurePostScriptBaseline(r.Context(), prevPS)
		}
		saved, err = psStore.UpdatePostScript(r.Context(), norm)
		action = "post_script.update"
	} else {
		saved, err = psStore.CreatePostScript(r.Context(), norm)
		action = "post_script.create"
	}
	if err != nil {
		respondErr(http.StatusServiceUnavailable, "Не удалось сохранить пост-скрипт")
		return
	}
	revKind := ScriptRevCreated
	if id > 0 {
		revKind = ScriptRevEdited
	}
	s.recordPostScriptRevision(r.Context(), info.User, saved, revKind, "", 0)
	_ = s.Store.Audit(r.Context(), info.User.ID, action, "ok", fmt.Sprintf("#%d %s", saved.ID, saved.Name))

	if wantsJSON {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"script": postScriptAPIItem{
				ID:          saved.ID,
				OSKind:      saved.OSKind,
				Name:        saved.Name,
				Description: saved.Description,
				ScriptType:  saved.ScriptType,
				Phase:       saved.Phase,
				Content:     saved.Content,
				SHA256:      saved.SHA256,
				Lines:       strings.Count(saved.Content, "\n") + 1,
				Bytes:       len(saved.Content),
			},
		})
		return
	}

	msg := translate(info.User.Language, "Пост-скрипт сохранён")
	http.Redirect(w, r, "/scripts?message="+url.QueryEscape(msg), http.StatusSeeOther)
}

func (s *Server) postScriptDelete(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	psStore, ok := s.postScriptStore()
	if !ok {
		http.Redirect(w, r, "/scripts?error="+url.QueryEscape(translate(info.User.Language, "Раздел пост-скриптов недоступен")), http.StatusSeeOther)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	if err := psStore.DeletePostScript(r.Context(), id); err != nil {
		http.Redirect(w, r, "/scripts?error="+url.QueryEscape(translate(info.User.Language, "Не удалось удалить пост-скрипт")), http.StatusSeeOther)
		return
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "post_script.delete", "ok", strconv.FormatInt(id, 10))
	http.Redirect(w, r, "/scripts?message="+url.QueryEscape(translate(info.User.Language, "Пост-скрипт удалён")), http.StatusSeeOther)
}

func (s *Server) postScriptSync(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	psStore, ok := s.postScriptStore()
	if !ok {
		http.Redirect(w, r, "/scripts?error="+url.QueryEscape(translate(info.User.Language, "Раздел пост-скриптов недоступен")), http.StatusSeeOther)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	ps, err := psStore.PostScript(ctx, id)
	if err != nil {
		http.Redirect(w, r, "/scripts?error="+url.QueryEscape(translate(info.User.Language, "Пост-скрипт не найден")), http.StatusSeeOther)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, "/scripts?error="+url.QueryEscape(translate(info.User.Language, "Некорректный запрос")), http.StatusSeeOther)
		return
	}
	targets := r.PostForm["target"]
	if len(targets) == 0 {
		http.Redirect(w, r, "/scripts?error="+url.QueryEscape(translate(info.User.Language, "Выберите хотя бы один файл ответов для обновления")), http.StatusSeeOther)
		return
	}

	updatedCount := 0
	var failed []string
	idStr := strconv.FormatInt(ps.ID, 10)
	unattendData, err := unattend.LoadData()
	if err != nil {
		http.Redirect(w, r, "/scripts?error="+url.QueryEscape(translate(info.User.Language, "Не удалось загрузить данные конструктора Windows")), http.StatusSeeOther)
		return
	}

	var syncBatchID int64
	ensureSyncBatch := func() int64 {
		if syncBatchID > 0 {
			return syncBatchID
		}
		rs, ok := s.scriptRevisionStore()
		if !ok {
			return 0
		}
		var psVer int64
		if latest, lerr := rs.LatestScriptRevision(ctx, ScriptEntityPostScript, ps.ID); lerr == nil {
			psVer = latest.Version
		}
		if b, berr := rs.CreatePostScriptSyncBatch(ctx, PostScriptSyncBatch{
			PostScriptID:      ps.ID,
			PostScriptVersion: psVer,
			ActorID:           info.User.ID,
			ActorName:         info.User.Username,
		}); berr == nil {
			syncBatchID = b.ID
		}
		return syncBatchID
	}
	syncNote := fmt.Sprintf("Синхронизация пост-скрипта «%s»", ps.Name)

	for _, rawTarget := range targets {
		parts := strings.SplitN(rawTarget, ":", 2)
		if len(parts) != 2 {
			continue
		}
		kind := parts[0]
		ansID, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil || ansID <= 0 {
			continue
		}

		if kind == "windows" {
			reader, ok := s.WindowsAnswers.(WindowsAnswerReader)
			if !ok {
				failed = append(failed, fmt.Sprintf("Windows #%d", ansID))
				continue
			}
			s.windowsMu.Lock()
			variant, err := s.Store.WindowsAnswer(ctx, ansID)
			if err != nil {
				s.windowsMu.Unlock()
				failed = append(failed, fmt.Sprintf("Windows #%d", ansID))
				continue
			}
			rawXML, err := reader.WindowsAnswerXML(ctx, agent.WindowsAnswerCheck{
				ID:     variant.ID,
				SHA256: variant.SHA256,
			})
			if err != nil {
				s.windowsMu.Unlock()
				failed = append(failed, fmt.Sprintf("Windows #%d", ansID))
				continue
			}
			cfg, _, err := unattend.Open(unattendData, rawXML)
			if err != nil {
				s.windowsMu.Unlock()
				failed = append(failed, fmt.Sprintf("Windows #%d", ansID))
				continue
			}
			changed := false
			for i := range cfg.ScriptSettings.Scripts {
				if cfg.ScriptSettings.Scripts[i].LibraryID == idStr {
					cfg.ScriptSettings.Scripts[i].Name = ps.Name
					cfg.ScriptSettings.Scripts[i].Content = ps.Content
					cfg.ScriptSettings.Scripts[i].Phase = unattend.ScriptPhase(ps.Phase)
					cfg.ScriptSettings.Scripts[i].Type = unattend.ScriptType(ps.ScriptType)
					cfg.ScriptSettings.Scripts[i].LibrarySHA = ps.SHA256
					changed = true
				}
			}
			if !changed {
				s.windowsMu.Unlock()
				continue
			}
			newXML, _, err := unattend.Build(unattendData, cfg)
			if err != nil || len(newXML) > maxWindowsAnswerBytes || ValidateWindowsAnswer(newXML) != nil {
				s.windowsMu.Unlock()
				failed = append(failed, fmt.Sprintf("Windows #%d", ansID))
				continue
			}
			s.ensureWindowsAnswerBaseline(ctx, variant, rawXML)
			updatedVariant, status, _ := s.updateWindowsAnswer(r, variant.ID, variant.Title, variant.Description, newXML)
			s.windowsMu.Unlock()
			if status != 0 {
				failed = append(failed, fmt.Sprintf("Windows #%d", ansID))
				continue
			}
			s.syncWindowsAnswerPostScriptLinks(ctx, updatedVariant.ID, cfg.ScriptSettings.Scripts)
			s.recordWindowsAnswerRevision(ctx, info.User, updatedVariant, newXML, ScriptRevSynced, syncNote, 0, ensureSyncBatch())
			updatedCount++
		} else if kind == "ubuntu" {
			file, err := s.Store.UbuntuAutoinstall(ctx, ansID)
			if err != nil {
				failed = append(failed, fmt.Sprintf("Ubuntu #%d", ansID))
				continue
			}
			s.ensureUbuntuAutoinstallBaseline(ctx, file)
			file.Values.PostInstallScript = ps.Content
			rendered, err := autoinstall.Render(file.Values)
			if err != nil {
				failed = append(failed, fmt.Sprintf("Ubuntu #%d", ansID))
				continue
			}
			sum := sha256.Sum256(rendered)
			file.UserData = rendered
			file.SHA256 = hex.EncodeToString(sum[:])
			updatedFile, err := s.Store.UpdateUbuntuAutoinstall(ctx, file)
			if err != nil {
				failed = append(failed, fmt.Sprintf("Ubuntu #%d", ansID))
				continue
			}
			s.syncUbuntuAnswerPostScriptLinks(ctx, updatedFile.ID, ps.ID, ps.SHA256, ps.Content)
			s.recordUbuntuAutoinstallRevision(ctx, info.User, updatedFile, ps.ID, ps.SHA256, ScriptRevSynced, syncNote, 0, ensureSyncBatch())
			updatedCount++
		}
	}

	_ = s.Store.Audit(ctx, info.User.ID, "post_script.sync", "ok", fmt.Sprintf("#%d updated=%d failed=%d", ps.ID, updatedCount, len(failed)))
	if len(failed) > 0 {
		msg := fmt.Sprintf(translate(info.User.Language, "Обновлено файлов: %d; с ошибкой: %s"), updatedCount, strings.Join(failed, ", "))
		http.Redirect(w, r, "/scripts?error="+url.QueryEscape(msg), http.StatusSeeOther)
		return
	}
	msg := fmt.Sprintf(translate(info.User.Language, "Обновлено файлов ответов: %d"), updatedCount)
	http.Redirect(w, r, "/scripts?message="+url.QueryEscape(msg), http.StatusSeeOther)
}

func (s *Server) syncWindowsAnswerPostScriptLinks(ctx context.Context, answerID int64, scripts []unattend.Script) {
	psStore, ok := s.postScriptStore()
	if !ok || answerID <= 0 {
		return
	}
	var links []PostScriptLink
	for i, sc := range scripts {
		libID, err := strconv.ParseInt(strings.TrimSpace(sc.LibraryID), 10, 64)
		if err != nil || libID <= 0 {
			continue
		}
		contentSHA := postScriptContentSHA(sc.Content)
		syncedSHA := strings.TrimSpace(sc.LibrarySHA)
		if len(syncedSHA) != 64 {
			syncedSHA = contentSHA
		}
		links = append(links, PostScriptLink{
			PostScriptID:  libID,
			AnswerKind:    "windows",
			AnswerID:      answerID,
			SlotIndex:     i,
			SyncedSHA256:  syncedSHA,
			ContentSHA256: contentSHA,
		})
	}
	_ = psStore.ReplaceAnswerPostScriptLinks(ctx, "windows", answerID, links)
}

func (s *Server) syncUbuntuAnswerPostScriptLinks(ctx context.Context, answerID, postScriptID int64, syncedSHA, content string) {
	psStore, ok := s.postScriptStore()
	if !ok || answerID <= 0 {
		return
	}
	if postScriptID <= 0 || strings.TrimSpace(content) == "" {
		_ = psStore.DeleteAnswerPostScriptLinks(ctx, "ubuntu", answerID)
		return
	}
	contentSHA := postScriptContentSHA(content)
	if len(syncedSHA) != 64 {
		syncedSHA = contentSHA
	}
	_ = psStore.ReplaceAnswerPostScriptLinks(ctx, "ubuntu", answerID, []PostScriptLink{{
		PostScriptID:  postScriptID,
		AnswerKind:    "ubuntu",
		AnswerID:      answerID,
		SlotIndex:     0,
		SyncedSHA256:  syncedSHA,
		ContentSHA256: contentSHA,
	}})
}

func (s *Server) populateUbuntuPostScriptView(r *http.Request, view *ubuntuAutoinstallEditorView) {
	psStore, ok := s.postScriptStore()
	if !ok || view == nil {
		return
	}
	psID, _ := strconv.ParseInt(strings.TrimSpace(r.FormValue("post_script_id")), 10, 64)
	syncedSHA := strings.TrimSpace(r.FormValue("post_script_synced_sha"))
	if psID <= 0 && view.EditID > 0 {
		links, err := psStore.ListAnswerPostScriptLinks(r.Context(), "ubuntu", view.EditID)
		if err == nil && len(links) > 0 {
			psID = links[0].PostScriptID
			syncedSHA = links[0].SyncedSHA256
		}
	}
	if psID <= 0 {
		return
	}
	ps, err := psStore.PostScript(r.Context(), psID)
	if err != nil {
		return
	}
	view.PostScriptID = ps.ID
	view.PostScriptName = ps.Name
	view.PostScriptSyncedSHA = syncedSHA
	view.PostScriptLatestSHA = ps.SHA256
	view.PostScriptLatestContent = ps.Content
	curSHA := postScriptContentSHA(view.Form.PostInstallScript)
	if curSHA != ps.SHA256 {
		view.PostScriptHasUpdate = true
	}
}
