package control

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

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

const osDriverUsagePreviewLimit = 3

// OSDriverUseRef links an OS driver pack to a Windows installation that uses it.
type OSDriverUseRef struct {
	ID    int64
	Title string
}

// OSDriverPackUsage summarizes where one OS driver pack is used across installations.
type OSDriverPackUsage struct {
	Manual []OSDriverUseRef
	Auto   []OSDriverUseRef
}

func (u OSDriverPackUsage) HasAny() bool {
	return len(u.Manual) > 0 || len(u.Auto) > 0
}

func (u OSDriverPackUsage) ManualPreview() []OSDriverUseRef {
	if len(u.Manual) <= osDriverUsagePreviewLimit {
		return u.Manual
	}
	return u.Manual[:osDriverUsagePreviewLimit]
}

func (u OSDriverPackUsage) ManualExtra() int {
	if len(u.Manual) <= osDriverUsagePreviewLimit {
		return 0
	}
	return len(u.Manual) - osDriverUsagePreviewLimit
}

func (u OSDriverPackUsage) AutoPreview() []OSDriverUseRef {
	if len(u.Auto) <= osDriverUsagePreviewLimit {
		return u.Auto
	}
	return u.Auto[:osDriverUsagePreviewLimit]
}

func (u OSDriverPackUsage) AutoExtra() int {
	if len(u.Auto) <= osDriverUsagePreviewLimit {
		return 0
	}
	return len(u.Auto) - osDriverUsagePreviewLimit
}

// OSDriverPackRecentMachineView describes one recent machine application of an OS driver pack.
type OSDriverPackRecentMachineView struct {
	MachineID int64
	Label     string
	Model     string
	Status    string
	Code      int
	At        time.Time
}

// OSDriverPackStatView holds cumulative application counters and recent machines for one pack.
type OSDriverPackStatView struct {
	AppliedCount  int64
	OKCount       int64
	ErrorCount    int64
	LastAppliedAt *time.Time
	Recent        []OSDriverPackRecentMachineView
}

func cleanOSDriverMachineModel(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || !strings.Contains(s, "+") || strings.Contains(s, " ") {
		return s
	}
	norm := strings.ReplaceAll(s, "+++", " %2B ")
	if decoded, err := url.QueryUnescape(norm); err == nil {
		return strings.TrimSpace(decoded)
	}
	return s
}

func (s *Server) loadOSDriverStatsMap(ctx context.Context, withMachines bool) map[string]OSDriverPackStatView {
	var raw []boot.OSDriverPackStats
	if s.OSDriverStats != nil {
		if items, err := s.OSDriverStats.OSDriverPackStats(ctx); err == nil {
			raw = items
		}
	} else if s.Boot != nil {
		if items, err := s.Boot.OSDriverStats(ctx); err == nil {
			raw = items
		}
	}
	if len(raw) == 0 {
		return nil
	}
	var byKey map[string]MachineInfo
	var byMAC map[string]MachineInfo
	if withMachines && s.Store != nil {
		if book, ok := s.Store.(MachineBook); ok {
			if machines, err := book.Machines(ctx); err == nil {
				byKey = make(map[string]MachineInfo, len(machines))
				byMAC = make(map[string]MachineInfo, len(machines))
				for _, m := range machines {
					if k := m.EffectiveKey(); k != "" {
						byKey[strings.ToLower(k)] = m
					}
					if m.MAC != "" {
						byMAC[strings.ToLower(m.MAC)] = m
					}
					for _, extra := range m.MACs {
						if extra.MAC != "" {
							if _, exists := byMAC[strings.ToLower(extra.MAC)]; !exists {
								byMAC[strings.ToLower(extra.MAC)] = m
							}
						}
					}
				}
			}
		}
	}
	out := make(map[string]OSDriverPackStatView, len(raw))
	for _, st := range raw {
		v := OSDriverPackStatView{
			AppliedCount:  st.AppliedCount,
			OKCount:       st.OKCount,
			ErrorCount:    st.ErrorCount,
			LastAppliedAt: st.LastAppliedAt,
		}
		if withMachines && len(st.Recent) > 0 {
			v.Recent = make([]OSDriverPackRecentMachineView, 0, len(st.Recent))
			for _, rec := range st.Recent {
				rv := OSDriverPackRecentMachineView{
					Status: rec.Status,
					Code:   rec.Code,
					At:     rec.At,
				}
				var matched MachineInfo
				found := false
				if rec.MachineKey != "" && byKey != nil {
					matched, found = byKey[strings.ToLower(rec.MachineKey)]
				}
				if !found && rec.MAC != "" && byMAC != nil {
					matched, found = byMAC[strings.ToLower(rec.MAC)]
				}
				if found {
					rv.MachineID = matched.ID
					rv.Label = matched.DisplayLabel()
					rv.Model = cleanOSDriverMachineModel(matched.Model())
					if rv.Label == "" {
						rv.Label = matched.MAC
					}
					if strings.EqualFold(rv.Model, rv.Label) {
						rv.Model = ""
					}
				} else if rec.MAC != "" {
					rv.Label = rec.MAC
				} else {
					rv.Label = rec.MachineKey
				}
				if rv.Label != "" {
					v.Recent = append(v.Recent, rv)
				}
			}
		}
		out[st.PackSlug] = v
	}
	return out
}

