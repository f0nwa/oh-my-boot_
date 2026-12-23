package control

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"omb/internal/agent"
)

// Preparation outlives browser disconnects. Its result belongs to the saved
// source/configuration, so every entry sharing those files sees the same state.
func (s *Server) prepareDownload(requestCtx context.Context, item Installation, actor int64) error {
	return s.prepareDownloadWithStage(requestCtx, item, actor, nil)
}

func (s *Server) prepareDownloadWithStage(requestCtx context.Context, item Installation, actor int64, setStage func(string)) error {
	report := func(stage string) {
		if setStage != nil {
			setStage(stage)
		}
	}
	s.windowsMu.Lock()
	defer s.windowsMu.Unlock()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(requestCtx), 21*time.Minute)
	defer cancel()
	sources, err := s.Store.BootProfiles(ctx)
	if err != nil {
		return err
	}
	var sourceID int64
	var selectedSource BootProfile
	for _, source := range sources {
		if source.ID == item.BootProfileID {
			selectedSource = source
			if source.Kind == BootProfileUbuntuISO {
				report("ubuntu_iso")
				return s.prepareUbuntuDownload(ctx, source, actor)
			}
			if source.Kind == BootProfileUbuntuBuiltin {
				report("ubuntu_check")
				return s.checkUbuntuReadiness(ctx)
			}
			if source.Kind == BootProfileMemtestISO {
				if source.MemtestState != "ready" {
					return fmt.Errorf("Образ Memtest86+ недоступен")
				}
				return nil
			}
			if source.Kind == BootProfileLinuxISO {
				report("linux_iso")
				return s.prepareLinuxDownload(ctx, source, item)
			}
			sourceID = source.WindowsProfileID
		}
	}
	var profile WindowsProfile
	var wimInfo agent.WindowsWIMInfo
	var installFile string
	var driverBootImageID int64
	var driverBootProfileID int64
	if selectedSource.Kind == BootProfileCustomWinPEWIM {
		wimStore, ok := s.windowsWIMStore()
		if !ok {
			return fmt.Errorf("Хранилище WIM-образов недоступно")
		}
		bootImgID := selectedSource.BootImageID
		if bootImgID <= 0 {
			bootImgID = item.BootImageID
		}
		bootImg, err := wimStore.GetWindowsBootImage(ctx, bootImgID)
		if err != nil || bootImg.State != "ready" {
			return fmt.Errorf("Выбранный boot.wim не найден или не готов")
		}
		return nil
	}
	if selectedSource.Kind == BootProfileWindowsWIM {
		wimStore, ok := s.windowsWIMStore()
		if !ok {
			return fmt.Errorf("Хранилище WIM-образов недоступно")
		}
		bootImg, err := wimStore.GetWindowsBootImage(ctx, item.BootImageID)
		if err != nil || bootImg.State != "ready" || !bootImg.HasSetupExe {
			return fmt.Errorf("Выбранный boot.wim не найден или не готов")
		}
		instImg, err := wimStore.GetWindowsInstallImage(ctx, item.InstallImageID)
		if err != nil || instImg.State != "ready" {
			return fmt.Errorf("Выбранный install.wim не найден или не готов")
		}
		wimInfo = instImg.WIMInfo
		installFile = instImg.InstallFile
		if bootImg.SourceKind == WIMSourceKindFile {
			driverBootImageID = bootImg.ID
		} else if bootImg.WindowsProfileID > 0 {
			driverBootProfileID = bootImg.WindowsProfileID
		}
	} else {
		if sourceID <= 0 {
			return fmt.Errorf("Источник загрузки недоступен")
		}
		profiles, err := s.Store.WindowsProfiles(ctx)
		if err != nil {
			return err
		}
		for _, p := range profiles {
			if p.ID == sourceID {
				profile = p
			}
		}
		if profile.ID == 0 {
			return fmt.Errorf("Источник загрузки недоступен")
		}
		report("iso")
		wimInfo, err = s.prepareDownloadISO(ctx, profile, actor)
		if err != nil {
			return err
		}
		if item.InstallImageID > 0 {
			if wimStore, ok := s.windowsWIMStore(); ok {
				if instImg, err := wimStore.GetWindowsInstallImage(ctx, item.InstallImageID); err == nil && instImg.State == "ready" {
					wimInfo = instImg.WIMInfo
					installFile = instImg.InstallFile
					if item.DriverConfigID == 0 {
						if wimAPI := s.windowsWIMAPI(); wimAPI != nil {
							report("install_wim")
							if _, prepErr := wimAPI.PrepareInstallImage(ctx, agent.WindowsInstallImageRequest{
								ID:           instImg.ID,
								StorageRoot:  instImg.StorageRoot,
								RelativePath: instImg.Path,
								Size:         instImg.Size,
								Modified:     instImg.Modified,
								ISOProfileID: profile.ID,
							}); prepErr != nil {
								return fmt.Errorf("Не удалось подготовить скрипт запуска для install.wim")
							}
						}
					}
				}
			}
		}
		if item.BootImageID > 0 {
			if wimStore, ok := s.windowsWIMStore(); ok {
				if bootImg, err := wimStore.GetWindowsBootImage(ctx, item.BootImageID); err == nil && bootImg.State == "ready" {
					if bootImg.SourceKind == WIMSourceKindFile {
						driverBootImageID = bootImg.ID
					} else if bootImg.WindowsProfileID > 0 {
						driverBootProfileID = bootImg.WindowsProfileID
					}
				}
			}
		}
	}
	if item.DriverConfigID == 0 {
		if profile.BootMode == "" {
			return s.checkPreparedAnswerCompatibility(ctx, item.AnswerID, wimInfo)
		}
		return nil
	}
	configs, err := s.Store.DriverConfigs(ctx)
	if err != nil {
		return err
	}
	for _, config := range configs {
		if config.ID == item.DriverConfigID {
			if profile.BootMode == "" {
				if compatErr := s.checkPreparedAnswerCompatibility(ctx, config.AnswerID, wimInfo); compatErr != nil {
					_ = s.Store.SetDriverConfigResult(ctx, config.ID, "error", agent.DriverBuildResult{}, compatErr.Error())
					return compatErr
				}
			}
			if config.State == "ready" {
				return nil
			}
			report("winpe")
			if err := s.Store.SetDriverConfigResult(ctx, config.ID, "preparing", agent.DriverBuildResult{}, ""); err != nil {
				return err
			}
			var result agent.DriverBuildResult
			var problem error
			if s.DriverConfigs == nil {
				problem = fmt.Errorf("Подготовка WinPE недоступна")
			} else {
				buildCtx, stop := context.WithTimeout(ctx, 15*time.Minute)
				req := agent.DriverBuildRequest{
					ConfigID:       config.ID,
					ProfileID:      profile.ID,
					BootImageID:    driverBootImageID,
					BootProfileID:  driverBootProfileID,
					InstallImageID: item.InstallImageID,
					InstallFile:    installFile,
					AnswerID:       config.AnswerID,
					PackageINFs:    config.PackageINFs,
				}
				result, problem = s.DriverConfigs.PrepareDriverConfig(buildCtx, req)
				stop()
			}
			finalCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer stop()
			if problem != nil {
				message := "Не удалось подготовить WinPE. Проверьте доступность Agent, пакеты драйверов и журнал omb-agent."
				_ = s.Store.SetDriverConfigResult(finalCtx, config.ID, "error", agent.DriverBuildResult{}, message)
				return fmt.Errorf("%s", message)
			}
			return s.Store.SetDriverConfigResult(finalCtx, config.ID, "ready", result, "")
		}
	}
	return fmt.Errorf("Конфигурация не найдена")
}

