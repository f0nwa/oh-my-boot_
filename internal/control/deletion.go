package control

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strconv"

	"omb/internal/boot"

	"github.com/jackc/pgx/v5"
)

func deletionID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "Неверный номер записи", http.StatusBadRequest)
		return 0, false
	}
	return id, true
}

func (s *Server) activeMenuContains(ctx context.Context, component installationComponent) (bool, error) {
	reader := s.DeletionMenu
	if reader == nil {
		reader = s.Boot
	}
	if reader == nil {
		return false, fmt.Errorf("boot menu unavailable")
	}
	live, err := reader.CurrentMenu(ctx)
	if err != nil {
		return false, fmt.Errorf("boot menu unavailable: %w", err)
	}
	if len(live) == 0 || len(live) > 256<<10 {
		return false, fmt.Errorf("boot menu is empty or too large")
	}
	versions, err := s.Store.MenuVersions(ctx)
	if err != nil {
		return false, err
	}
	if len(versions) == 0 {
		// A fresh Control has no published snapshot. Only Boot's exact initial
		// diagnostics/local-disk menu proves that no saved entry is in use.
		initial, err := boot.Menu(s.BootBaseURL)
		if err == nil && bytes.Equal(live, initial) {
			return false, nil
		}
		return false, fmt.Errorf("boot menu differs from initial menu")
	}
	for _, version := range versions {
		if version.Active {
			sum := sha256.Sum256(live)
			if hex.EncodeToString(sum[:]) != version.SHA256 || string(live) != version.Script {
				return false, fmt.Errorf("boot menu differs from active database version")
			}
			source, err := s.installationMenuSources(ctx)
			if err != nil {
				return false, err
			}
			for _, placement := range version.Items {
				for _, item := range source.Installations {
					if item.ID == placement.InstallationID && component.matches(placement.Components.apply(item), source.BootProfiles) {
						return true, nil
					}
				}
			}
			return false, nil
		}
	}
	return false, fmt.Errorf("active menu version unavailable")
}

func (s *Server) driverConfigDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := deletionID(w, r)
	if !ok {
		return
	}
	title, status, message := s.removeDriverConfig(r.Context(), requestInfo(r).User.ID, id)
	if status != 0 {
		http.Error(w, message, status)
		return
	}
	msg := "Конфигурация удалена"
	if title != "" {
		msg = fmt.Sprintf("Конфигурация «%s» удалена", title)
	}
	http.Redirect(w, r, "/drivers?message="+url.QueryEscape(msg), http.StatusSeeOther)
}

