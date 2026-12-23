package control

import (
	"context"
	"fmt"
	"net/http"
	"path"
	"strconv"
	"strings"
)

type installationRestoreChangeJSON struct {
	Op      string `json:"op"`
	Prefix  string `json:"prefix"`
	OldText string `json:"old_text,omitempty"`
	NewText string `json:"new_text,omitempty"`
	OldCode bool   `json:"old_code,omitempty"`
	NewCode bool   `json:"new_code,omitempty"`
	Glue    string `json:"glue,omitempty"`
}

type installationRestoreCheckResult struct {
	Missing []string
	Changes []installationRestoreChangeJSON
}

func (s *Server) buildInstallationSnapshotFromData(ctx context.Context, raw InstallationRevisionSnapshot) installationSnapshot {
	snap := installationSnapshot{
		Title:              raw.Title,
		Folder:             raw.Folder,
		Source:             InstallationChangeValue{Key: fmt.Sprintf("boot_profile:%d", raw.BootProfileID), Label: fmt.Sprintf("#%d", raw.BootProfileID)},
		OSDriversMode:      raw.OSDriversMode,
		AfterInstallServer: raw.AfterInstallServer,
		AfterInstallClient: raw.AfterInstallClient,
		KernelCmdline:      raw.KernelCmdline,
		Raw:                raw,
	}
	if raw.BootImageID > 0 {
		label := fmt.Sprintf("boot.wim #%d", raw.BootImageID)
		if wimStore, ok := s.windowsWIMStore(); ok {
			if img, err := wimStore.GetWindowsBootImage(ctx, raw.BootImageID); err == nil && strings.TrimSpace(img.Title) != "" {
				label = strings.TrimSpace(img.Title)
			}
		}
		snap.BootImage = &InstallationChangeValue{Key: strconv.FormatInt(raw.BootImageID, 10), Label: label}
	}
	if raw.InstallImageID > 0 {
		label := fmt.Sprintf("install.wim #%d", raw.InstallImageID)
		if wimStore, ok := s.windowsWIMStore(); ok {
			if img, err := wimStore.GetWindowsInstallImage(ctx, raw.InstallImageID); err == nil && strings.TrimSpace(img.Title) != "" {
				label = strings.TrimSpace(img.Title)
			}
		}
		snap.InstallImage = &InstallationChangeValue{Key: strconv.FormatInt(raw.InstallImageID, 10), Label: label}
	}
	answerID := raw.AnswerID
	if raw.DriverConfigID > 0 {
		if cfgs, err := s.Store.DriverConfigs(ctx); err == nil {
			for _, cfg := range cfgs {
				if cfg.ID == raw.DriverConfigID {
					answerID = cfg.AnswerID
					for _, inf := range cfg.PackageINFs {
						name := strings.TrimSuffix(strings.TrimSuffix(path.Base(inf.INFPath), ".inf"), ".INF")
						if name == "" {
							name = inf.INFPath
						}
						snap.WinPEDrivers = append(snap.WinPEDrivers, InstallationChangeValue{
							Key:   inf.PackageSHA256 + ":" + inf.INFPath,
							Label: name,
						})
					}
					break
				}
			}
		}
	}
	if answerID > 0 {
		label := fmt.Sprintf("XML #%d", answerID)
		if v, err := s.Store.WindowsAnswer(ctx, answerID); err == nil && strings.TrimSpace(v.Title) != "" {
			label = strings.TrimSpace(v.Title)
		}
		snap.Script = &InstallationChangeValue{Key: fmt.Sprintf("win:%d", answerID), Label: label}
	} else if raw.AutoinstallID > 0 {
		label := fmt.Sprintf("Autoinstall #%d", raw.AutoinstallID)
		if f, err := s.Store.UbuntuAutoinstall(ctx, raw.AutoinstallID); err == nil && strings.TrimSpace(f.Title) != "" {
			label = strings.TrimSpace(f.Title)
		}
		snap.Script = &InstallationChangeValue{Key: fmt.Sprintf("ubuntu:%d", raw.AutoinstallID), Label: label}
	}
	if raw.OSDriversMode == OSDriversModeManual && len(raw.OSDriverPackIDs) > 0 {
		labels := map[int64]string{}
		if osStore := s.osDriverStore(); osStore != nil {
			if packs, err := osStore.ListOSDriverPacks(ctx); err == nil {
				for _, p := range packs {
					lbl := strings.TrimSpace(p.Title)
					if lbl == "" {
						lbl = p.Slug
					}
					labels[p.ID] = lbl
				}
			}
		}
		for _, pid := range raw.OSDriverPackIDs {
			lbl := labels[pid]
			if lbl == "" {
				lbl = fmt.Sprintf("#%d", pid)
			}
			snap.OSDriverPacks = append(snap.OSDriverPacks, InstallationChangeValue{
				Key:   strconv.FormatInt(pid, 10),
				Label: lbl,
			})
		}
	}
	if swItems := raw.EffectiveSoftwareItems(); len(swItems) > 0 {
		pkgLabels := map[int64]string{}
		bundleLabels := map[int64]string{}
		if swStore := s.softwareStore(); swStore != nil {
			if pkgs, err := swStore.ListSoftwarePackages(ctx); err == nil {
				for _, p := range pkgs {
					lbl := strings.TrimSpace(p.Name)
					if lbl == "" {
						lbl = p.Slug
					}
					pkgLabels[p.ID] = lbl
				}
			}
			if bundles, err := swStore.ListSoftwareBundles(ctx); err == nil {
				for _, b := range bundles {
					bundleLabels[b.ID] = strings.TrimSpace(b.Name)
				}
			}
		}
		for _, it := range swItems {
			if it.Kind == InstallationSoftwareKindBundle {
				lbl := bundleLabels[it.BundleID]
				if lbl == "" {
					lbl = fmt.Sprintf("#%d", it.BundleID)
				}
				snap.SoftwarePackages = append(snap.SoftwarePackages, InstallationChangeValue{
					Key:   it.Token(),
					Label: "Набор «" + lbl + "»",
				})
			} else {
				lbl := pkgLabels[it.PackageID]
				if lbl == "" {
					lbl = fmt.Sprintf("#%d", it.PackageID)
				}
				snap.SoftwarePackages = append(snap.SoftwarePackages, InstallationChangeValue{
					Key:   it.Token(),
					Label: lbl,
				})
			}
		}
	}
	return normalizeSnapshot(snap)
}

