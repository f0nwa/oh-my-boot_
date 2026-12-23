package control

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"omb/internal/unattend"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func parseScriptEntityKindParam(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "windows", ScriptEntityWindows:
		return ScriptEntityWindows, true
	case "ubuntu", ScriptEntityUbuntu:
		return ScriptEntityUbuntu, true
	case "post", "script", ScriptEntityPostScript:
		return ScriptEntityPostScript, true
	case "linux", "preseed", ScriptEntityLinuxAnswer:
		return ScriptEntityLinuxAnswer, true
	default:
		return "", false
	}
}

type scriptRevisionListItemJSON struct {
	Version             int64  `json:"version"`
	Kind                string `json:"kind"`
	Current             bool   `json:"current"`
	ChangedAt           string `json:"changed_at"`
	ChangedAtDisplay    string `json:"changed_at_display"`
	ActorName           string `json:"actor_name"`
	Note                string `json:"note,omitempty"`
	Title               string `json:"title"`
	SHA256              string `json:"sha256"`
	ShortSHA            string `json:"short_sha"`
	RestoredFromVersion int64  `json:"restored_from_version,omitempty"`
	SyncBatchID         int64  `json:"sync_batch_id,omitempty"`
	Virtual             bool   `json:"virtual,omitempty"`
}

type syncBatchTargetJSON struct {
	Key           string `json:"key"`
	EntityKind    string `json:"entity_kind"`
	EntityID      int64  `json:"entity_id"`
	Title         string `json:"title"`
	OSLabel       string `json:"os_label"`
	SyncVersion   int64  `json:"sync_version"`
	PrevVersion   int64  `json:"prev_version"`
	CurrentVer    int64  `json:"current_version"`
	ModifiedAfter bool   `json:"modified_after"`
	ModifiedBy    string `json:"modified_by,omitempty"`
	ModifiedAt    string `json:"modified_at,omitempty"`
	CanRollback   bool   `json:"can_rollback"`
	DefaultCheck  bool   `json:"default_check"`
}

type syncBatchJSON struct {
	ID                int64                 `json:"id"`
	PostScriptVersion int64                 `json:"post_script_version"`
	ActorName         string                `json:"actor_name"`
	CreatedAtDisplay  string                `json:"created_at_display"`
	RolledBackAt      string                `json:"rolled_back_at,omitempty"`
	Targets           []syncBatchTargetJSON `json:"targets"`
}

type scriptMetaChangeJSON struct {
	Label string `json:"label"`
	Old   string `json:"old"`
	New   string `json:"new"`
}