func (s *Server) removeDriverConfig(ctx context.Context, actorID, id int64) (string, int, string) {
	s.draftMu.Lock()
	defer s.draftMu.Unlock()
	s.menuMu.Lock()
	defer s.menuMu.Unlock()
	s.windowsMu.Lock()
	defer s.windowsMu.Unlock()
	if ctx.Err() != nil {
		return "", http.StatusServiceUnavailable, "Операция прервана"
	}
	if s.Cleanup == nil {
		return "", http.StatusServiceUnavailable, "Очистка файлов недоступна"
	}
	config, err := s.Store.DriverConfig(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", http.StatusNotFound, "Конфигурация не найдена"
	}
	if err != nil {
		return "", http.StatusServiceUnavailable, "Не удалось прочитать конфигурацию"
	}
	active, err := s.activeMenuContains(ctx, installationComponent{driverConfigID: id})
	if err != nil {
		return "", http.StatusServiceUnavailable, "Не удалось проверить меню"
	}
	if active {
		return "", http.StatusConflict, s.auditRejectedDeletion(ctx, actorID, "driver-config.delete", id, "published", "Сначала снимите пункт с публикации меню")
	}
	source, err := s.installationMenuSources(ctx)
	if err != nil {
		return "", http.StatusServiceUnavailable, "Не удалось проверить загрузки"
	}
	for _, item := range source.Installations {
		if (installationComponent{driverConfigID: id}).matches(item, source.BootProfiles) {
			return "", http.StatusConflict, s.auditRejectedDeletion(ctx, actorID, "driver-config.delete", id, fmt.Sprintf("used by installation %d", item.ID), fmt.Sprintf("Объект используется загрузкой № %d", item.ID))
		}
	}

	usage := s.loadDriverUsage(ctx, nil, nil)
	if !usage.Available {
		return "", http.StatusServiceUnavailable, usage.Error
	}
	if len(usage.Configs[id]) > 0 {
		return "", http.StatusConflict, s.auditRejectedDeletion(ctx, actorID, "driver-config.delete", id, "used by draft or active menu", "Конфигурация используется в черновике или опубликованном меню")
	}
	configs, err := s.Store.DriverConfigs(ctx)
	if err != nil {
		return "", http.StatusServiceUnavailable, "Не удалось проверить общие файлы"
	}
	wimKey := config.Build.WIMKey
	if wimKey == "" {
		wimKey, err = s.Cleanup.DriverConfigWIMKey(ctx, id)
		if err != nil {
			return "", http.StatusServiceUnavailable, "Не удалось проверить подготовленные файлы"
		}
	}
	removeWIM := wimKey != ""
	for _, other := range configs {
		if other.ID != id && wimKey != "" && (other.Build.WIMKey == wimKey || (other.Build.WIMKey == "" && reflect.DeepEqual(other.PackageINFs, config.PackageINFs))) {
			removeWIM = false
			break
		}
	}
	if err := s.Cleanup.RemoveDriverConfig(ctx, id, wimKey, removeWIM); err != nil {
		_ = s.Store.Audit(ctx, actorID, "driver-config.delete", "error", fmt.Sprintf("id=%d cleanup", id))
		return "", http.StatusServiceUnavailable, "Не удалось удалить подготовленные файлы"
	}
	if err := s.Store.DeleteDriverConfig(ctx, id); err != nil {
		_ = s.Store.Audit(ctx, actorID, "driver-config.delete", "error", fmt.Sprintf("id=%d database", id))
		return "", http.StatusServiceUnavailable, "Не удалось удалить запись"
	}
	_ = s.Store.Audit(ctx, actorID, "driver-config.delete", "ok", fmt.Sprintf("id=%d", id))
	return config.Title, 0, ""
}

func (s *Server) windowsAnswerDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := deletionID(w, r)
	if !ok {
		return
	}
	title, status, message := s.removeWindowsAnswer(r.Context(), requestInfo(r).User.ID, id)
	if status != 0 {
		http.Error(w, message, status)
		return
	}
	msg := "Скрипт удалён"
	if title != "" {
		msg = fmt.Sprintf("Скрипт «%s» удалён", title)
	}
	http.Redirect(w, r, "/answers?message="+url.QueryEscape(msg), http.StatusSeeOther)
}