type ubuntuSourceStateStore interface {
	SetUbuntuSourceState(context.Context, int64, string, string) error
}

func (s *Server) prepareUbuntuDownload(ctx context.Context, source BootProfile, actor int64) error {
	writer, ok := s.Store.(ubuntuSourceStateStore)
	if !ok || s.Images == nil || s.UbuntuISO == nil || source.UbuntuSourceID <= 0 || !ubuntuSourceDigest.MatchString(source.UbuntuSHA256) {
		return fmt.Errorf("Подготовка Ubuntu ISO недоступна")
	}
	if source.UbuntuState != "verified" && source.UbuntuState != "preparing" && source.UbuntuState != "ready" && source.UbuntuState != "error" {
		return fmt.Errorf("Образ ещё не проверен")
	}
	if source.UbuntuState == "ready" {
		if _, err := s.ubuntuSourceCatalogFor(ctx, source.UbuntuSourceID, source.UbuntuSHA256); err == nil {
			return nil
		}
	}
	if err := writer.SetUbuntuSourceState(ctx, source.UbuntuSourceID, "preparing", ""); err != nil {
		return err
	}
	var problem error
	catalog, problem := s.Images.Catalog(ctx)
	var selected WindowsProfileSource
	if problem == nil {
		selected, problem = SelectWindowsISO(catalog, source.UbuntuStorageID, source.UbuntuPath, "Ubuntu Desktop", "")
	}
	if problem == nil {
		request := agent.UbuntuISORequest{WindowsISORequest: agent.WindowsISORequest{ID: source.UbuntuSourceID, StorageRoot: selected.StorageRoot, RelativePath: selected.Path, Size: selected.Size, Modified: selected.Modified}, SHA256: source.UbuntuSHA256}
		problem = s.UbuntuISO.PrepareUbuntuISO(ctx, request)
	}
	if problem == nil {
		_, problem = s.ubuntuSourceCatalogFor(ctx, source.UbuntuSourceID, source.UbuntuSHA256)
	}
	finalCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if problem != nil {
		message := "Не удалось подготовить Ubuntu ISO. Проверьте образ, хранилище и службы Agent и Boot."
		_ = writer.SetUbuntuSourceState(finalCtx, source.UbuntuSourceID, "error", message)
		_ = s.Store.Audit(finalCtx, actor, "ubuntu-source.prepare", "error", fmt.Sprintf("id=%d", source.UbuntuSourceID))
		return fmt.Errorf("%s", message)
	}
	if err := writer.SetUbuntuSourceState(finalCtx, source.UbuntuSourceID, "ready", ""); err != nil {
		return err
	}
	_ = s.Store.Audit(finalCtx, actor, "ubuntu-source.prepare", "ok", fmt.Sprintf("id=%d", source.UbuntuSourceID))
	return nil
}