func writeJSONStatus(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func shortSHA8(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

func formatScriptRevTime(t time.Time) (string, string) {
	if t.IsZero() {
		return "", ""
	}
	loc := t.In(serverLocation())
	return loc.Format(time.RFC3339), loc.Format("02.01.2006 15:04")
}

func (s *Server) loadScriptEntityHeader(ctx context.Context, kind string, id int64, lang string) (title, badge, sha string, createdAt time.Time, currentContent string, currentMeta json.RawMessage, err error) {
	switch kind {
	case ScriptEntityWindows:
		v, err := s.Store.WindowsAnswer(ctx, id)
		if err != nil {
			return "", "", "", time.Time{}, "", nil, err
		}
		raw, _ := s.readWindowsAnswerXML(ctx, v)
		return v.Title, "Windows XML", v.SHA256, v.CreatedAt, string(raw), marshalRevMeta(windowsAnswerRevMeta{WipesDisk: v.WipesDisk}), nil
	case ScriptEntityUbuntu:
		f, err := s.Store.UbuntuAutoinstall(ctx, id)
		if err != nil {
			return "", "", "", time.Time{}, "", nil, err
		}
		return f.Title, "Ubuntu YAML", f.SHA256, f.CreatedAt, string(f.UserData), marshalRevMeta(ubuntuAutoinstallRevMeta{
			SourceKind: f.SourceKind,
			DiskMode:   f.DiskMode,
			DiskSerial: f.DiskSerial,
			Values:     f.Values,
		}), nil
	case ScriptEntityPostScript:
		psStore, ok := s.postScriptStore()
		if !ok {
			return "", "", "", time.Time{}, "", nil, pgx.ErrNoRows
		}
		ps, err := psStore.PostScript(ctx, id)
		if err != nil {
			return "", "", "", time.Time{}, "", nil, err
		}
		osLabel := "Windows"
		if ps.OSKind == "ubuntu" {
			osLabel = "Ubuntu"
		}
		return ps.Name, fmt.Sprintf("%s · .%s", osLabel, ps.ScriptType), ps.SHA256, ps.CreatedAt, ps.Content, marshalRevMeta(postScriptRevMeta{
			OSKind:     ps.OSKind,
			ScriptType: ps.ScriptType,
			Phase:      ps.Phase,
		}), nil
	case ScriptEntityLinuxAnswer:
		laStore, ok := s.linuxAnswerStore()
		if !ok {
			return "", "", "", time.Time{}, "", nil, pgx.ErrNoRows
		}
		la, err := laStore.LinuxAnswerByID(ctx, id)
		if err != nil {
			return "", "", "", time.Time{}, "", nil, err
		}
		badgeLabel := "Debian Preseed"
		switch la.Format {
		case "kickstart":
			badgeLabel = "RHEL Kickstart"
		case "alterator":
			badgeLabel = "ALT Alterator"
		}
		return la.Title, badgeLabel, la.SHA256, la.CreatedAt, la.Content, marshalRevMeta(map[string]any{
			"format":     la.Format,
			"wipes_disk": la.WipesDisk,
		}), nil
	default:
		return "", "", "", time.Time{}, "", nil, pgx.ErrNoRows
	}
}

func (s *Server) scriptRevisionsList(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	lang := normalizeLanguage(info.User.Language)
	kind, ok := parseScriptEntityKindParam(r.PathValue("kind"))
	if !ok {
		writeJSONStatus(w, http.StatusNotFound, map[string]any{"ok": false, "detail": translate(lang, "Скрипт не найден")})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSONStatus(w, http.StatusNotFound, map[string]any{"ok": false, "detail": translate(lang, "Скрипт не найден")})
		return
	}

	title, badge, sha, createdAt, _, _, err := s.loadScriptEntityHeader(r.Context(), kind, id, lang)
	if err != nil {
		writeJSONStatus(w, http.StatusNotFound, map[string]any{"ok": false, "detail": translate(lang, "Скрипт не найден")})
		return
	}

	var revs []ScriptRevision
	rs, hasRS := s.scriptRevisionStore()
	if hasRS {
		revs, err = rs.ListScriptRevisions(r.Context(), kind, id, ScriptRevisionMaxKeep)
		if err != nil {
			writeJSONStatus(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "detail": translate(lang, "Не удалось загрузить историю версий")})
			return
		}
	}

	items := make([]scriptRevisionListItemJSON, 0, len(revs)+1)
	if len(revs) == 0 {
		rfc, disp := formatScriptRevTime(createdAt)
		items = append(items, scriptRevisionListItemJSON{
			Version:          1,
			Kind:             ScriptRevCreated,
			Current:          true,
			ChangedAt:        rfc,
			ChangedAtDisplay: disp,
			Title:            title,
			SHA256:           sha,
			ShortSHA:         shortSHA8(sha),
			Virtual:          true,
		})
	} else {
		for i, rev := range revs {
			rfc, disp := formatScriptRevTime(rev.ChangedAt)
			items = append(items, scriptRevisionListItemJSON{
				Version:             rev.Version,
				Kind:                rev.Kind,
				Current:             i == 0,
				ChangedAt:           rfc,
				ChangedAtDisplay:    disp,
				ActorName:           rev.ActorName,
				Note:                rev.Note,
				Title:               rev.Title,
				SHA256:              rev.SHA256,
				ShortSHA:            shortSHA8(rev.SHA256),
				RestoredFromVersion: rev.RestoredFromVersion,
				SyncBatchID:         rev.SyncBatchID,
			})
		}
	}

	var syncBatches []syncBatchJSON
	if kind == ScriptEntityPostScript && hasRS {
		syncBatches = s.buildSyncBatchesJSON(r.Context(), rs, id)
	}

	writeJSONStatus(w, http.StatusOK, map[string]any{
		"ok":           true,
		"entity_kind":  kind,
		"entity_id":    id,
		"title":        title,
		"badge":        badge,
		"can_restore":  info.User.Role != "observer",
		"max_keep":     ScriptRevisionMaxKeep,
		"revisions":    items,
		"sync_batches": syncBatches,
	})
}

func (s *Server) buildSyncBatchesJSON(ctx context.Context, rs ScriptRevisionStore, postScriptID int64) []syncBatchJSON {
	batches, err := rs.ListPostScriptSyncBatches(ctx, postScriptID, 20)
	if err != nil || len(batches) == 0 {
		return nil
	}
	out := make([]syncBatchJSON, 0, len(batches))
	for _, b := range batches {
		batchRevs, err := rs.ListSyncBatchRevisions(ctx, b.ID)
		if err != nil || len(batchRevs) == 0 {
			continue
		}
		_, createdDisp := formatScriptRevTime(b.CreatedAt)
		var rbDisp string
		if b.RolledBackAt != nil && !b.RolledBackAt.IsZero() {
			_, rbDisp = formatScriptRevTime(*b.RolledBackAt)
		}
		targets := make([]syncBatchTargetJSON, 0, len(batchRevs))
		for _, r := range batchRevs {
			keyPrefix := "windows"
			osLabel := "Windows"
			if r.EntityKind == ScriptEntityUbuntu {
				keyPrefix = "ubuntu"
				osLabel = "Ubuntu"
			}
			curTitle := r.Title
			if r.EntityKind == ScriptEntityWindows {
				if v, verr := s.Store.WindowsAnswer(ctx, r.EntityID); verr == nil {
					curTitle = v.Title
				} else {
					continue
				}
			} else if r.EntityKind == ScriptEntityUbuntu {
				if f, ferr := s.Store.UbuntuAutoinstall(ctx, r.EntityID); ferr == nil {
					curTitle = f.Title
				} else {
					continue
				}
			}
			prevText, prevErr := rs.PreviousScriptTextRevision(ctx, r.EntityKind, r.EntityID, r.Version)
			canRollback := prevErr == nil && prevText.Content != nil
			latestText, latestErr := rs.LatestScriptTextRevision(ctx, r.EntityKind, r.EntityID)
			var currentVer int64 = r.Version
			var modifiedAfter bool
			var modifiedBy, modifiedAt string
			if latestErr == nil {
				currentVer = latestText.Version
				if latestText.Version > r.Version {
					modifiedAfter = true
					modifiedBy = latestText.ActorName
					_, modifiedAt = formatScriptRevTime(latestText.ChangedAt)
				}
			}
			targets = append(targets, syncBatchTargetJSON{
				Key:           fmt.Sprintf("%s:%d", keyPrefix, r.EntityID),
				EntityKind:    r.EntityKind,
				EntityID:      r.EntityID,
				Title:         fmt.Sprintf("#%d %s", r.EntityID, curTitle),
				OSLabel:       osLabel,
				SyncVersion:   r.Version,
				PrevVersion:   prevText.Version,
				CurrentVer:    currentVer,
				ModifiedAfter: modifiedAfter,
				ModifiedBy:    modifiedBy,
				ModifiedAt:    modifiedAt,
				CanRollback:   canRollback,
				DefaultCheck:  canRollback && !modifiedAfter,
			})
		}
		if len(targets) == 0 {
			continue
		}
		out = append(out, syncBatchJSON{
			ID:                b.ID,
			PostScriptVersion: b.PostScriptVersion,
			ActorName:         b.ActorName,
			CreatedAtDisplay:  createdDisp,
			RolledBackAt:      rbDisp,
			Targets:           targets,
		})
	}
	return out
}

func (s *Server) scriptRevisionDetail(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	lang := normalizeLanguage(info.User.Language)
	kind, ok := parseScriptEntityKindParam(r.PathValue("kind"))
	if !ok {
		writeJSONStatus(w, http.StatusNotFound, map[string]any{"ok": false, "detail": translate(lang, "Скрипт не найден")})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	ver, verr := strconv.ParseInt(r.PathValue("version"), 10, 64)
	if err != nil || verr != nil || id <= 0 || ver <= 0 {
		writeJSONStatus(w, http.StatusNotFound, map[string]any{"ok": false, "detail": translate(lang, "Версия не найдена")})
		return
	}

	mode := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("mode")))
	if mode != "full" {
		mode = "diff"
	}
	compare := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("compare")))
	if compare != "current" {
		compare = "prev"
	}

	rs, hasRS := s.scriptRevisionStore()
	if !hasRS {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "detail": translate(lang, "История версий недоступна")})
		return
	}

	rev, err := rs.GetScriptRevision(r.Context(), kind, id, ver)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) && ver == 1 {
			title, _, sha, createdAt, curContent, _, herr := s.loadScriptEntityHeader(r.Context(), kind, id, lang)
			if herr == nil {
				rfc, disp := formatScriptRevTime(createdAt)
				writeJSONStatus(w, http.StatusOK, map[string]any{
					"ok":                 true,
					"version":            1,
					"kind":               ScriptRevCreated,
					"current":            true,
					"virtual":            true,
					"changed_at":         rfc,
					"changed_at_display": disp,
					"title":              title,
					"sha256":             sha,
					"short_sha":          shortSHA8(sha),
					"mode":               "full",
					"lines":              SplitTextLines(curContent),
				})
				return
			}
		}
		writeJSONStatus(w, http.StatusNotFound, map[string]any{"ok": false, "detail": translate(lang, "Версия не найдена")})
		return
	}

	latest, _ := rs.LatestScriptRevision(r.Context(), kind, id)
	isCurrent := latest.Version == rev.Version
	rfc, disp := formatScriptRevTime(rev.ChangedAt)

	resp := map[string]any{
		"ok":                    true,
		"version":               rev.Version,
		"latest_version":        latest.Version,
		"kind":                  rev.Kind,
		"current":               isCurrent,
		"changed_at":            rfc,
		"changed_at_display":    disp,
		"actor_name":            rev.ActorName,
		"note":                  rev.Note,
		"title":                 rev.Title,
		"description":           rev.Description,
		"sha256":                rev.SHA256,
		"short_sha":             shortSHA8(rev.SHA256),
		"restored_from_version": rev.RestoredFromVersion,
		"mode":                  mode,
		"compare":               compare,
	}

	if rev.Kind == ScriptRevMetadata {
		var metaChanges []scriptMetaChangeJSON
		var prevTitle, prevDesc string
		if prevRev, perr := rs.GetScriptRevision(r.Context(), kind, id, rev.Version-1); perr == nil {
			prevTitle = prevRev.Title
			prevDesc = prevRev.Description
		}
		if prevTitle != rev.Title {
			metaChanges = append(metaChanges, scriptMetaChangeJSON{
				Label: translate(lang, "Название"),
				Old:   prevTitle,
				New:   rev.Title,
			})
		}
		if prevDesc != rev.Description {
			metaChanges = append(metaChanges, scriptMetaChangeJSON{
				Label: translate(lang, "Описание"),
				Old:   prevDesc,
				New:   rev.Description,
			})
		}
		resp["meta_changes"] = metaChanges
		writeJSONStatus(w, http.StatusOK, resp)
		return
	}

	revText := ""
	if rev.Content != nil {
		revText = *rev.Content
	}
	if mode == "full" || rev.Kind == ScriptRevCreated {
		resp["mode"] = "full"
		resp["lines"] = SplitTextLines(revText)
		writeJSONStatus(w, http.StatusOK, resp)
		return
	}

	var baseRev ScriptRevision
	var baseErr error
	if compare == "current" && !isCurrent {
		baseRev, baseErr = rs.LatestScriptTextRevision(r.Context(), kind, id)
	} else {
		baseRev, baseErr = rs.PreviousScriptTextRevision(r.Context(), kind, id, rev.Version)
	}
	if baseErr != nil || baseRev.Content == nil {
		resp["mode"] = "full"
		resp["lines"] = SplitTextLines(revText)
		writeJSONStatus(w, http.StatusOK, resp)
		return
	}
	resp["compare_version"] = baseRev.Version

	var diffLines []TextDiffLine
	if kind == ScriptEntityPostScript {
		var baseMeta, curMeta postScriptRevMeta
		_ = json.Unmarshal(baseRev.Meta, &baseMeta)
		_ = json.Unmarshal(rev.Meta, &curMeta)
		if baseMeta.Phase != curMeta.Phase || !strings.EqualFold(baseMeta.ScriptType, curMeta.ScriptType) {
			diffLines = append(diffLines, TextDiffLine{Type: "hunk", Text: "@@ " + translate(lang, "параметры выполнения") + " @@"})
			if !strings.EqualFold(baseMeta.ScriptType, curMeta.ScriptType) {
				diffLines = append(diffLines, TextDiffLine{Type: "del", Text: "type: ." + baseMeta.ScriptType})
				diffLines = append(diffLines, TextDiffLine{Type: "add", Text: "type: ." + curMeta.ScriptType})
			}
			if baseMeta.Phase != curMeta.Phase {
				diffLines = append(diffLines, TextDiffLine{Type: "del", Text: "phase: " + baseMeta.Phase})
				diffLines = append(diffLines, TextDiffLine{Type: "add", Text: "phase: " + curMeta.Phase})
			}
		}
	}

	var textDiff []TextDiffLine
	if compare == "current" && !isCurrent {
		// Show what will change if we restore rev over current.
		textDiff = ComputeUnifiedDiff(*baseRev.Content, revText, 3)
	} else {
		textDiff = ComputeUnifiedDiff(*baseRev.Content, revText, 3)
	}
	diffLines = append(diffLines, textDiff...)
	resp["lines"] = diffLines
	writeJSONStatus(w, http.StatusOK, resp)
}