func (s *Server) removeWindowsAnswer(ctx context.Context, actorID, id int64) (string, int, string) {
	s.draftMu.Lock()
	defer s.draftMu.Unlock()
	s.menuMu.Lock()
	defer s.menuMu.Unlock()
	s.windowsMu.Lock()
	defer s.windowsMu.Unlock()
	if ctx.Err() != nil {
		return "", http.StatusServiceUnavailable, "Операция прервана"
	}
	if s.Cleanup == nil {
		return "", http.StatusServiceUnavailable, "Очистка файлов недоступна"
	}
	answer, err := s.Store.WindowsAnswer(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", http.StatusNotFound, "Скрипт не найден"
	}
	if err != nil {
		return "", http.StatusServiceUnavailable, "Не удалось прочитать скрипт"
	}
	active, err := s.activeMenuContains(ctx, installationComponent{answerID: id})
	if err != nil {
		return "", http.StatusServiceUnavailable, "Не удалось проверить меню"
	}
	if active {
		return "", http.StatusConflict, s.auditRejectedDeletion(ctx, actorID, "windows-answer.delete", id, "published", "Сначала снимите пункт с публикации меню")
	}
	source, err := s.installationMenuSources(ctx)
	if err != nil {
		return "", http.StatusServiceUnavailable, "Не удалось проверить загрузки"
	}
	for _, item := range source.Installations {
		if (installationComponent{answerID: id}).matches(item, source.BootProfiles) {
			return "", http.StatusConflict, s.auditRejectedDeletion(ctx, actorID, "windows-answer.delete", id, fmt.Sprintf("used by installation %d", item.ID), fmt.Sprintf("Объект используется загрузкой № %d", item.ID))
		}
	}
	if inDraft, err := s.draftContainsComponent(ctx, installationComponent{answerID: id}, source); err != nil {
		return "", http.StatusServiceUnavailable, "Не удалось прочитать черновик меню"
	} else if inDraft {
		return "", http.StatusConflict, s.auditRejectedDeletion(ctx, actorID, "windows-answer.delete", id, "used by menu draft", "Объект используется в черновике меню")
	}
	configs, err := s.Store.DriverConfigs(ctx)
	if err != nil {
		return "", http.StatusServiceUnavailable, "Не удалось проверить зависимости"
	}
	for _, config := range configs {
		if config.AnswerID == id {
			return "", http.StatusConflict, s.auditRejectedDeletion(ctx, actorID, "windows-answer.delete", id, fmt.Sprintf("used by driver config %d", config.ID), fmt.Sprintf("Сначала удалите конфигурацию драйверов № %d", config.ID))
		}
	}
	if err := s.Cleanup.RemoveWindowsAnswer(ctx, id); err != nil {
		_ = s.Store.Audit(ctx, actorID, "windows-answer.delete", "error", fmt.Sprintf("id=%d cleanup", id))
		return "", http.StatusServiceUnavailable, "Не удалось удалить подготовленные файлы"
	}
	if err := s.Store.DeleteWindowsAnswer(ctx, id); err != nil {
		_ = s.Store.Audit(ctx, actorID, "windows-answer.delete", "error", fmt.Sprintf("id=%d database", id))
		return "", http.StatusServiceUnavailable, "Не удалось удалить запись"
	}
	_ = s.Store.Audit(ctx, actorID, "windows-answer.delete", "ok", fmt.Sprintf("id=%d", id))
	return answer.Title, 0, ""
}

func (s *Server) windowsProfileDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := deletionID(w, r)
	if !ok {
		return
	}
	s.menuMu.Lock()
	defer s.menuMu.Unlock()
	s.windowsMu.Lock()
	defer s.windowsMu.Unlock()
	if s.Cleanup == nil {
		http.Error(w, "Очистка файлов недоступна", http.StatusServiceUnavailable)
		return
	}
	profile, err := s.Store.WindowsProfile(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "Профиль не найден", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "Не удалось прочитать профиль", http.StatusServiceUnavailable)
		return
	}
	active, err := s.activeMenuContains(r.Context(), installationComponent{profileID: id})
	if err != nil {
		http.Error(w, "Не удалось проверить меню", http.StatusServiceUnavailable)
		return
	}
	if active {
		s.rejectDeletion(w, r, "windows-profile.delete", id, "published", "Сначала снимите пункт с публикации меню")
		return
	}
	source, err := s.installationMenuSources(r.Context())
	if err != nil {
		http.Error(w, "Не удалось проверить загрузки", http.StatusServiceUnavailable)
		return
	}
	for _, item := range source.Installations {
		if (installationComponent{profileID: id}).matches(item, source.BootProfiles) {
			s.rejectDeletion(w, r, "windows-profile.delete", id, fmt.Sprintf("used by installation %d", item.ID), fmt.Sprintf("Объект используется загрузкой № %d", item.ID))
			return
		}
	}
	configs, err := s.Store.DriverConfigs(r.Context())
	if err != nil {
		http.Error(w, "Не удалось проверить конфигурации", http.StatusServiceUnavailable)
		return
	}
	for _, config := range configs {
		if config.ProfileID == id {
			s.rejectDeletion(w, r, "windows-profile.delete", id, fmt.Sprintf("used by driver config %d", config.ID), fmt.Sprintf("Сначала удалите конфигурацию драйверов № %d", config.ID))
			return
		}
	}
	if err := s.Cleanup.RemoveWindowsProfile(r.Context(), id); err != nil {
		_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "windows-profile.delete", "error", fmt.Sprintf("id=%d cleanup", id))
		http.Error(w, "Не удалось удалить подготовленные файлы", http.StatusServiceUnavailable)
		return
	}
	if err := s.Store.DeleteWindowsProfile(r.Context(), id); err != nil {
		_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "windows-profile.delete", "error", fmt.Sprintf("id=%d database", id))
		http.Error(w, "Не удалось удалить запись", http.StatusServiceUnavailable)
		return
	}
	_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "windows-profile.delete", "ok", fmt.Sprintf("id=%d", id))
	name := profile.Title
	if name == "" {
		name = profile.Path
	}
	msg := "Профиль удалён"
	if name != "" {
		msg = fmt.Sprintf("Профиль «%s» удалён", name)
	}
	target := safeImagesReturnURL(r.PostFormValue("return_to"))
	redirectWithNotice(w, r, target, msg)
}