func (s *Server) checkPreparedAnswerCompatibility(ctx context.Context, answerID int64, wim agent.WindowsWIMInfo) error {
	if answerID <= 0 || !wim.Known {
		return nil
	}
	answers, err := s.Store.WindowsAnswers(ctx)
	if err != nil {
		return err
	}
	for _, a := range answers {
		if a.ID == answerID && a.State == "ready" {
			if compat := EvaluateWindowsAnswerCompatibility(a.Target, wim); compat.Status == "incompatible" {
				return fmt.Errorf("Скрипт установки несовместим с образом: %s", strings.Join(compat.Errors, "; "))
			}
			break
		}
	}
	return nil
}

func (s *Server) prepareDownloadISO(ctx context.Context, profile WindowsProfile, actor int64) (agent.WindowsWIMInfo, error) {
	if s.Images != nil {
		catalog, err := s.Images.Catalog(ctx)
		if err != nil {
			return agent.WindowsWIMInfo{}, s.saveDownloadISOError(ctx, profile.ID, "unavailable", "Каталог ISO недоступен")
		}
		if problem := windowsProfileSourceProblem(catalog, profile); problem != nil {
			return agent.WindowsWIMInfo{}, s.saveDownloadISOError(ctx, profile.ID, "unavailable", capitalizeFirst(problem.Error()))
		}
	}
	request := agent.WindowsISORequest{ID: profile.ID, BootMode: profile.BootMode, StorageRoot: profile.StorageRoot, RelativePath: profile.Path, Size: profile.Size, Modified: profile.Modified}
	if profileBootable(profile) {
		if s.WindowsISO == nil {
			return profile.WIMInfo, nil
		}
		if checked, err := s.WindowsISO.CheckWindowsISO(ctx, request); err == nil {
			wim := profile.WIMInfo
			if checked.WIMInfo.Known {
				wim = checked.WIMInfo
				if !profile.WIMInfo.Known {
					_ = s.Store.SetWindowsProfileWIMInfo(ctx, profile.ID, checked.WIMInfo)
				}
			}
			if checked.BootWIMInfo.Known {
				s.saveISOBootWIMInfo(ctx, profile.ID, checked.BootWIMInfo)
			}
			return wim, nil
		}
	}
	if s.Images == nil || s.WindowsISO == nil {
		return agent.WindowsWIMInfo{}, s.saveDownloadISOError(ctx, profile.ID, "error", "Подготовка Windows ISO недоступна")
	}
	if err := s.Store.SetWindowsProfileResult(ctx, profile.ID, "preparing", "", ""); err != nil {
		return agent.WindowsWIMInfo{}, err
	}
	prepCtx, stop := context.WithTimeout(ctx, 5*time.Minute)
	result, err := s.WindowsISO.PrepareWindowsISO(prepCtx, request)
	stop()
	finalCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err != nil {
		message := downloadISOError(err)
		_ = s.Store.Audit(finalCtx, actor, "windows-profile.prepare", "error", fmt.Sprintf("id=%d", profile.ID))
		return agent.WindowsWIMInfo{}, s.saveDownloadISOError(finalCtx, profile.ID, "error", message)
	}
	if ((profile.BootMode == agent.ISOStrelecMode || profile.BootMode == agent.ISOCustomWinPEMode) && result.InstallFile != "") || (profile.BootMode == "" && result.InstallFile != "install.wim" && result.InstallFile != "install.esd") {
		return agent.WindowsWIMInfo{}, s.saveDownloadISOError(finalCtx, profile.ID, "error", "В ISO не найден установочный образ Windows")
	}
	if err := s.Store.SetWindowsProfileResult(finalCtx, profile.ID, "ready", result.InstallFile, ""); err != nil {
		return agent.WindowsWIMInfo{}, err
	}
	if result.WIMInfo.Known {
		if err := s.Store.SetWindowsProfileWIMInfo(finalCtx, profile.ID, result.WIMInfo); err != nil {
			return agent.WindowsWIMInfo{}, err
		}
	}
	if result.BootWIMInfo.Known {
		s.saveISOBootWIMInfo(finalCtx, profile.ID, result.BootWIMInfo)
	}
	_ = s.Store.Audit(finalCtx, actor, "windows-profile.prepare", "ok", fmt.Sprintf("id=%d", profile.ID))
	return result.WIMInfo, nil
}

