package control

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"omb/internal/agent"
	"omb/internal/boot"

	"github.com/jackc/pgx/v5"
)

//go:embed os_drivers.js
var osDriversJS []byte

func (s *Server) osDriversScript(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(osDriversJS)
}

func (s *Server) osDriverAPI() OSDriverAPI {
	if s.OSDrivers != nil {
		return s.OSDrivers
	}
	if s.Agent != nil {
		return s.Agent
	}
	return nil
}

// OSDriverUseRef links an OS driver pack to a Windows installation that selects it manually.
type OSDriverUseRef struct {
	ID    int64
	Title string
}

// OSDriverPackUsage summarizes where one OS driver pack is used across installations.
type OSDriverPackUsage struct {
	Manual    []OSDriverUseRef
	AutoCount int
}

func buildOSDriverPackUsage(packs []OSDriverPack, installations []Installation) map[int64]OSDriverPackUsage {
	out := make(map[int64]OSDriverPackUsage, len(packs))
	manualByPack := make(map[int64][]OSDriverUseRef)
	autoCount := 0
	for _, inst := range installations {
		switch inst.OSDriversMode {
		case OSDriversModeAuto:
			autoCount++
		case OSDriversModeManual:
			ref := OSDriverUseRef{ID: inst.ID, Title: inst.Title}
			for _, pid := range inst.OSDriverPackIDs {
				manualByPack[pid] = append(manualByPack[pid], ref)
			}
		}
	}
	for _, p := range packs {
		u := OSDriverPackUsage{Manual: manualByPack[p.ID]}
		if p.IsCommon || len(p.ModelPatterns) > 0 {
			u.AutoCount = autoCount
		}
		out[p.ID] = u
	}
	return out
}

// SyncOSDriversPolicy pushes the current OS driver packs and per-installation bindings to omb-boot.
func (s *Server) SyncOSDriversPolicy(ctx context.Context) error {
	if s == nil || s.Boot == nil {
		return nil
	}
	osStore := s.osDriverStore()
	if osStore == nil {
		return nil
	}
	packs, err := osStore.ListOSDriverPacks(ctx)
	if err != nil {
		return fmt.Errorf("list OS driver packs: %w", err)
	}
	installations, err := s.Store.Installations(ctx)
	if err != nil {
		return fmt.Errorf("list installations: %w", err)
	}
	pol := boot.OSDriversPolicy{
		Packs:         make([]boot.OSDriverPackPolicy, 0, len(packs)),
		Installations: make(map[int64]boot.OSDriversInstallationPolicy, len(installations)),
	}
	for _, p := range packs {
		pol.Packs = append(pol.Packs, boot.OSDriverPackPolicy{
			ID:            p.ID,
			Slug:          p.Slug,
			IsCommon:      p.IsCommon,
			ModelPatterns: append([]string(nil), p.ModelPatterns...),
		})
	}
	for _, inst := range installations {
		mode := inst.OSDriversMode
		if mode == "" {
			mode = OSDriversModeOff
		}
		if mode == OSDriversModeOff {
			continue
		}
		pol.Installations[inst.ID] = boot.OSDriversInstallationPolicy{
			ID:      inst.ID,
			Mode:    mode,
			PackIDs: append([]int64(nil), inst.OSDriverPackIDs...),
		}
	}
	return s.Boot.SetOSDriversPolicy(ctx, pol)
}

func (s *Server) scanOSDriverPacks(ctx context.Context, author string) (int, int, error) {
	api := s.osDriverAPI()
	osStore := s.osDriverStore()
	if api == nil || osStore == nil {
		return 0, 0, fmt.Errorf("OS driver management unavailable")
	}
	scanned, err := api.ScanOSDrivers(ctx)
	if err != nil {
		return 0, 0, err
	}
	present := make([]string, 0, len(scanned))
	for _, item := range scanned {
		if _, err := osStore.UpsertScannedOSDriverPack(ctx, item, "fs", author); err != nil {
			return 0, 0, err
		}
		present = append(present, item.Slug)
	}
	pruned, err := osStore.PruneMissingOSDriverPacks(ctx, present)
	if err != nil {
		return 0, 0, err
	}
	if err := s.SyncOSDriversPolicy(ctx); err != nil {
		log.Printf("oh my boot_: sync OS drivers policy after scan: %v", err)
	}
	return len(scanned), pruned, nil
}