func (s *Server) checkInstallationRestorePreflight(ctx context.Context, lang string, cur Installation, curSwItems []InstallationSoftwareItem, target InstallationRevisionSnapshot) installationRestoreCheckResult {
	var res installationRestoreCheckResult

	if target.BootProfileID > 0 && target.BootProfileID != cur.BootProfileID {
		res.Missing = append(res.Missing, translate(lang, "Источник загрузки изменился и не может быть восстановлен"))
	}

	if target.BootImageID > 0 {
		found := false
		if wimStore, ok := s.windowsWIMStore(); ok {
			if _, err := wimStore.GetWindowsBootImage(ctx, target.BootImageID); err == nil {
				found = true
			}
		}
		if !found {
			res.Missing = append(res.Missing, fmt.Sprintf(translate(lang, "Образ boot.wim #%d удалён"), target.BootImageID))
		}
	}

	if target.InstallImageID > 0 {
		found := false
		if wimStore, ok := s.windowsWIMStore(); ok {
			if _, err := wimStore.GetWindowsInstallImage(ctx, target.InstallImageID); err == nil {
				found = true
			}
		}
		if !found {
			res.Missing = append(res.Missing, fmt.Sprintf(translate(lang, "Образ install.wim #%d удалён"), target.InstallImageID))
		}
	}

	effectiveAnswerID := target.AnswerID
	if target.DriverConfigID > 0 {
		found := false
		if cfgs, err := s.Store.DriverConfigs(ctx); err == nil {
			for _, cfg := range cfgs {
				if cfg.ID == target.DriverConfigID {
					found = true
					effectiveAnswerID = cfg.AnswerID
					break
				}
			}
		}
		if !found {
			res.Missing = append(res.Missing, fmt.Sprintf(translate(lang, "Конфигурация драйверов WinPE #%d удалена"), target.DriverConfigID))
		}
	}

	if effectiveAnswerID > 0 {
		v, err := s.Store.WindowsAnswer(ctx, effectiveAnswerID)
		if err != nil {
			res.Missing = append(res.Missing, fmt.Sprintf(translate(lang, "Скрипт установки Windows #%d удалён"), effectiveAnswerID))
		} else if v.State != "ready" {
			res.Missing = append(res.Missing, fmt.Sprintf(translate(lang, "Скрипт установки Windows #%d не готов"), effectiveAnswerID))
		}
	}

	if target.AutoinstallID > 0 {
		f, err := s.Store.UbuntuAutoinstall(ctx, target.AutoinstallID)
		if err != nil {
			res.Missing = append(res.Missing, fmt.Sprintf(translate(lang, "Скрипт Ubuntu Autoinstall #%d удалён"), target.AutoinstallID))
		} else if f.State != "validated" {
			res.Missing = append(res.Missing, fmt.Sprintf(translate(lang, "Скрипт Ubuntu Autoinstall #%d не прошёл проверку"), target.AutoinstallID))
		}
	}

	if target.OSDriversMode == OSDriversModeManual && len(target.OSDriverPackIDs) > 0 {
		existing := map[int64]bool{}
		if osStore := s.osDriverStore(); osStore != nil {
			if packs, err := osStore.ListOSDriverPacks(ctx); err == nil {
				for _, p := range packs {
					existing[p.ID] = true
				}
			}
		}
		for _, pid := range target.OSDriverPackIDs {
			if !existing[pid] {
				res.Missing = append(res.Missing, fmt.Sprintf(translate(lang, "Пакет драйверов ОС #%d удалён"), pid))
			}
		}
	}

	if targetSwItems := target.EffectiveSoftwareItems(); len(targetSwItems) > 0 {
		existingPkgs := map[int64]bool{}
		existingBundles := map[int64]bool{}
		if swStore := s.softwareStore(); swStore != nil {
			if pkgs, err := swStore.ListSoftwarePackages(ctx); err == nil {
				for _, p := range pkgs {
					existingPkgs[p.ID] = true
				}
			}
			if bundles, err := swStore.ListSoftwareBundles(ctx); err == nil {
				for _, b := range bundles {
					existingBundles[b.ID] = true
				}
			}
		}
		for _, it := range targetSwItems {
			if it.Kind == InstallationSoftwareKindBundle {
				if !existingBundles[it.BundleID] {
					res.Missing = append(res.Missing, fmt.Sprintf(translate(lang, "Набор ПО #%d удалён"), it.BundleID))
				}
			} else if !existingPkgs[it.PackageID] {
				res.Missing = append(res.Missing, fmt.Sprintf(translate(lang, "Пакет ПО #%d удалён"), it.PackageID))
			}
		}
	}

	curRaw := InstallationRevisionSnapshot{
		BootProfileID:      cur.BootProfileID,
		Title:              cur.Title,
		Folder:             cur.Folder,
		AnswerID:           cur.AnswerID,
		DriverConfigID:     cur.DriverConfigID,
		BootImageID:        cur.BootImageID,
		InstallImageID:     cur.InstallImageID,
		AutoinstallID:      cur.AutoinstallID,
		OSDriversMode:      cur.OSDriversMode,
		OSDriverPackIDs:    cur.OSDriverPackIDs,
		AfterInstallServer: cur.AfterInstallServer,
		AfterInstallClient: cur.AfterInstallClient,
		KernelCmdline:      cur.KernelCmdline,
		LinuxAnswerID:      cur.LinuxAnswerID,
		LinuxRepoMode:      cur.LinuxRepoMode,
		LinuxRepoSourceID:  cur.LinuxRepoSourceID,
		LinuxMirrorURL:     cur.LinuxMirrorURL,
		SoftwareItems:      curSwItems,
	}
	curSnap := s.buildInstallationSnapshotFromData(ctx, curRaw)
	tgtSnap := s.buildInstallationSnapshotFromData(ctx, target)
	diffs := diffInstallationSnapshots(curSnap, tgtSnap)
	for _, ch := range diffs {
		view := buildInstallationChangeView(lang, ch)
		res.Changes = append(res.Changes, installationRestoreChangeJSON{
			Op:      view.Op,
			Prefix:  view.Prefix,
			OldText: view.OldText,
			NewText: view.NewText,
			OldCode: view.OldCode,
			NewCode: view.NewCode,
			Glue:    view.Glue,
		})
	}
	return res
}