func buildOSDriverPackUsage(packs []OSDriverPack, installations []Installation) map[int64]OSDriverPackUsage {
	out := make(map[int64]OSDriverPackUsage, len(packs))
	manualByPack := make(map[int64][]OSDriverUseRef)
	var autoRefs []OSDriverUseRef
	for _, inst := range installations {
		ref := OSDriverUseRef{ID: inst.ID, Title: inst.Title}
		switch inst.OSDriversMode {
		case OSDriversModeAuto:
			autoRefs = append(autoRefs, ref)
		case OSDriversModeManual:
			for _, pid := range inst.OSDriverPackIDs {
				manualByPack[pid] = append(manualByPack[pid], ref)
			}
		}
	}
	for _, p := range packs {
		u := OSDriverPackUsage{Manual: manualByPack[p.ID]}
		if p.IsCommon || len(p.ModelPatterns) > 0 {
			u.Auto = autoRefs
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
	api := s.osDriverAPI()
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
		en := p.Enabled && p.INFCount > 0
		pp := boot.OSDriverPackPolicy{
			ID:            p.ID,
			Slug:          p.Slug,
			IsCommon:      p.IsCommon,
			Enabled:       &en,
			ModelPatterns: append([]string(nil), p.ModelPatterns...),
		}
		if en && len(p.DisabledEntries) > 0 && api != nil {
			if contents, inspectErr := api.InspectOSDriverPack(ctx, p.Slug); inspectErr == nil {
				var activeSubdirs []string
				hasRootINF := false
				hasDisabledDir := false
				for _, e := range contents.Entries {
					if e.Kind == "dir" {
						if isOSDriverEntryDisabled(p.DisabledEntries, e.Name) {
							hasDisabledDir = true
						} else if e.INFCount > 0 {
							activeSubdirs = append(activeSubdirs, e.Name)
						}
					} else if e.Kind == "file" && e.INFCount > 0 {
						hasRootINF = true
					}
				}
				if hasDisabledDir {
					pp.Partial = true
					pp.Subdirs = activeSubdirs
					pp.IncludeRoot = hasRootINF
				}
			} else {
				log.Printf("oh my boot_: inspect OS driver pack %s for partial policy: %v", p.Slug, inspectErr)
			}
		}
		pol.Packs = append(pol.Packs, pp)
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
		pack, err := osStore.UpsertScannedOSDriverPack(ctx, item, "fs", author)
		if err != nil {
			return 0, 0, err
		}
		if len(pack.DisabledEntries) > 0 {
			if prunedEntries, changed := pruneDisabledEntries(pack.DisabledEntries, item.DirNames); changed {
				_, _ = osStore.SetOSDriverPackDisabledEntries(ctx, pack.ID, prunedEntries)
			}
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

const osDriverCommonOnlyOnCreateMsg = "Режим «Для всех моделей (_common)» можно задать только при создании пакета"

func findExistingOSDriverPackBySlug(ctx context.Context, osStore OSDriverPackStore, slug string) (OSDriverPack, bool) {
	packs, err := osStore.ListOSDriverPacks(ctx)
	if err != nil {
		return OSDriverPack{}, false
	}
	for _, p := range packs {
		if strings.EqualFold(p.Slug, slug) {
			return p, true
		}
	}
	return OSDriverPack{}, false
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
	reqCommon := r.FormValue("is_common") == "1" || r.FormValue("is_common") == "true"
	existing, exists := findExistingOSDriverPackBySlug(r.Context(), osStore, slug)
	if exists && !existing.IsCommon && reqCommon {
		writeOSDriverImportError(w, http.StatusBadRequest, translate(normalizeLanguage(info.User.Language), osDriverCommonOnlyOnCreateMsg))
		return
	}
	isCommon := reqCommon || strings.EqualFold(slug, "_common")
	if exists {
		isCommon = existing.IsCommon
	}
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
	reqCommon := r.URL.Query().Get("is_common") == "1" || r.URL.Query().Get("is_common") == "true"
	existing, exists := findExistingOSDriverPackBySlug(r.Context(), osStore, slug)
	if exists && !existing.IsCommon && reqCommon {
		writeOSDriverImportError(w, http.StatusBadRequest, translate(normalizeLanguage(info.User.Language), osDriverCommonOnlyOnCreateMsg))
		return
	}
	isCommon := reqCommon || strings.EqualFold(slug, "_common")
	if exists {
		isCommon = existing.IsCommon
	}
	patternsRaw := r.URL.Query().Get("model_patterns")

	scan, err := api.ImportOSDrivers(r.Context(), slug, r.Header.Get("Content-Type"), r.Body)
	if finish, ok := r.Context().Value(driverUploadFinishKey{}).(func(error)); ok && finish != nil {
		finish(err)
	}
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeOSDriverImportError(w, http.StatusRequestEntityTooLarge, translate(normalizeLanguage(info.User.Language), osDriverUploadTooLargeMsg))
			return
		}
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
	existing, err := osStore.OSDriverPack(r.Context(), id)
	if err != nil {
		http.Redirect(w, r, "/drivers?tab=os&error="+url.QueryEscape("Пакет драйверов ОС не найден"), http.StatusSeeOther)
		return
	}
	title := strings.TrimSpace(r.FormValue("title"))
	description := strings.TrimSpace(r.FormValue("description"))
	reqCommon := r.FormValue("is_common") == "1" || r.FormValue("is_common") == "on" || r.FormValue("is_common") == "true"
	if !existing.IsCommon && reqCommon {
		msg := translate(normalizeLanguage(info.User.Language), osDriverCommonOnlyOnCreateMsg)
		target := "/drivers/os/" + strconv.FormatInt(id, 10) + "?error=" + url.QueryEscape(msg)
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	isCommon := existing.IsCommon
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
	s.InvalidateResourceAuthorsCache()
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
	authors := s.resourceAuthors(r.Context())
	var osUsage map[int64]OSDriverPackUsage
	if s.Store != nil {
		if installations, err := s.Store.Installations(r.Context()); err == nil {
			osUsage = buildOSDriverPackUsage([]OSDriverPack{pack}, installations)
		}
	}
	osStats := s.loadOSDriverStatsMap(r.Context(), true)
	render(w, "os_driver_pack", pageData{
		Info:                   info,
		Message:                r.URL.Query().Get("message"),
		Error:                  r.URL.Query().Get("error"),
		OSDriverPack:           pack,
		OSDriverUsage:          osUsage,
		OSDriverPackStat:       osStats[pack.Slug],
		OSDriverEdited:         authors.OSDriverPackEdited,
		KnownMachineModels:     models,
		KnownMachineModelsJSON: marshalKnownMachineModels(models),
	})
}

type osDriverPackEntryView struct {
	agent.OSDriverPackEntry
	Disabled bool `json:"disabled,omitempty"`
}

type osDriverPackContentsResponse struct {
	Slug          string                  `json:"slug"`
	INFCount      int                     `json:"inf_count"`
	FileCount     int                     `json:"file_count"`
	SizeBytes     int64                   `json:"size_bytes"`
	NonASCIICount int                     `json:"non_ascii_count,omitempty"`
	PackEnabled   bool                    `json:"pack_enabled"`
	ActiveDirs    int                     `json:"active_dirs"`
	TotalDirs     int                     `json:"total_dirs"`
	Entries       []osDriverPackEntryView `json:"entries"`
	VersionGroups [][]string              `json:"version_groups,omitempty"`
}

func decorateOSDriverContents(pack OSDriverPack, contents agent.OSDriverPackContents) osDriverPackContentsResponse {
	entries := make([]osDriverPackEntryView, 0, len(contents.Entries))
	var infs []DriverCompareEntry
	totalDirs := 0
	activeDirs := 0
	for _, e := range contents.Entries {
		disabled := false
		if e.Kind == "dir" {
			totalDirs++
			if e.INFCount == 0 || isOSDriverEntryDisabled(pack.DisabledEntries, e.Name) {
				disabled = true
			} else {
				activeDirs++
			}
		}
		for _, inf := range e.INFs {
			infs = append(infs, DriverCompareEntry{
				Scope: "os", PackID: pack.ID, EntryName: e.Name, INFPath: inf.Path,
				Class: inf.Class, Provider: inf.Provider, ExtensionID: inf.ExtensionID,
				DriverVersion: inf.DriverVersion, HardwareIDs: inf.HardwareIDs,
			})
		}
		entries = append(entries, osDriverPackEntryView{
			OSDriverPackEntry: e,
			Disabled:          disabled,
		})
	}
	packEnabled := pack.Enabled && pack.INFCount > 0
	// Paths are relative to the pack. Avoid sending full INF metadata twice.
	var versionGroups [][]string
	for _, group := range driverVersionGroups(infs) {
		paths := make([]string, 0, len(group.items))
		for _, item := range group.items {
			paths = append(paths, item.INFPath)
		}
		sort.Strings(paths)
		versionGroups = append(versionGroups, paths)
	}
	return osDriverPackContentsResponse{
		VersionGroups: versionGroups,
		Slug:          contents.Slug,
		INFCount:      contents.INFCount,
		FileCount:     contents.FileCount,
		SizeBytes:     contents.SizeBytes,
		NonASCIICount: contents.NonASCIICount,
		PackEnabled:   packEnabled,
		ActiveDirs:    activeDirs,
		TotalDirs:     totalDirs,
		Entries:       entries,
	}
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
		log.Printf("os driver pack %s inspect failed: %v", pack.Slug, err)
		writeOSDriverImportError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(decorateOSDriverContents(pack, contents))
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
	parent := strings.TrimSpace(r.URL.Query().Get("parent"))
	subdir := sanitizeOSDriverSlugInput(r.URL.Query().Get("subdir"))
	if parent == "" {
		if !agent.ValidOSDriverSlug(subdir) {
			writeOSDriverImportError(w, http.StatusBadRequest, "Некорректное имя подпапки (допустимы латинские буквы, цифры, «-», «_», «.»)")
			return
		}
	} else {
		if len(parent) > 200 || parent == "." || parent == ".." || strings.HasPrefix(parent, ".") || strings.ContainsAny(parent, "/\\\x00") {
			writeOSDriverImportError(w, http.StatusBadRequest, "Некорректное имя родительской папки")
			return
		}
		if subdir != "" && !agent.ValidOSDriverSlug(subdir) {
			writeOSDriverImportError(w, http.StatusBadRequest, "Некорректное имя подпапки (допустимы латинские буквы, цифры, «-», «_», «.»)")
			return
		}
	}

	scan, err := api.AddOSDriverEntries(r.Context(), pack.Slug, parent, subdir, r.Header.Get("Content-Type"), r.Body)
	if finish, ok := r.Context().Value(driverUploadFinishKey{}).(func(error)); ok && finish != nil {
		finish(err)
	}
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeOSDriverImportError(w, http.StatusRequestEntityTooLarge, translate(normalizeLanguage(info.User.Language), osDriverUploadTooLargeMsg))
			return
		}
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
	if len(updated.DisabledEntries) > 0 {
		if err := s.SyncOSDriversPolicy(r.Context()); err != nil {
			log.Printf("oh my boot_: sync OS drivers policy after add_items: %v", err)
		}
	}
	targetLabel := subdir
	if parent != "" {
		if subdir != "" {
			targetLabel = parent + "/" + subdir
		} else {
			targetLabel = parent
		}
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "os_drivers.add_items", "ok", fmt.Sprintf("id=%d slug=%s subdir=%s inf=%d files=%d size=%d", pack.ID, pack.Slug, targetLabel, updated.INFCount, updated.FileCount, updated.SizeBytes))
	s.InvalidateResourceAuthorsCache()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":       true,
		"pack":     updated,
		"contents": decorateOSDriverContents(updated, contents),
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
	if len(updated.DisabledEntries) > 0 {
		if prunedEntries, changed := pruneDisabledEntries(updated.DisabledEntries, scan.DirNames); changed {
			if p2, pErr := osStore.SetOSDriverPackDisabledEntries(r.Context(), pack.ID, prunedEntries); pErr == nil {
				updated = p2
			}
		}
		if err := s.SyncOSDriversPolicy(r.Context()); err != nil {
			log.Printf("oh my boot_: sync OS drivers policy after delete_items: %v", err)
		}
	}
	contents, _ := api.InspectOSDriverPack(r.Context(), pack.Slug)
	_ = s.Store.Audit(r.Context(), info.User.ID, "os_drivers.delete_items", "ok", fmt.Sprintf("id=%d slug=%s deleted=%s inf=%d files=%d size=%d", pack.ID, pack.Slug, strings.Join(names, ","), updated.INFCount, updated.FileCount, updated.SizeBytes))
	s.InvalidateResourceAuthorsCache()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":       true,
		"pack":     updated,
		"contents": decorateOSDriverContents(updated, contents),
	})
}

func (s *Server) osDriverPackDeleteINFs(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	lang := normalizeLanguage(info.User.Language)
	tr := func(ru, en string) string {
		if lang == "en" {
			return en
		}
		return ru
	}
	api := s.osDriverAPI()
	osStore := s.osDriverStore()
	if api == nil || osStore == nil {
		writeOSDriverImportError(w, http.StatusServiceUnavailable, tr("Хранилище драйверов ОС недоступно", "OS driver storage is unavailable"))
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeOSDriverImportError(w, http.StatusBadRequest, tr("Некорректный идентификатор пакета", "Invalid pack identifier"))
		return
	}
	pack, err := osStore.OSDriverPack(r.Context(), id)
	if err != nil {
		writeOSDriverImportError(w, http.StatusNotFound, tr("Пакет драйверов ОС не найден", "OS driver pack not found"))
		return
	}
	rawPaths := r.Form["path"]
	paths := make([]string, 0, len(rawPaths))
	for _, p := range rawPaths {
		p = strings.TrimSpace(p)
		if p != "" {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		writeOSDriverImportError(w, http.StatusBadRequest, tr("Не указаны драйверы для удаления", "No drivers specified for deletion"))
		return
	}
	res, err := api.DeleteOSDriverINFs(r.Context(), pack.Slug, paths)
	if err != nil {
		writeOSDriverImportError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, err := osStore.UpdateOSDriverPackStats(r.Context(), pack.ID, res.Scan)
	if err != nil {
		writeOSDriverImportError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(updated.DisabledEntries) > 0 {
		if err := s.SyncOSDriversPolicy(r.Context()); err != nil {
			log.Printf("oh my boot_: sync OS drivers policy after delete_infs: %v", err)
		}
	}
	contents, _ := api.InspectOSDriverPack(r.Context(), pack.Slug)
	_ = s.Store.Audit(r.Context(), info.User.ID, "os_drivers.delete_infs", "ok", fmt.Sprintf("id=%d slug=%s deleted=%s inf=%d files=%d size=%d", pack.ID, pack.Slug, strings.Join(res.Deleted, ","), updated.INFCount, updated.FileCount, updated.SizeBytes))
	s.InvalidateResourceAuthorsCache()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":       true,
		"pack":     updated,
		"deleted":  res.Deleted,
		"contents": decorateOSDriverContents(updated, contents),
	})
}

func (s *Server) osDriverPackMoveINFs(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	lang := normalizeLanguage(info.User.Language)
	tr := func(ru, en string) string {
		if lang == "en" {
			return en
		}
		return ru
	}
	api := s.osDriverAPI()
	osStore := s.osDriverStore()
	if api == nil || osStore == nil {
		writeOSDriverImportError(w, http.StatusServiceUnavailable, tr("Хранилище драйверов ОС недоступно", "OS driver storage is unavailable"))
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeOSDriverImportError(w, http.StatusBadRequest, tr("Некорректный идентификатор пакета", "Invalid pack identifier"))
		return
	}
	pack, err := osStore.OSDriverPack(r.Context(), id)
	if err != nil {
		writeOSDriverImportError(w, http.StatusNotFound, tr("Пакет драйверов ОС не найден", "OS driver pack not found"))
		return
	}
	targetDir := strings.TrimSpace(r.FormValue("target_dir"))
	if targetDir == "" {
		writeOSDriverImportError(w, http.StatusBadRequest, tr("Не указана целевая папка", "Target folder is required"))
		return
	}
	rawPaths := r.Form["path"]
	paths := make([]string, 0, len(rawPaths))
	for _, p := range rawPaths {
		p = strings.TrimSpace(p)
		if p != "" {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		writeOSDriverImportError(w, http.StatusBadRequest, tr("Не указаны драйверы для переноса", "No drivers specified to move"))
		return
	}
	res, err := api.MoveOSDriverINFs(r.Context(), pack.Slug, paths, targetDir)
	if err != nil {
		status := http.StatusBadRequest
		msg := err.Error()
		if strings.Contains(msg, agent.ErrOSDriverEntryExists.Error()) {
			status = http.StatusConflict
			msg = tr("В целевой папке уже есть подпапка с таким именем", "A subfolder with this name already exists in the target folder")
		} else if strings.Contains(msg, agent.ErrOSDriverINFNotMovable.Error()) {
			msg = tr("В этой папке несколько INF — нельзя перенести один драйвер отдельно", "This folder contains multiple INFs; a single driver cannot be moved separately")
		}
		writeOSDriverImportError(w, status, msg)
		return
	}
	updated, err := osStore.UpdateOSDriverPackStats(r.Context(), pack.ID, res.Scan)
	if err != nil {
		writeOSDriverImportError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(updated.DisabledEntries) > 0 {
		if err := s.SyncOSDriversPolicy(r.Context()); err != nil {
			log.Printf("oh my boot_: sync OS drivers policy after move_infs: %v", err)
		}
	}
	contents, _ := api.InspectOSDriverPack(r.Context(), pack.Slug)
	_ = s.Store.Audit(r.Context(), info.User.ID, "os_drivers.move_infs", "ok", fmt.Sprintf("id=%d slug=%s target=%s moved=%s", pack.ID, pack.Slug, targetDir, strings.Join(res.Moved, ",")))
	s.InvalidateResourceAuthorsCache()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":       true,
		"pack":     updated,
		"moved":    res.Moved,
		"contents": decorateOSDriverContents(updated, contents),
	})
}

func (s *Server) osDriverPackCreateFolder(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	lang := normalizeLanguage(info.User.Language)
	tr := func(ru, en string) string {
		if lang == "en" {
			return en
		}
		return ru
	}
	api := s.osDriverAPI()
	osStore := s.osDriverStore()
	if api == nil || osStore == nil {
		writeOSDriverImportError(w, http.StatusServiceUnavailable, tr("Хранилище драйверов ОС недоступно", "OS driver storage is unavailable"))
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeOSDriverImportError(w, http.StatusBadRequest, tr("Некорректный идентификатор пакета", "Invalid pack identifier"))
		return
	}
	pack, err := osStore.OSDriverPack(r.Context(), id)
	if err != nil {
		writeOSDriverImportError(w, http.StatusNotFound, tr("Пакет драйверов ОС не найден", "OS driver pack not found"))
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		writeOSDriverImportError(w, http.StatusBadRequest, tr("Укажите имя папки", "Enter a folder name"))
		return
	}
	if !agent.ValidOSDriverSlug(name) {
		writeOSDriverImportError(w, http.StatusBadRequest, tr("Допустимы только латиница, цифры, «.», «_» и «-» (не начинать с точки)", "Only ASCII letters, digits, '.', '_' and '-' are allowed (cannot start with a dot)"))
		return
	}
	scan, err := api.CreateOSDriverFolder(r.Context(), pack.Slug, name)
	if err != nil {
		var statusErr *osDriverHTTPStatusError
		if errors.As(err, &statusErr) {
			switch statusErr.status {
			case http.StatusConflict:
				writeOSDriverImportError(w, http.StatusConflict, tr("Папка с таким именем уже существует в пакете", "A folder with this name already exists in the pack"))
				return
			case http.StatusNotFound:
				writeOSDriverImportError(w, http.StatusNotFound, tr("Пакет драйверов ОС не найден", "OS driver pack not found"))
				return
			}
		}
		writeOSDriverImportError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, err := osStore.UpdateOSDriverPackStats(r.Context(), pack.ID, scan)
	if err != nil {
		writeOSDriverImportError(w, http.StatusInternalServerError, err.Error())
		return
	}
	contents, _ := api.InspectOSDriverPack(r.Context(), pack.Slug)
	_ = s.Store.Audit(r.Context(), info.User.ID, "os_drivers.create_folder", "ok", fmt.Sprintf("id=%d slug=%s folder=%s", pack.ID, pack.Slug, name))
	s.InvalidateResourceAuthorsCache()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":       true,
		"folder":   name,
		"pack":     updated,
		"contents": decorateOSDriverContents(updated, contents),
	})
}

func (s *Server) osDriverPackRenameItem(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	lang := normalizeLanguage(info.User.Language)
	tr := func(ru, en string) string {
		if lang == "en" {
			return en
		}
		return ru
	}
	api := s.osDriverAPI()
	osStore := s.osDriverStore()
	if api == nil || osStore == nil {
		writeOSDriverImportError(w, http.StatusServiceUnavailable, tr("Хранилище драйверов ОС недоступно", "OS driver storage is unavailable"))
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeOSDriverImportError(w, http.StatusBadRequest, tr("Некорректный идентификатор пакета", "Invalid pack identifier"))
		return
	}
	pack, err := osStore.OSDriverPack(r.Context(), id)
	if err != nil {
		writeOSDriverImportError(w, http.StatusNotFound, tr("Пакет драйверов ОС не найден", "OS driver pack not found"))
		return
	}
	oldName := strings.TrimSpace(r.FormValue("old_name"))
	newName := strings.TrimSpace(r.FormValue("new_name"))
	if oldName == "" {
		writeOSDriverImportError(w, http.StatusBadRequest, tr("Не указана исходная папка", "Source folder is required"))
		return
	}
	if !agent.ValidOSDriverSlug(newName) {
		writeOSDriverImportError(w, http.StatusBadRequest, tr("Допустимы только латиница, цифры, «.», «_» и «-» (не начинать с точки)", "Only ASCII letters, digits, '.', '_' and '-' are allowed (cannot start with a dot)"))
		return
	}
	scan, err := api.RenameOSDriverEntry(r.Context(), pack.Slug, oldName, newName)
	if err != nil {
		var statusErr *osDriverHTTPStatusError
		if errors.As(err, &statusErr) {
			switch statusErr.status {
			case http.StatusConflict:
				writeOSDriverImportError(w, http.StatusConflict, tr("Папка с таким именем уже существует в пакете", "A folder with this name already exists in the pack"))
				return
			case http.StatusNotFound:
				writeOSDriverImportError(w, http.StatusNotFound, tr("Папка не найдена", "Folder not found"))
				return
			}
		}
		writeOSDriverImportError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, err := osStore.UpdateOSDriverPackStats(r.Context(), pack.ID, scan)
	if err != nil {
		writeOSDriverImportError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(updated.DisabledEntries) > 0 {
		if renamed, changed := renameDisabledEntry(updated.DisabledEntries, oldName, newName); changed {
			if p2, rErr := osStore.SetOSDriverPackDisabledEntries(r.Context(), pack.ID, renamed); rErr == nil {
				updated = p2
			}
		}
		if err := s.SyncOSDriversPolicy(r.Context()); err != nil {
			log.Printf("oh my boot_: sync OS drivers policy after rename_item: %v", err)
		}
	}
	contents, _ := api.InspectOSDriverPack(r.Context(), pack.Slug)
	_ = s.Store.Audit(r.Context(), info.User.ID, "os_drivers.rename_item", "ok", fmt.Sprintf("id=%d slug=%s from=%s to=%s", pack.ID, pack.Slug, oldName, newName))
	s.InvalidateResourceAuthorsCache()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":       true,
		"pack":     updated,
		"contents": decorateOSDriverContents(updated, contents),
	})
}

func (s *Server) osDriverPackToggle(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	lang := normalizeLanguage(info.User.Language)
	tr := func(ru, en string) string {
		if lang == "en" {
			return en
		}
		return ru
	}
	wantJSON := strings.Contains(r.Header.Get("Accept"), "application/json")
	fail := func(status int, msg string) {
		if wantJSON {
			writeOSDriverImportError(w, status, msg)
			return
		}
		http.Redirect(w, r, "/drivers?tab=os&error="+url.QueryEscape(msg), http.StatusSeeOther)
	}
	osStore := s.osDriverStore()
	if osStore == nil {
		fail(http.StatusServiceUnavailable, tr("Хранилище драйверов ОС недоступно", "OS driver storage is unavailable"))
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		fail(http.StatusBadRequest, tr("Некорректный идентификатор пакета", "Invalid pack identifier"))
		return
	}
	rawEnabled := strings.TrimSpace(r.FormValue("enabled"))
	var enabled bool
	switch rawEnabled {
	case "1", "true", "on":
		enabled = true
	case "0", "false", "off":
		enabled = false
	default:
		fail(http.StatusBadRequest, tr("Некорректное состояние пакета", "Invalid pack state"))
		return
	}
	if enabled {
		existing, getErr := osStore.OSDriverPack(r.Context(), id)
		if errors.Is(getErr, pgx.ErrNoRows) {
			fail(http.StatusNotFound, tr("Пакет драйверов ОС не найден", "OS driver pack not found"))
			return
		}
		if getErr != nil {
			fail(http.StatusInternalServerError, getErr.Error())
			return
		}
		if existing.INFCount == 0 {
			fail(http.StatusConflict, tr("Нельзя включить пустой пакет — сначала добавьте драйверы (.inf)", "Cannot enable an empty pack — add drivers (.inf) first"))
			return
		}
	}
	pack, err := osStore.SetOSDriverPackEnabled(r.Context(), id, enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(http.StatusNotFound, tr("Пакет драйверов ОС не найден", "OS driver pack not found"))
		return
	}
	if err != nil {
		fail(http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.SyncOSDriversPolicy(r.Context()); err != nil {
		log.Printf("oh my boot_: sync OS drivers policy after toggle pack: %v", err)
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "os_drivers.toggle_pack", "ok", fmt.Sprintf("id=%d slug=%s enabled=%v", pack.ID, pack.Slug, pack.Enabled))
	s.InvalidateResourceAuthorsCache()
	if wantJSON {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":      true,
			"id":      pack.ID,
			"enabled": pack.Enabled,
		})
		return
	}
	msg := tr("Пакет драйверов ОС включён", "OS driver pack enabled")
	if !pack.Enabled {
		msg = tr("Пакет драйверов ОС отключён", "OS driver pack disabled")
	}
	returnTo := safeOSDriversReturnTo(r.FormValue("return_to"), id)
	sep := "?"
	if strings.Contains(returnTo, "?") {
		sep = "&"
	}
	http.Redirect(w, r, returnTo+sep+"message="+url.QueryEscape(msg), http.StatusSeeOther)
}

func safeOSDriversReturnTo(raw string, id int64) string {
	ret := strings.TrimSpace(raw)
	if ret == fmt.Sprintf("/drivers/os/%d", id) {
		return ret
	}
	return "/drivers?tab=os"
}

func (s *Server) osDriversToggleBatch(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	lang := normalizeLanguage(info.User.Language)
	tr := func(ru, en string) string {
		if lang == "en" {
			return en
		}
		return ru
	}
	osStore := s.osDriverStore()
	if osStore == nil {
		http.Redirect(w, r, "/drivers?tab=os&error="+url.QueryEscape(tr("Хранилище драйверов ОС недоступно", "OS driver storage is unavailable")), http.StatusSeeOther)
		return
	}
	rawEnabled := strings.TrimSpace(r.FormValue("enabled"))
	var enabled bool
	switch rawEnabled {
	case "1", "true", "on":
		enabled = true
	case "0", "false", "off":
		enabled = false
	default:
		http.Redirect(w, r, "/drivers?tab=os&error="+url.QueryEscape(tr("Некорректное состояние пакета", "Invalid pack state")), http.StatusSeeOther)
		return
	}
	var ids []int64
	seen := make(map[int64]struct{})
	for _, raw := range r.Form["item"] {
		id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if err != nil || id <= 0 {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		http.Redirect(w, r, "/drivers?tab=os&error="+url.QueryEscape(tr("Выберите хотя бы один пакет", "Select at least one pack")), http.StatusSeeOther)
		return
	}
	var byID map[int64]OSDriverPack
	if packs, listErr := osStore.ListOSDriverPacks(r.Context()); listErr == nil {
		byID = make(map[int64]OSDriverPack, len(packs))
		for _, p := range packs {
			byID[p.ID] = p
		}
	}
	skippedEmpty := 0
	if enabled && byID != nil {
		filtered := make([]int64, 0, len(ids))
		for _, id := range ids {
			if p, ok := byID[id]; ok && p.INFCount == 0 {
				skippedEmpty++
				continue
			}
			filtered = append(filtered, id)
		}
		ids = filtered
		if len(ids) == 0 {
			http.Redirect(w, r, "/drivers?tab=os&error="+url.QueryEscape(tr("Нельзя включить пустые пакеты — сначала добавьте драйверы (.inf)", "Cannot enable empty packs — add drivers (.inf) first")), http.StatusSeeOther)
			return
		}
	}
	updatedCount, err := osStore.SetOSDriverPacksEnabled(r.Context(), ids, enabled)
	if err != nil {
		http.Redirect(w, r, "/drivers?tab=os&error="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	if err := s.SyncOSDriversPolicy(r.Context()); err != nil {
		log.Printf("oh my boot_: sync OS drivers policy after toggle batch: %v", err)
	}
	idStrs := make([]string, len(ids))
	for i, id := range ids {
		idStrs[i] = strconv.FormatInt(id, 10)
	}
	slugs := make([]string, 0, len(ids))
	if byID != nil {
		for _, id := range ids {
			if p, ok := byID[id]; ok && p.Slug != "" {
				slugs = append(slugs, p.Slug)
			}
		}
	}
	detail := fmt.Sprintf("ids=%s enabled=%v count=%d", strings.Join(idStrs, ","), enabled, updatedCount)
	if len(slugs) > 0 {
		detail = fmt.Sprintf("ids=%s slugs=%s enabled=%v count=%d", strings.Join(idStrs, ","), strings.Join(slugs, ","), enabled, updatedCount)
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "os_drivers.toggle_batch", "ok", detail)
	s.InvalidateResourceAuthorsCache()
	var msg string
	if enabled {
		msg = fmt.Sprintf(tr("Включено пакетов драйверов ОС: %d", "Enabled OS driver packs: %d"), updatedCount)
		if skippedEmpty > 0 {
			msg += fmt.Sprintf(tr(" (пропущено пустых: %d)", " (empty skipped: %d)"), skippedEmpty)
		}
	} else {
		msg = fmt.Sprintf(tr("Отключено пакетов драйверов ОС: %d", "Disabled OS driver packs: %d"), updatedCount)
	}
	http.Redirect(w, r, "/drivers?tab=os&message="+url.QueryEscape(msg), http.StatusSeeOther)
}

func (s *Server) osDriverPackToggleItem(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	lang := normalizeLanguage(info.User.Language)
	tr := func(ru, en string) string {
		if lang == "en" {
			return en
		}
		return ru
	}
	api := s.osDriverAPI()
	osStore := s.osDriverStore()
	if api == nil || osStore == nil {
		writeOSDriverImportError(w, http.StatusServiceUnavailable, tr("Хранилище драйверов ОС недоступно", "OS driver storage is unavailable"))
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeOSDriverImportError(w, http.StatusBadRequest, tr("Некорректный идентификатор пакета", "Invalid pack identifier"))
		return
	}
	pack, err := osStore.OSDriverPack(r.Context(), id)
	if err != nil {
		writeOSDriverImportError(w, http.StatusNotFound, tr("Пакет драйверов ОС не найден", "OS driver pack not found"))
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`+"\x00") {
		writeOSDriverImportError(w, http.StatusBadRequest, tr("Некорректное имя подпапки", "Invalid subfolder name"))
		return
	}
	rawEnabled := strings.TrimSpace(r.FormValue("enabled"))
	var enabled bool
	switch rawEnabled {
	case "1", "true", "on":
		enabled = true
	case "0", "false", "off":
		enabled = false
	default:
		writeOSDriverImportError(w, http.StatusBadRequest, tr("Некорректное состояние подпапки", "Invalid subfolder state"))
		return
	}
	contents, err := api.InspectOSDriverPack(r.Context(), pack.Slug)
	if err != nil {
		log.Printf("os driver pack %s inspect failed: %v", pack.Slug, err)
		writeOSDriverImportError(w, http.StatusBadGateway, err.Error())
		return
	}
	canonicalName := ""
	targetINFCount := 0
	for _, e := range contents.Entries {
		if e.Kind == "dir" && strings.EqualFold(e.Name, name) {
			canonicalName = e.Name
			targetINFCount = e.INFCount
			break
		}
	}
	if canonicalName == "" {
		writeOSDriverImportError(w, http.StatusNotFound, tr("Подпапка не найдена в пакете", "Subfolder not found in pack"))
		return
	}
	if enabled && targetINFCount == 0 {
		writeOSDriverImportError(w, http.StatusConflict, tr("Нельзя включить пустую папку — сначала добавьте драйверы (.inf)", "Cannot enable an empty folder — add drivers (.inf) first"))
		return
	}
	nextDisabled := toggleDisabledEntry(pack.DisabledEntries, canonicalName, enabled)
	updated, err := osStore.SetOSDriverPackDisabledEntries(r.Context(), pack.ID, nextDisabled)
	if err != nil {
		writeOSDriverImportError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.SyncOSDriversPolicy(r.Context()); err != nil {
		log.Printf("oh my boot_: sync OS drivers policy after toggle item: %v", err)
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "os_drivers.toggle_item", "ok", fmt.Sprintf("id=%d slug=%s item=%s enabled=%v", pack.ID, pack.Slug, canonicalName, enabled))
	s.InvalidateResourceAuthorsCache()
	decorated := decorateOSDriverContents(updated, contents)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":               true,
		"name":             canonicalName,
		"enabled":          enabled,
		"disabled_entries": updated.DisabledEntries,
		"active_dirs":      decorated.ActiveDirs,
		"total_dirs":       decorated.TotalDirs,
		"contents":         decorated,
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

func osDriverExportContentDisposition(baseName string, now time.Time, multi bool) string {
	if multi {
		return fmt.Sprintf(`attachment; filename="omb-os-drivers-%s.zip"`, now.Format("2006-01-02"))
	}
	cleaned := strings.TrimSpace(baseName)
	cleaned = strings.Map(func(r rune) rune {
		if r < 0x20 || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '-'
		}
		return r
	}, cleaned)
	cleaned = strings.Trim(cleaned, " .-")
	if cleaned == "" {
		cleaned = "os-drivers"
	}
	if isSafeASCIIFilename(cleaned) {
		return fmt.Sprintf(`attachment; filename="%s.zip"`, cleaned)
	}
	return fmt.Sprintf(`attachment; filename="os-drivers.zip"; filename*=UTF-8''%s`, rfc5987Encode(cleaned+".zip"))
}

func (s *Server) osDriversExportAll(w http.ResponseWriter, r *http.Request) {
	osStore := s.osDriverStore()
	if osStore == nil {
		http.Error(w, "Хранилище драйверов ОС недоступно", http.StatusServiceUnavailable)
		return
	}
	packs, err := osStore.ListOSDriverPacks(r.Context())
	if err != nil {
		http.Error(w, "Не удалось прочитать каталог драйверов ОС", http.StatusServiceUnavailable)
		return
	}
	items := make([]agent.OSDriverExportItem, 0, len(packs))
	for _, p := range packs {
		if p.FileCount > 0 {
			items = append(items, agent.OSDriverExportItem{Slug: p.Slug})
		}
	}
	if len(items) == 0 {
		http.Error(w, "Нет пакетов драйверов ОС с файлами для скачивания", http.StatusNotFound)
		return
	}
	s.streamOSDriversExport(w, r, items, "", true, fmt.Sprintf("count=%d mode=all", len(items)))
}

func (s *Server) osDriversExportBatch(w http.ResponseWriter, r *http.Request) {
	osStore := s.osDriverStore()
	if osStore == nil {
		http.Error(w, "Хранилище драйверов ОС недоступно", http.StatusServiceUnavailable)
		return
	}
	rawIDs := r.Form["item"]
	if len(rawIDs) == 0 {
		http.Error(w, "Не выбраны пакеты драйверов ОС", http.StatusBadRequest)
		return
	}
	packs, err := osStore.ListOSDriverPacks(r.Context())
	if err != nil {
		http.Error(w, "Не удалось прочитать каталог драйверов ОС", http.StatusServiceUnavailable)
		return
	}
	byID := make(map[int64]OSDriverPack, len(packs))
	for _, p := range packs {
		byID[p.ID] = p
	}
	seen := make(map[int64]bool, len(rawIDs))
	items := make([]agent.OSDriverExportItem, 0, len(rawIDs))
	var singleSlug string
	for _, raw := range rawIDs {
		id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if err != nil || id <= 0 {
			http.Error(w, "Некорректный идентификатор пакета", http.StatusBadRequest)
			return
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		p, ok := byID[id]
		if !ok {
			http.Error(w, "Пакет драйверов ОС не найден", http.StatusNotFound)
			return
		}
		if p.FileCount == 0 {
			continue
		}
		items = append(items, agent.OSDriverExportItem{Slug: p.Slug})
		singleSlug = p.Slug
	}
	if len(items) == 0 {
		http.Error(w, "Выбранные пакеты драйверов ОС пусты", http.StatusNotFound)
		return
	}
	multi := len(items) > 1
	detail := fmt.Sprintf("count=%d mode=selected", len(items))
	if !multi {
		detail = "slug=" + singleSlug + " mode=selected"
	}
	s.streamOSDriversExport(w, r, items, singleSlug, multi, detail)
}

func (s *Server) osDriverPackExportOne(w http.ResponseWriter, r *http.Request) {
	osStore := s.osDriverStore()
	if osStore == nil {
		http.Error(w, "Хранилище драйверов ОС недоступно", http.StatusServiceUnavailable)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "Некорректный идентификатор пакета", http.StatusBadRequest)
		return
	}
	pack, err := osStore.OSDriverPack(r.Context(), id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "Пакет драйверов ОС не найден", http.StatusNotFound)
			return
		}
		http.Error(w, "Не удалось прочитать пакет драйверов ОС", http.StatusServiceUnavailable)
		return
	}
	entry := strings.TrimSpace(r.URL.Query().Get("entry"))
	if entry != "" && (strings.ContainsAny(entry, `/\`) || entry == "." || entry == "..") {
		http.Error(w, "Некорректное имя папки или файла", http.StatusBadRequest)
		return
	}
	baseName := pack.Slug
	detail := fmt.Sprintf("id=%d slug=%s mode=single", pack.ID, pack.Slug)
	if entry != "" {
		baseName = pack.Slug + "-" + entry
		detail = fmt.Sprintf("id=%d slug=%s entry=%s mode=entry", pack.ID, pack.Slug, entry)
	}
	s.streamOSDriversExport(w, r, []agent.OSDriverExportItem{{Slug: pack.Slug, Entry: entry}}, baseName, false, detail)
}

func (s *Server) streamOSDriversExport(w http.ResponseWriter, r *http.Request, items []agent.OSDriverExportItem, baseName string, multi bool, auditDetail string) {
	api := s.osDriverAPI()
	if api == nil {
		http.Error(w, "Экспорт драйверов ОС недоступен", http.StatusServiceUnavailable)
		return
	}
	if !s.acquireDriverExportSlot() {
		w.Header().Set("Retry-After", "5")
		http.Error(w, "Слишком много одновременных выгрузок драйверов, попробуйте позже", http.StatusServiceUnavailable)
		return
	}
	defer s.releaseDriverExportSlot()

	userID := requestInfo(r).User.ID
	auditCtx := context.WithoutCancel(r.Context())

	body, err := api.ExportOSDrivers(r.Context(), items)
	if err != nil {
		_ = s.Store.Audit(auditCtx, userID, "os_drivers.export", "error", auditDetail)
		if errors.Is(err, os.ErrNotExist) {
			http.Error(w, "Файлы драйверов ОС не найдены", http.StatusNotFound)
			return
		}
		http.Error(w, "Не удалось подготовить архив драйверов ОС", http.StatusServiceUnavailable)
		return
	}
	defer body.Close()

	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Minute))
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", osDriverExportContentDisposition(baseName, time.Now(), multi))

	outcome := "ok"
	if _, err := io.Copy(w, body); err != nil {
		outcome = "error"
	}
	_ = s.Store.Audit(auditCtx, userID, "os_drivers.export", outcome, auditDetail)
}