// rejectDeletion records a refused deletion in the audit log and reports it.
// Refused requests change nothing, but administrators can see the attempts.
func (s *Server) draftContainsComponent(ctx context.Context, component installationComponent, source InstallationMenuSources) (bool, error) {
	draft, exists, err := s.Store.MenuDraft(ctx)
	if err != nil || !exists {
		return false, err
	}
	installations := make(map[int64]Installation, len(source.Installations))
	for _, item := range source.Installations {
		installations[item.ID] = item
	}
	for _, placement := range draft.Items {
		if component.matches(placement.Components.apply(installations[placement.InstallationID]), source.BootProfiles) {
			return true, nil
		}
	}
	return false, nil
}

func (s *Server) rejectDeletion(w http.ResponseWriter, r *http.Request, action string, id int64, reason, message string) {
	http.Error(w, s.auditRejectedDeletion(r.Context(), requestInfo(r).User.ID, action, id, reason, message), http.StatusConflict)
}

func (s *Server) auditRejectedDeletion(ctx context.Context, actorID int64, action string, id int64, reason, message string) string {
	_ = s.Store.Audit(ctx, actorID, action, "rejected", fmt.Sprintf("id=%d %s", id, reason))
	return message
}

// Library components remain referenced even when their installations leave the menu.
type installationComponent struct {
	installationID, profileID, answerID, autoinstallID, driverConfigID, bootImageID, installImageID int64
}

func (c installationComponent) matches(item Installation, profiles []BootProfile) bool {
	if c.installationID > 0 {
		return item.ID == c.installationID
	}
	if c.answerID > 0 {
		return item.AnswerID == c.answerID
	}
	if c.autoinstallID > 0 {
		return item.AutoinstallID == c.autoinstallID
	}
	if c.driverConfigID > 0 {
		return item.DriverConfigID == c.driverConfigID
	}
	if c.bootImageID > 0 {
		return item.BootImageID == c.bootImageID
	}
	if c.installImageID > 0 {
		if item.InstallImageID == c.installImageID {
			return true
		}
		for _, p := range profiles {
			if p.ID == item.BootProfileID && p.Kind == BootProfileWindowsWIM && p.InstallImageID == c.installImageID {
				return true
			}
		}
		return false
	}
	for _, p := range profiles {
		if p.ID == item.BootProfileID && p.WindowsProfileID == c.profileID && isISOBootKind(p.Kind) {
			return true
		}
	}
	return false
}