func (s *Server) restoreSingleScriptRevision(r *http.Request, kind string, id, targetVersion int64, customNote string) (int64, int, string) {
	ctx := r.Context()
	actor := requestInfo(r).User
	rs, hasRS := s.scriptRevisionStore()
	if !hasRS {
		return 0, http.StatusServiceUnavailable, "История версий недоступна"
	}
	target, err := rs.GetScriptRevision(ctx, kind, id, targetVersion)
	if err != nil {
		return 0, http.StatusNotFound, "Версия не найдена"
	}
	latest, err := rs.LatestScriptRevision(ctx, kind, id)
	if err == nil && latest.Version == target.Version && customNote == "" {
		return 0, http.StatusBadRequest, "Эта версия уже является текущей"
	}
	note := customNote
	if note == "" {
		note = fmt.Sprintf("Восстановлена версия v%d", target.Version)
	}

	switch kind {
	case ScriptEntityWindows:
		s.windowsMu.Lock()
		cur, cerr := s.Store.WindowsAnswer(ctx, id)
		if cerr != nil {
			s.windowsMu.Unlock()
			return 0, http.StatusNotFound, "Скрипт не найден"
		}
		if target.Kind == ScriptRevMetadata || target.Content == nil {
			if err := s.Store.SetWindowsAnswerMetadata(ctx, id, target.Title, target.Description); err != nil {
				s.windowsMu.Unlock()
				return 0, http.StatusServiceUnavailable, "Не удалось восстановить свойства скрипта"
			}
			s.windowsMu.Unlock()
			cur.Title = target.Title
			cur.Description = target.Description
			s.recordWindowsAnswerRevision(ctx, actor, cur, nil, ScriptRevRestored, note, target.Version, 0)
			s.InvalidateResourceAuthorsCache()
		} else {
			xmlBytes := []byte(*target.Content)
			if len(xmlBytes) > maxWindowsAnswerBytes || ValidateWindowsAnswer(xmlBytes) != nil {
				s.windowsMu.Unlock()
				return 0, http.StatusUnprocessableEntity, "Содержимое версии не прошло проверку XML"
			}
			updated, status, msg := s.updateWindowsAnswer(r, id, target.Title, target.Description, xmlBytes)
			s.windowsMu.Unlock()
			if status != 0 {
				return 0, status, msg
			}
			if data, derr := unattend.LoadData(); derr == nil {
				if cfg, _, oerr := unattend.Open(data, xmlBytes); oerr == nil {
					s.syncWindowsAnswerPostScriptLinks(ctx, updated.ID, cfg.ScriptSettings.Scripts)
				}
			}
			s.recordWindowsAnswerRevision(ctx, actor, updated, xmlBytes, ScriptRevRestored, note, target.Version, 0)
		}

	case ScriptEntityUbuntu:
		cur, cerr := s.Store.UbuntuAutoinstall(ctx, id)
		if cerr != nil {
			return 0, http.StatusNotFound, "Скрипт не найден"
		}
		if target.Kind == ScriptRevMetadata || target.Content == nil {
			if err := s.Store.SetUbuntuAutoinstallMetadata(ctx, id, target.Title, target.Description); err != nil {
				return 0, http.StatusServiceUnavailable, "Не удалось восстановить свойства скрипта"
			}
			cur.Title = target.Title
			cur.Description = target.Description
			s.recordUbuntuAutoinstallRevision(ctx, actor, cur, 0, "", ScriptRevRestored, note, target.Version, 0)
			s.InvalidateResourceAuthorsCache()
		} else {
			var meta ubuntuAutoinstallRevMeta
			_ = json.Unmarshal(target.Meta, &meta)
			userData := []byte(*target.Content)
			sum := sha256.Sum256(userData)
			digest := hex.EncodeToString(sum[:])
			srcKind := meta.SourceKind
			if srcKind == "" {
				srcKind = cur.SourceKind
			}
			updated, err := s.Store.UpdateUbuntuAutoinstall(ctx, UbuntuAutoinstallFile{
				ID:          id,
				Title:       target.Title,
				Description: target.Description,
				SourceKind:  srcKind,
				Values:      meta.Values,
				UserData:    userData,
				SHA256:      digest,
				State:       "validated",
				DiskMode:    meta.DiskMode,
				DiskSerial:  meta.DiskSerial,
			})
			if err != nil {
				var pgErr *pgconn.PgError
				if errors.As(err, &pgErr) && pgErr.Code == "23505" {
					return 0, http.StatusConflict, "Такой скрипт Ubuntu Autoinstall уже загружен под другим номером"
				}
				return 0, http.StatusServiceUnavailable, "Не удалось восстановить файл Autoinstall"
			}
			s.syncUbuntuAnswerPostScriptLinks(ctx, updated.ID, meta.PostScriptID, meta.PostScriptSyncedSHA, meta.Values.PostInstallScript)
			s.recordUbuntuAutoinstallRevision(ctx, actor, updated, meta.PostScriptID, meta.PostScriptSyncedSHA, ScriptRevRestored, note, target.Version, 0)
			s.InvalidateResourceAuthorsCache()
		}

	case ScriptEntityPostScript:
		psStore, ok := s.postScriptStore()
		if !ok {
			return 0, http.StatusServiceUnavailable, "Раздел пост-скриптов недоступен"
		}
		cur, cerr := psStore.PostScript(ctx, id)
		if cerr != nil {
			return 0, http.StatusNotFound, "Пост-скрипт не найден"
		}
		next := cur
		next.Name = target.Title
		next.Description = target.Description
		next.UpdatedBy = actor.ID
		if target.Kind != ScriptRevMetadata && target.Content != nil {
			var meta postScriptRevMeta
			_ = json.Unmarshal(target.Meta, &meta)
			if meta.OSKind != "" {
				next.OSKind = meta.OSKind
			}
			if meta.ScriptType != "" {
				next.ScriptType = meta.ScriptType
			}
			if meta.Phase != "" {
				next.Phase = meta.Phase
			}
			next.Content = *target.Content
		}
		norm, errMsg := normalizePostScript(next)
		if errMsg != "" {
			return 0, http.StatusBadRequest, errMsg
		}
		saved, err := psStore.UpdatePostScript(ctx, norm)
		if err != nil {
			return 0, http.StatusServiceUnavailable, "Не удалось восстановить пост-скрипт"
		}
		s.recordPostScriptRevision(ctx, actor, saved, ScriptRevRestored, note, target.Version)
	case ScriptEntityLinuxAnswer:
		laStore, ok := s.linuxAnswerStore()
		if !ok {
			return 0, http.StatusServiceUnavailable, "Раздел скриптов Linux недоступен"
		}
		cur, cerr := laStore.LinuxAnswerByID(ctx, id)
		if cerr != nil {
			return 0, http.StatusNotFound, "Скрипт Linux не найден"
		}
		next := cur
		next.Title = target.Title
		next.Description = target.Description
		uid := actor.ID
		next.UpdatedBy = &uid
		if target.Kind != ScriptRevMetadata && target.Content != nil {
			next.Content = *target.Content
		}
		saved, err := laStore.UpdateLinuxAnswer(ctx, next)
		if err != nil {
			return 0, http.StatusServiceUnavailable, "Не удалось восстановить скрипт Linux"
		}
		s.recordLinuxAnswerRevision(ctx, actor, saved, ScriptRevRestored, note, target.Version)
	}

	newLatest, _ := rs.LatestScriptRevision(ctx, kind, id)
	_ = s.Store.Audit(ctx, actor.ID, "script.restore", "ok", fmt.Sprintf("kind=%s id=%d from=v%d to=v%d", kind, id, target.Version, newLatest.Version))
	return newLatest.Version, 0, ""
}