func (s *Server) loadInstallationByID(ctx context.Context, id int64) (Installation, []InstallationSoftwareItem, error) {
	items, err := s.Store.Installations(ctx)
	if err != nil {
		return Installation{}, nil, err
	}
	for _, item := range items {
		if item.ID == id {
			var swItems []InstallationSoftwareItem
			if swStore := s.softwareStore(); swStore != nil {
				swItems, _ = swStore.ListInstallationSoftwareItems(ctx, id)
			}
			return item, swItems, nil
		}
	}
	return Installation{}, nil, fmt.Errorf("not found")
}

func (s *Server) installationRevisionRestoreCheck(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	lang := normalizeLanguage(info.User.Language)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	ver, verr := strconv.ParseInt(r.PathValue("version"), 10, 64)
	if err != nil || verr != nil || id <= 0 || ver <= 0 {
		writeJSONStatus(w, http.StatusNotFound, map[string]any{"ok": false, "detail": translate(lang, "Версия не найдена")})
		return
	}
	rs, ok := s.installationRestoreStore()
	if !ok {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "detail": translate(lang, "Восстановление версий недоступно")})
		return
	}
	rev, err := rs.InstallationRevision(r.Context(), id, ver)
	if err != nil || !rev.HasSnapshot || rev.Snapshot == nil {
		writeJSONStatus(w, http.StatusNotFound, map[string]any{"ok": false, "detail": translate(lang, "Снимок для выбранной версии недоступен")})
		return
	}
	cur, curSwIDs, err := s.loadInstallationByID(r.Context(), id)
	if err != nil {
		writeJSONStatus(w, http.StatusNotFound, map[string]any{"ok": false, "detail": translate(lang, "Загрузка не найдена")})
		return
	}
	var latestVer int64
	if hs := s.installationHistoryStore(); hs != nil {
		if page, perr := hs.InstallationHistory(r.Context(), id, 0, 1); perr == nil {
			latestVer = page.LatestVersion
		}
	}
	check := s.checkInstallationRestorePreflight(r.Context(), lang, cur, curSwIDs, *rev.Snapshot)
	_, dispAt := formatScriptRevTime(rev.ChangedAt)
	writeJSONStatus(w, http.StatusOK, map[string]any{
		"ok":                 true,
		"version":            rev.Version,
		"latest_version":     latestVer,
		"changed_at_display": dispAt,
		"actor_name":         rev.ActorName,
		"can_restore":        len(check.Missing) == 0 && (latestVer == 0 || rev.Version != latestVer),
		"changes":            check.Changes,
		"missing":            check.Missing,
	})
}

