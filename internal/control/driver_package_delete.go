package control

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

func (s *Server) driverPackageDelete(w http.ResponseWriter, r *http.Request) {
	hash := r.PathValue("sha")
	if !validAnswerHash(hash) {
		http.Error(w, "Неверный пакет драйверов", http.StatusBadRequest)
		return
	}
	if status, message := s.removeDriverPackage(r.Context(), requestInfo(r).User.ID, hash); status != 0 {
		http.Error(w, message, status)
		return
	}
	s.InvalidateResourceAuthorsCache()
	short := hash
	if len(short) > 8 {
		short = short[:8]
	}
	msg := fmt.Sprintf("Пакет драйверов «%s» удалён", short)
	http.Redirect(w, r, "/drivers?message="+url.QueryEscape(msg), http.StatusSeeOther)
}

func (s *Server) removeDriverPackage(ctx context.Context, actorID int64, hash string) (int, string) {
	// The creation form holds draftMu while recording a configuration; preparing
	// and importing hold windowsMu. Never remove a package between either step.
	s.draftMu.Lock()
	defer s.draftMu.Unlock()
	s.windowsMu.Lock()
	defer s.windowsMu.Unlock()
	if ctx.Err() != nil {
		return http.StatusServiceUnavailable, "Операция прервана"
	}
	packages, err := s.Store.DriverPackages(ctx)
	if err != nil {
		return http.StatusServiceUnavailable, "Не удалось прочитать каталог драйверов"
	}
	found := false
	for _, pkg := range packages {
		if pkg.SHA256 == hash {
			found = true
			break
		}
	}
	if !found {
		return http.StatusNotFound, "Пакет драйверов не найден"
	}
	configs, err := s.Store.DriverConfigs(ctx)
	if err != nil {
		return http.StatusServiceUnavailable, "Не удалось проверить использование"
	}
	for _, config := range configs {
		for _, inf := range config.PackageINFs {
			if inf.PackageSHA256 == hash {
				_ = s.Store.Audit(ctx, actorID, "driver-package.delete", "rejected", fmt.Sprintf("sha256=%s config=%d", hash, config.ID))
				return http.StatusConflict, "Пакет используется конфигурацией драйверов"
			}
		}
	}
	if s.Cleanup == nil {
		return http.StatusServiceUnavailable, "Очистка файлов недоступна"
	}
	if err := s.Cleanup.RemoveDriverPackage(ctx, hash); err != nil {
		_ = s.Store.Audit(ctx, actorID, "driver-package.delete", "error", "sha256="+hash+" cleanup")
		return http.StatusServiceUnavailable, "Не удалось удалить файлы пакета драйверов"
	}
	if err := s.Store.DeleteDriverPackage(ctx, hash); err != nil {
		_ = s.Store.Audit(ctx, actorID, "driver-package.delete", "error", "sha256="+hash+" database")
		return http.StatusServiceUnavailable, "Файлы пакета удалены, но запись осталась. Повторите удаление."
	}
	_ = s.Store.Audit(ctx, actorID, "driver-package.delete", "ok", "sha256="+hash)
	return 0, ""
}