func (s *Server) osDriversScan(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	count, pruned, err := s.scanOSDriverPacks(r.Context(), info.User.Username)
	if err != nil {
		http.Redirect(w, r, "/drivers?tab=os&error="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "os_drivers.scan", "ok", fmt.Sprintf("packs=%d pruned=%d", count, pruned))
	msg := fmt.Sprintf("Каталог драйверов ОС пересканирован: найдено пакетов %d", count)
	if normalizeLanguage(info.User.Language) == "en" {
		msg = fmt.Sprintf("OS drivers directory rescanned: %d pack(s) found", count)
	}
	http.Redirect(w, r, "/drivers?tab=os&message="+url.QueryEscape(msg), http.StatusSeeOther)
}

func (s *Server) osDriverPackCreate(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	api := s.osDriverAPI()
	osStore := s.osDriverStore()
	if api == nil || osStore == nil {
		writeOSDriverImportError(w, http.StatusServiceUnavailable, "Хранилище драйверов ОС недоступно")
		return
	}
	slug := sanitizeOSDriverSlugInput(r.FormValue("slug"))
	if !agent.ValidOSDriverSlug(slug) {
		writeOSDriverImportError(w, http.StatusBadRequest, "Некорректное имя папки пакета (допустимы латинские буквы, цифры, «-», «_», «.»)")
		return
	}
	title := strings.TrimSpace(r.FormValue("title"))
	description := strings.TrimSpace(r.FormValue("description"))
	isCommon := r.FormValue("is_common") == "1" || r.FormValue("is_common") == "true" || strings.EqualFold(slug, "_common")
	patternsRaw := r.FormValue("model_patterns")

	scan, err := api.CreateOSDriverPack(r.Context(), slug)
	if err != nil {
		writeOSDriverImportError(w, http.StatusBadRequest, err.Error())
		return
	}
	pack, err := osStore.UpsertScannedOSDriverPack(r.Context(), scan, "web", info.User.Username)
	if err != nil {
		writeOSDriverImportError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if title == "" {
		title = pack.Title
	}
	var patterns []string
	if isCommon {
		patterns = []string{}
	} else if strings.TrimSpace(patternsRaw) != "" {
		patterns = parseModelPatternsText(patternsRaw)
	} else {
		patterns = pack.ModelPatterns
	}
	pack, err = osStore.UpdateOSDriverPackMetadata(r.Context(), pack.ID, title, description, isCommon, patterns)
	if err != nil {
		writeOSDriverImportError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.SyncOSDriversPolicy(r.Context()); err != nil {
		log.Printf("oh my boot_: sync OS drivers policy after create: %v", err)
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "os_drivers.create", "ok", fmt.Sprintf("id=%d slug=%s", pack.ID, pack.Slug))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":   true,
		"id":   pack.ID,
		"pack": pack,
	})
}

func (s *Server) osDriversImport(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	api := s.osDriverAPI()
	osStore := s.osDriverStore()
	if api == nil || osStore == nil {
		writeOSDriverImportError(w, http.StatusServiceUnavailable, "Хранилище драйверов ОС недоступно")
		return
	}

	slug := sanitizeOSDriverSlugInput(r.URL.Query().Get("slug"))
	if !agent.ValidOSDriverSlug(slug) {
		writeOSDriverImportError(w, http.StatusBadRequest, "Некорректное имя папки пакета (допустимы латинские буквы, цифры, «-», «_», «.»)")
		return
	}
	title := strings.TrimSpace(r.URL.Query().Get("title"))
	description := strings.TrimSpace(r.URL.Query().Get("description"))
	isCommon := r.URL.Query().Get("is_common") == "1" || r.URL.Query().Get("is_common") == "true" || strings.EqualFold(slug, "_common")
	patternsRaw := r.URL.Query().Get("model_patterns")

	scan, err := api.ImportOSDrivers(r.Context(), slug, r.Header.Get("Content-Type"), r.Body)
	if finish, ok := r.Context().Value(driverUploadFinishKey{}).(func(error)); ok && finish != nil {
		finish(err)
	}
	if err != nil {
		status := http.StatusBadRequest
		var hse *osDriverHTTPStatusError
		if errors.As(err, &hse) && hse.status >= 400 && hse.status < 600 {
			status = hse.status
		}
		writeOSDriverImportError(w, status, err.Error())
		return
	}

	pack, err := osStore.UpsertScannedOSDriverPack(r.Context(), scan, "web", info.User.Username)
	if err != nil {
		writeOSDriverImportError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if title == "" {
		title = pack.Title
	}
	var patterns []string
	if isCommon {
		patterns = []string{}
	} else if strings.TrimSpace(patternsRaw) != "" {
		patterns = parseModelPatternsText(patternsRaw)
	} else {
		patterns = pack.ModelPatterns
	}
	pack, err = osStore.UpdateOSDriverPackMetadata(r.Context(), pack.ID, title, description, isCommon, patterns)
	if err != nil {
		writeOSDriverImportError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.SyncOSDriversPolicy(r.Context()); err != nil {
		log.Printf("oh my boot_: sync OS drivers policy after import: %v", err)
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "os_drivers.import", "ok", fmt.Sprintf("slug=%s inf=%d files=%d size=%d", pack.Slug, pack.INFCount, pack.FileCount, pack.SizeBytes))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":   true,
		"id":   pack.ID,
		"pack": pack,
	})
}

func (s *Server) osDriverPackUpdateMetadata(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	osStore := s.osDriverStore()
	if osStore == nil {
		http.Redirect(w, r, "/drivers?tab=os&error="+url.QueryEscape("Хранилище драйверов ОС недоступно"), http.StatusSeeOther)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Redirect(w, r, "/drivers?tab=os&error="+url.QueryEscape("Некорректный идентификатор пакета"), http.StatusSeeOther)
		return
	}
	title := strings.TrimSpace(r.FormValue("title"))
	description := strings.TrimSpace(r.FormValue("description"))
	isCommon := r.FormValue("is_common") == "1" || r.FormValue("is_common") == "on"
	patterns := parseModelPatternsText(r.FormValue("model_patterns"))
	if isCommon {
		patterns = []string{}
	}
	pack, err := osStore.UpdateOSDriverPackMetadata(r.Context(), id, title, description, isCommon, patterns)
	if err != nil {
		http.Redirect(w, r, "/drivers?tab=os&error="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	if err := s.SyncOSDriversPolicy(r.Context()); err != nil {
		log.Printf("oh my boot_: sync OS drivers policy after metadata update: %v", err)
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "os_drivers.update", "ok", fmt.Sprintf("id=%d slug=%s common=%v patterns=%d", pack.ID, pack.Slug, pack.IsCommon, len(pack.ModelPatterns)))
	msg := "Настройки пакета драйверов ОС сохранены"
	if normalizeLanguage(info.User.Language) == "en" {
		msg = "OS driver pack settings saved"
	}
	target := "/drivers?tab=os&message=" + url.QueryEscape(msg)
	if ret := strings.TrimSpace(r.FormValue("return_to")); ret == fmt.Sprintf("/drivers/os/%d", id) {
		target = ret + "?message=" + url.QueryEscape(msg)
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func marshalKnownMachineModels(models []KnownMachineModel) string {
	type item struct {
		Manufacturer string `json:"manufacturer"`
		Product      string `json:"product"`
		Count        int    `json:"count"`
	}
	out := make([]item, 0, len(models))
	for _, m := range models {
		out = append(out, item{Manufacturer: m.Manufacturer, Product: m.Product, Count: m.Count})
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func (s *Server) osDriverPackPage(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	osStore := s.osDriverStore()
	if osStore == nil {
		http.Redirect(w, r, "/drivers?tab=os&error="+url.QueryEscape("Хранилище драйверов ОС недоступно"), http.StatusSeeOther)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Redirect(w, r, "/drivers?tab=os&error="+url.QueryEscape("Некорректный идентификатор пакета"), http.StatusSeeOther)
		return
	}
	pack, err := osStore.OSDriverPack(r.Context(), id)
	if err != nil {
		http.Redirect(w, r, "/drivers?tab=os&error="+url.QueryEscape("Пакет драйверов ОС не найден"), http.StatusSeeOther)
		return
	}
	models, _ := osStore.KnownMachineModels(r.Context())
	render(w, "os_driver_pack", pageData{
		Info:                   info,
		Message:                r.URL.Query().Get("message"),
		Error:                  r.URL.Query().Get("error"),
		OSDriverPack:           pack,
		KnownMachineModels:     models,
		KnownMachineModelsJSON: marshalKnownMachineModels(models),
	})
}

func (s *Server) osDriverPackContents(w http.ResponseWriter, r *http.Request) {
	api := s.osDriverAPI()
	osStore := s.osDriverStore()
	if api == nil || osStore == nil {
		writeOSDriverImportError(w, http.StatusServiceUnavailable, "Хранилище драйверов ОС недоступно")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeOSDriverImportError(w, http.StatusBadRequest, "Некорректный идентификатор пакета")
		return
	}
	pack, err := osStore.OSDriverPack(r.Context(), id)
	if err != nil {
		writeOSDriverImportError(w, http.StatusNotFound, "Пакет драйверов ОС не найден")
		return
	}
	contents, err := api.InspectOSDriverPack(r.Context(), pack.Slug)
	if err != nil {
		writeOSDriverImportError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(contents)
}

func (s *Server) osDriverPackAddItems(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	api := s.osDriverAPI()
	osStore := s.osDriverStore()
	if api == nil || osStore == nil {
		writeOSDriverImportError(w, http.StatusServiceUnavailable, "Хранилище драйверов ОС недоступно")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeOSDriverImportError(w, http.StatusBadRequest, "Некорректный идентификатор пакета")
		return
	}
	pack, err := osStore.OSDriverPack(r.Context(), id)
	if err != nil {
		writeOSDriverImportError(w, http.StatusNotFound, "Пакет драйверов ОС не найден")
		return
	}
	subdir := sanitizeOSDriverSlugInput(r.URL.Query().Get("subdir"))
	if !agent.ValidOSDriverSlug(subdir) {
		writeOSDriverImportError(w, http.StatusBadRequest, "Некорректное имя подпапки (допустимы латинские буквы, цифры, «-», «_», «.»)")
		return
	}

	scan, err := api.AddOSDriverEntries(r.Context(), pack.Slug, subdir, r.Header.Get("Content-Type"), r.Body)
	if finish, ok := r.Context().Value(driverUploadFinishKey{}).(func(error)); ok && finish != nil {
		finish(err)
	}
	if err != nil {
		status := http.StatusBadRequest
		var hse *osDriverHTTPStatusError
		if errors.As(err, &hse) && hse.status >= 400 && hse.status < 600 {
			status = hse.status
		}
		writeOSDriverImportError(w, status, err.Error())
		return
	}
	updated, err := osStore.UpdateOSDriverPackStats(r.Context(), pack.ID, scan)
	if err != nil {
		writeOSDriverImportError(w, http.StatusInternalServerError, err.Error())
		return
	}
	contents, _ := api.InspectOSDriverPack(r.Context(), pack.Slug)
	_ = s.Store.Audit(r.Context(), info.User.ID, "os_drivers.add_items", "ok", fmt.Sprintf("id=%d slug=%s subdir=%s inf=%d files=%d size=%d", pack.ID, pack.Slug, subdir, updated.INFCount, updated.FileCount, updated.SizeBytes))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":       true,
		"pack":     updated,
		"contents": contents,
	})
}

func (s *Server) osDriverPackDeleteItems(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	api := s.osDriverAPI()
	osStore := s.osDriverStore()
	if api == nil || osStore == nil {
		writeOSDriverImportError(w, http.StatusServiceUnavailable, "Хранилище драйверов ОС недоступно")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeOSDriverImportError(w, http.StatusBadRequest, "Некорректный идентификатор пакета")
		return
	}
	pack, err := osStore.OSDriverPack(r.Context(), id)
	if err != nil {
		writeOSDriverImportError(w, http.StatusNotFound, "Пакет драйверов ОС не найден")
		return
	}
	rawNames := r.Form["name"]
	names := make([]string, 0, len(rawNames))
	for _, n := range rawNames {
		n = strings.TrimSpace(n)
		if n != "" {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		writeOSDriverImportError(w, http.StatusBadRequest, "Не указаны элементы для удаления")
		return
	}
	scan, err := api.DeleteOSDriverEntries(r.Context(), pack.Slug, names)
	if err != nil {
		writeOSDriverImportError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, err := osStore.UpdateOSDriverPackStats(r.Context(), pack.ID, scan)
	if err != nil {
		writeOSDriverImportError(w, http.StatusInternalServerError, err.Error())
		return
	}
	contents, _ := api.InspectOSDriverPack(r.Context(), pack.Slug)
	_ = s.Store.Audit(r.Context(), info.User.ID, "os_drivers.delete_items", "ok", fmt.Sprintf("id=%d slug=%s deleted=%s inf=%d files=%d size=%d", pack.ID, pack.Slug, strings.Join(names, ","), updated.INFCount, updated.FileCount, updated.SizeBytes))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":       true,
		"pack":     updated,
		"contents": contents,
	})
}

func (s *Server) osDriverPackDelete(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	api := s.osDriverAPI()
	osStore := s.osDriverStore()
	if api == nil || osStore == nil {
		http.Redirect(w, r, "/drivers?tab=os&error="+url.QueryEscape("Хранилище драйверов ОС недоступно"), http.StatusSeeOther)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Redirect(w, r, "/drivers?tab=os&error="+url.QueryEscape("Некорректный идентификатор пакета"), http.StatusSeeOther)
		return
	}
	pack, err := osStore.OSDriverPack(r.Context(), id)
	if err != nil {
		http.Redirect(w, r, "/drivers?tab=os&error="+url.QueryEscape("Пакет драйверов ОС не найден"), http.StatusSeeOther)
		return
	}
	if err := api.DeleteOSDriverPack(r.Context(), pack.Slug); err != nil {
		http.Redirect(w, r, "/drivers?tab=os&error="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	if err := osStore.DeleteOSDriverPack(r.Context(), id); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		http.Redirect(w, r, "/drivers?tab=os&error="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	if err := s.SyncOSDriversPolicy(r.Context()); err != nil {
		log.Printf("oh my boot_: sync OS drivers policy after delete: %v", err)
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "os_drivers.delete", "ok", fmt.Sprintf("id=%d slug=%s", pack.ID, pack.Slug))
	msg := "Пакет драйверов ОС удалён"
	if normalizeLanguage(info.User.Language) == "en" {
		msg = "OS driver pack deleted"
	}
	http.Redirect(w, r, "/drivers?tab=os&message="+url.QueryEscape(msg), http.StatusSeeOther)
}

func parseModelPatternsText(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == '\n' || r == '\r' || r == ',' || r == ';'
	})
	return sanitizeModelPatterns(parts)
}

func sanitizeOSDriverSlugInput(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range raw {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('_')
		}
	}
	out := strings.TrimLeft(b.String(), ".")
	if len(out) > 120 {
		out = out[:120]
	}
	return out
}

func writeOSDriverImportError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": msg})
}

func (s *Server) osDriversAccessInfo(ctx context.Context, r *http.Request) (host string, smbEnabled bool, sftpEnabled bool, sftpPort int) {
	host = r.Host
	if h, _, err := net.SplitHostPort(host); err == nil && h != "" {
		host = h
	}
	sftpPort = 2022
	if fs, err := s.Store.FileServerSettings(ctx); err == nil {
		smbEnabled = fs.SMBEnabled
		sftpEnabled = fs.SFTPEnabled
		if fs.SFTPPort > 0 {
			sftpPort = fs.SFTPPort
		}
	}
	return host, smbEnabled, sftpEnabled, sftpPort
}