func (s *Server) saveDownloadISOError(ctx context.Context, id int64, state, message string) error {
	if err := s.Store.SetWindowsProfileResult(ctx, id, state, "", message); err != nil {
		return fmt.Errorf("Не удалось сохранить результат подготовки")
	}
	return fmt.Errorf("%s", message)
}

func downloadISOError(err error) string {
	// Only allowlisted causes cross the Agent/UI boundary. Raw subprocess
	// errors can include host paths or credentials and must not reach the page.
	text := err.Error()
	switch {
	case strings.Contains(text, "not-windows-installer"):
		return "В ISO не найдены файлы установщика Windows. Для Ubuntu и сервисных WinPE нужен другой способ загрузки."
	case strings.Contains(text, "source-unavailable"):
		return "Исходный ISO изменился или недоступен. Проверьте хранилище и обновите каталог."
	case strings.Contains(text, "DeadlineExceeded") || strings.Contains(text, "deadline exceeded"):
		return "Подготовка ISO заняла больше пяти минут. Проверьте хранилище и журнал omb-agent."
	default:
		return "Не удалось подготовить ISO. Проверьте формат образа, доступность хранилища и журнал omb-agent."
	}
}

// needsDownloadPreparation reports whether saving item still requires background
// ISO preparation, install.wim helper staging, or WinPE driver build.
func (s *Server) needsDownloadPreparation(ctx context.Context, item Installation) bool {
	sources, err := s.Store.BootProfiles(ctx)
	if err != nil {
		return true
	}
	var selectedSource BootProfile
	foundSource := false
	for _, src := range sources {
		if src.ID == item.BootProfileID {
			selectedSource = src
			foundSource = true
			break
		}
	}
	if !foundSource {
		return true
	}
	switch selectedSource.Kind {
	case BootProfileUbuntuBuiltin:
		return false
	case BootProfileUbuntuISO:
		return selectedSource.UbuntuState != "ready"
	case BootProfileWindowsWIM:
		if item.DriverConfigID == 0 {
			return false
		}
	default:
		profiles, err := s.Store.WindowsProfiles(ctx)
		if err != nil {
			return true
		}
		var profile WindowsProfile
		for _, p := range profiles {
			if p.ID == selectedSource.WindowsProfileID {
				profile = p
				break
			}
		}
		if !profileBootable(profile) {
			return true
		}
		if item.InstallImageID > 0 && item.DriverConfigID == 0 {
			return true
		}
	}
	if item.DriverConfigID > 0 {
		configs, err := s.Store.DriverConfigs(ctx)
		if err != nil {
			return true
		}
		for _, cfg := range configs {
			if cfg.ID == item.DriverConfigID {
				return cfg.State != "ready"
			}
		}
		return true
	}
	return false
}

func (s *Server) installationPrepare(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeFormOperationError(w, r, http.StatusBadRequest, "Неверная загрузка")
		return
	}
	items, err := s.Store.Installations(r.Context())
	if err != nil {
		writeFormOperationError(w, r, http.StatusServiceUnavailable, "Не удалось прочитать загрузки")
		return
	}
	for _, item := range items {
		if item.ID == id {
			if sources, err := s.installationMenuSources(r.Context()); err == nil {
				if profiles, err := s.Store.WindowsProfiles(r.Context()); err == nil {
					if s.installationMaintenanceLocked(r.Context(), item, sources, profiles) {
						writeFormOperationError(w, r, http.StatusConflict, "Хранилище или образ в режиме обслуживания")
						return
					}
				}
			}
			job, added := s.enqueueDownloadPreparation(item, requestInfo(r).User)
			if acceptsJSON(r) {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusAccepted)
				_, _ = fmt.Fprintf(w, `{"ok":true,"id":%q,"queued":%t}`, job.ID, added)
				return
			}
			message := "Подготовка поставлена в очередь. Окно можно закрыть."
			if !added {
				message = "Подготовка этой загрузки уже выполняется или стоит в очереди."
			}
			http.Redirect(w, r, "/installations?message="+url.QueryEscape(message), http.StatusSeeOther)
			return
		}
	}
	writeFormOperationError(w, r, http.StatusNotFound, "Загрузка не найдена")
}