func (s *Server) installationRevisionRestore(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	lang := normalizeLanguage(info.User.Language)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	ver, verr := strconv.ParseInt(r.PathValue("version"), 10, 64)
	if err != nil || verr != nil || id <= 0 || ver <= 0 {
		writeJSONStatus(w, http.StatusNotFound, map[string]any{"ok": false, "detail": translate(lang, "Версия не найдена")})
		return
	}
	rs, ok := s.installationRestoreStore()
	hs := s.installationHistoryStore()
	if !ok || hs == nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "detail": translate(lang, "Восстановление версий недоступно")})
		return
	}
	rev, err := rs.InstallationRevision(r.Context(), id, ver)
	if err != nil || !rev.HasSnapshot || rev.Snapshot == nil {
		writeJSONStatus(w, http.StatusNotFound, map[string]any{"ok": false, "detail": translate(lang, "Снимок для выбранной версии недоступен")})
		return
	}

	s.draftMu.Lock()
	cur, curSwIDs, err := s.loadInstallationByID(r.Context(), id)
	if err != nil {
		s.draftMu.Unlock()
		writeJSONStatus(w, http.StatusNotFound, map[string]any{"ok": false, "detail": translate(lang, "Загрузка не найдена")})
		return
	}
	check := s.checkInstallationRestorePreflight(r.Context(), lang, cur, curSwIDs, *rev.Snapshot)
	if len(check.Missing) > 0 {
		s.draftMu.Unlock()
		writeJSONStatus(w, http.StatusConflict, map[string]any{
			"ok":      false,
			"detail":  translate(lang, "Восстановление невозможно — отсутствуют связанные ресурсы"),
			"missing": check.Missing,
		})
		return
	}

	snap := *rev.Snapshot
	item := Installation{
		ID:                 cur.ID,
		BootProfileID:      cur.BootProfileID,
		Title:              snap.Title,
		Folder:             snap.Folder,
		AnswerID:           snap.AnswerID,
		DriverConfigID:     snap.DriverConfigID,
		BootImageID:        snap.BootImageID,
		InstallImageID:     snap.InstallImageID,
		AutoinstallID:      snap.AutoinstallID,
		OSDriversMode:      snap.OSDriversMode,
		OSDriverPackIDs:    append([]int64(nil), snap.OSDriverPackIDs...),
		AfterInstallServer: snap.AfterInstallServer,
		AfterInstallClient: snap.AfterInstallClient,
		KernelCmdline:      snap.KernelCmdline,
		LinuxAnswerID:      snap.LinuxAnswerID,
		LinuxRepoMode:      snap.LinuxRepoMode,
		LinuxRepoSourceID:  snap.LinuxRepoSourceID,
		LinuxMirrorURL:     snap.LinuxMirrorURL,
	}
	opts := InstallationSaveOptions{
		Actor:               info.User,
		SoftwareItems:       append([]InstallationSoftwareItem(nil), snap.EffectiveSoftwareItems()...),
		HasSoftwarePackages: true,
		RestoredFromVersion: rev.Version,
	}
	if draft, ok, derr := s.Store.MenuDraft(r.Context()); derr == nil && ok && draft.InstallationIndex(cur.ID) >= 0 {
		opts.Draft = &draft
	}

	_, _, saveErr := hs.SaveInstallation(r.Context(), item, opts)
	s.draftMu.Unlock()
	if saveErr != nil {
		writeJSONStatus(w, http.StatusConflict, map[string]any{"ok": false, "detail": translate(lang, "Не удалось восстановить версию загрузки") + ": " + saveErr.Error()})
		return
	}

	_ = s.SyncBootAfterInstall(r.Context())
	_ = s.SyncOSDriversPolicy(r.Context())
	_ = s.SyncSoftwarePolicy(r.Context())
	s.InvalidateResourceAuthorsCache()

	var newVer int64
	if page, perr := hs.InstallationHistory(r.Context(), cur.ID, 0, 1); perr == nil {
		newVer = page.LatestVersion
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "installation.restore", "ok", fmt.Sprintf("install_%d from=v%d to=v%d", cur.ID, rev.Version, newVer))

	writeJSONStatus(w, http.StatusOK, map[string]any{
		"ok":      true,
		"version": newVer,
		"message": fmt.Sprintf(translate(lang, "Восстановлена версия v%d (создана v%d)"), rev.Version, newVer),
	})
}