func (s *Server) scriptRevisionRestore(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	lang := normalizeLanguage(info.User.Language)
	kind, ok := parseScriptEntityKindParam(r.PathValue("kind"))
	if !ok {
		writeJSONStatus(w, http.StatusNotFound, map[string]any{"ok": false, "detail": translate(lang, "Скрипт не найден")})
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSONStatus(w, http.StatusNotFound, map[string]any{"ok": false, "detail": translate(lang, "Скрипт не найден")})
		return
	}
	targetVer, err := strconv.ParseInt(strings.TrimSpace(r.FormValue("version")), 10, 64)
	if err != nil || targetVer <= 0 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"ok": false, "detail": translate(lang, "Укажите версию для восстановления")})
		return
	}

	newVer, status, msg := s.restoreSingleScriptRevision(r, kind, id, targetVer, "")
	if status != 0 {
		writeJSONStatus(w, status, map[string]any{"ok": false, "detail": translate(lang, msg)})
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]any{
		"ok":      true,
		"version": newVer,
		"message": fmt.Sprintf(translate(lang, "Восстановлена версия v%d (создана v%d)"), targetVer, newVer),
	})
}

func (s *Server) postScriptSyncBatchRollback(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	lang := normalizeLanguage(info.User.Language)
	psID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	batchID, berr := strconv.ParseInt(r.PathValue("batch_id"), 10, 64)
	if err != nil || berr != nil || psID <= 0 || batchID <= 0 {
		writeJSONStatus(w, http.StatusNotFound, map[string]any{"ok": false, "detail": translate(lang, "Синхронизация не найдена")})
		return
	}
	rs, hasRS := s.scriptRevisionStore()
	if !hasRS {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "detail": translate(lang, "История версий недоступна")})
		return
	}
	batch, err := rs.GetPostScriptSyncBatch(r.Context(), batchID)
	if err != nil || batch.PostScriptID != psID {
		writeJSONStatus(w, http.StatusNotFound, map[string]any{"ok": false, "detail": translate(lang, "Синхронизация не найдена")})
		return
	}
	if err := r.ParseForm(); err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"ok": false, "detail": translate(lang, "Некорректный запрос")})
		return
	}
	selected := map[string]bool{}
	for _, t := range r.PostForm["target"] {
		selected[strings.TrimSpace(t)] = true
	}
	if len(selected) == 0 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]any{"ok": false, "detail": translate(lang, "Выберите хотя бы один файл ответов для отката")})
		return
	}

	batchRevs, err := rs.ListSyncBatchRevisions(r.Context(), batchID)
	if err != nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "detail": translate(lang, "Не удалось загрузить список файлов синхронизации")})
		return
	}

	restored := 0
	var failed []string
	note := fmt.Sprintf("Откат синхронизации #%d", batchID)
	for _, br := range batchRevs {
		prefix := "windows"
		if br.EntityKind == ScriptEntityUbuntu {
			prefix = "ubuntu"
		}
		key := fmt.Sprintf("%s:%d", prefix, br.EntityID)
		if !selected[key] {
			continue
		}
		prevRev, perr := rs.PreviousScriptTextRevision(r.Context(), br.EntityKind, br.EntityID, br.Version)
		if perr != nil || prevRev.Content == nil {
			failed = append(failed, fmt.Sprintf("#%d", br.EntityID))
			continue
		}
		_, status, _ := s.restoreSingleScriptRevision(r, br.EntityKind, br.EntityID, prevRev.Version, note)
		if status != 0 {
			failed = append(failed, fmt.Sprintf("#%d", br.EntityID))
			continue
		}
		restored++
	}
	if restored > 0 {
		_ = rs.MarkPostScriptSyncBatchRolledBack(r.Context(), batchID)
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "post_script.sync_rollback", "ok", fmt.Sprintf("script=%d batch=%d restored=%d failed=%d", psID, batchID, restored, len(failed)))

	if len(failed) > 0 {
		writeJSONStatus(w, http.StatusOK, map[string]any{
			"ok":       restored > 0,
			"restored": restored,
			"failed":   failed,
			"message":  fmt.Sprintf(translate(lang, "Откачено файлов: %d; с ошибкой: %s"), restored, strings.Join(failed, ", ")),
		})
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]any{
		"ok":       true,
		"restored": restored,
		"message":  fmt.Sprintf(translate(lang, "Откачено файлов ответов: %d"), restored),
	})
}
