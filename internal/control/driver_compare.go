package control

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"omb/internal/drivers"
)

type DriverCompareEntry struct {
	ID            string    `json:"id"`
	Scope         string    `json:"scope"` // "os" or "winpe"
	PackID        int64     `json:"pack_id,omitempty"`
	PackTitle     string    `json:"pack_title"`
	PackSlug      string    `json:"pack_slug,omitempty"`
	IsCommon      bool      `json:"is_common,omitempty"`
	EntryName     string    `json:"entry_name,omitempty"`
	PkgSHA256     string    `json:"pkg_sha256,omitempty"`
	INFPath       string    `json:"inf_path"`
	INFSHA256     string    `json:"inf_sha256,omitempty"`
	ContentSHA256 string    `json:"content_sha256,omitempty"`
	Class         string    `json:"class,omitempty"`
	Provider      string    `json:"provider,omitempty"`
	Architecture  string    `json:"architecture,omitempty"`
	DriverDate    string    `json:"driver_date,omitempty"`
	DriverVersion string    `json:"driver_version,omitempty"`
	FileModTime   time.Time `json:"file_mtime,omitempty"`
	UploadedAt    time.Time `json:"uploaded_at,omitempty"`
	SizeBytes     int64     `json:"size_bytes,omitempty"`
	INFCount      int       `json:"inf_count,omitempty"`
	INFNames      []string  `json:"inf_names,omitempty"`
	HardwareIDs   []string  `json:"hardware_ids,omitempty"`
	AgeStatus     string    `json:"age_status,omitempty"` // "newest", "older", "same"
	AgeReason     string    `json:"age_reason,omitempty"` // "driver_ver", "file_mtime", "uploaded_at", "same"
	CanDelete     bool      `json:"can_delete"`
	InUse         bool      `json:"in_use,omitempty"`
	DeleteReason  string    `json:"delete_reason,omitempty"`
}

type DriverCompareGroup struct {
	Kind        string               `json:"kind"`  // "sha256" or "hardware_id"
	Scope       string               `json:"scope"` // "os" or "winpe"
	Key         string               `json:"key"`
	ExtraKeys   int                  `json:"extra_keys,omitempty"`
	Label       string               `json:"label,omitempty"`
	SamePack    bool                 `json:"same_pack,omitempty"`
	Items       []DriverCompareEntry `json:"items"`
}

type DriverCompareSummary struct {
	TotalGroups  int `json:"total_groups"`
	SHAGroups    int `json:"sha_groups"`
	HWIDGroups   int `json:"hwid_groups"`
	TotalEntries int `json:"total_entries"`
}

type DriverCompareResult struct {
	Groups  []DriverCompareGroup `json:"groups"`
	Entries []DriverCompareEntry `json:"entries"`
	Summary DriverCompareSummary `json:"summary"`
}

func driverCompareItemKey(e DriverCompareEntry) string {
	if e.Scope == "os" {
		return "os:" + strconv.FormatInt(e.PackID, 10) + ":" + e.EntryName
	}
	return "winpe:" + e.PkgSHA256
}

func compareEntryFreshnessReason(a, b DriverCompareEntry) (int, string) {
	if c := drivers.CompareDriverVersions(a.DriverDate, a.DriverVersion, b.DriverDate, b.DriverVersion); c != 0 {
		return c, "driver_ver"
	}
	if !a.FileModTime.Equal(b.FileModTime) {
		if a.FileModTime.After(b.FileModTime) {
			return 1, "file_mtime"
		}
		return -1, "file_mtime"
	}
	if !a.UploadedAt.Equal(b.UploadedAt) {
		if a.UploadedAt.After(b.UploadedAt) {
			return 1, "uploaded_at"
		}
		return -1, "uploaded_at"
	}
	return 0, "same"
}

func compareEntryFreshness(a, b DriverCompareEntry) int {
	c, _ := compareEntryFreshnessReason(a, b)
	return c
}

func rankCompareGroupItems(items []DriverCompareEntry) []DriverCompareEntry {
	out := append([]DriverCompareEntry(nil), items...)
	sort.SliceStable(out, func(i, j int) bool {
		if c := compareEntryFreshness(out[i], out[j]); c != 0 {
			return c > 0
		}
		if out[i].IsCommon != out[j].IsCommon {
			return out[i].IsCommon
		}
		if out[i].InUse != out[j].InUse {
			return out[i].InUse
		}
		return out[i].ID < out[j].ID
	})
	if len(out) == 0 {
		return out
	}
	first := out[0]
	allSameFreshness := true
	firstDiffReason := "same"
	for i := 1; i < len(out); i++ {
		if c, r := compareEntryFreshnessReason(first, out[i]); c != 0 {
			allSameFreshness = false
			if firstDiffReason == "same" {
				firstDiffReason = r
			}
			break
		}
	}
	for i := range out {
		if allSameFreshness {
			out[i].AgeReason = "same"
			if i == 0 {
				out[i].AgeStatus = "newest"
			} else {
				out[i].AgeStatus = "same"
			}
			continue
		}
		c, r := compareEntryFreshnessReason(first, out[i])
		if c == 0 {
			out[i].AgeStatus = "newest"
			out[i].AgeReason = firstDiffReason
		} else {
			out[i].AgeStatus = "older"
			out[i].AgeReason = r
		}
	}
	return out
}

func groupSamePack(items []DriverCompareEntry) bool {
	if len(items) < 2 {
		return false
	}
	if items[0].Scope != "os" {
		return false
	}
	pid := items[0].PackID
	for _, it := range items[1:] {
		if it.PackID != pid {
			return false
		}
	}
	return true
}

func groupLabel(items []DriverCompareEntry) string {
	for _, it := range items {
		parts := make([]string, 0, 2)
		if it.Class != "" {
			parts = append(parts, it.Class)
		}
		if it.Provider != "" {
			parts = append(parts, it.Provider)
		}
		if len(parts) > 0 {
			return strings.Join(parts, " · ")
		}
	}
	return ""
}

func memberSignature(scope string, items []DriverCompareEntry) string {
	keys := make([]string, 0, len(items))
	for _, it := range items {
		keys = append(keys, driverCompareItemKey(it))
	}
	sort.Strings(keys)
	return scope + "|" + strings.Join(keys, ",")
}

// CompareDrivers groups exact SHA-256 duplicates and Hardware ID overlaps across
// OS driver entries and WinPE driver packages, ranking each group from newest to oldest.
func CompareDrivers(entries []DriverCompareEntry) DriverCompareResult {
	res := DriverCompareResult{
		Groups:  []DriverCompareGroup{},
		Entries: entries,
	}
	seenMemberSigs := map[string]bool{}

	// 1. Exact duplicates by ContentSHA256 (OS subfolders) and INFSHA256.
	byContent := map[string]map[string]DriverCompareEntry{}
	byINFSHA := map[string]map[string]DriverCompareEntry{}
	for _, e := range entries {
		itemKey := driverCompareItemKey(e)
		if e.ContentSHA256 != "" {
			k := e.Scope + "|" + e.ContentSHA256
			if byContent[k] == nil {
				byContent[k] = map[string]DriverCompareEntry{}
			}
			if _, ok := byContent[k][itemKey]; !ok {
				byContent[k][itemKey] = e
			}
		}
		if e.INFSHA256 != "" {
			k := e.Scope + "|" + e.INFSHA256
			if byINFSHA[k] == nil {
				byINFSHA[k] = map[string]DriverCompareEntry{}
			}
			if _, ok := byINFSHA[k][itemKey]; !ok {
				byINFSHA[k][itemKey] = e
			}
		}
	}

	addSHAGroups := func(buckets map[string]map[string]DriverCompareEntry, kind string) {
		keys := make([]string, 0, len(buckets))
		for k := range buckets {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			m := buckets[k]
			if len(m) < 2 {
				continue
			}
			parts := strings.SplitN(k, "|", 2)
			scope, hash := parts[0], parts[1]
			items := make([]DriverCompareEntry, 0, len(m))
			for _, it := range m {
				items = append(items, it)
			}
			sig := memberSignature(scope, items)
			if seenMemberSigs[sig] {
				continue
			}
			seenMemberSigs[sig] = true
			ranked := rankCompareGroupItems(items)
			res.Groups = append(res.Groups, DriverCompareGroup{
				Kind:     kind,
				Scope:    scope,
				Key:      hash,
				Label:    groupLabel(ranked),
				SamePack: groupSamePack(ranked),
				Items:    ranked,
			})
			res.Summary.SHAGroups++
		}
	}
	addSHAGroups(byContent, "folder_duplicate")
	addSHAGroups(byINFSHA, "sha256")

	// 2. Hardware ID overlaps (collapse identical member sets into one group).
	byHWID := map[string]map[string]DriverCompareEntry{}
	for _, e := range entries {
		itemKey := driverCompareItemKey(e)
		for _, hwid := range e.HardwareIDs {
			hwid = strings.ToUpper(strings.TrimSpace(hwid))
			if hwid == "" {
				continue
			}
			k := e.Scope + "|" + hwid
			if byHWID[k] == nil {
				byHWID[k] = map[string]DriverCompareEntry{}
			}
			prev, exists := byHWID[k][itemKey]
			if !exists || compareEntryFreshness(e, prev) > 0 {
				byHWID[k][itemKey] = e
			}
		}
	}

	type hwidCluster struct {
		scope string
		hwids []string
		items []DriverCompareEntry
	}
	clusters := map[string]*hwidCluster{}
	hwidKeys := make([]string, 0, len(byHWID))
	for k := range byHWID {
		hwidKeys = append(hwidKeys, k)
	}
	sort.Strings(hwidKeys)
	for _, k := range hwidKeys {
		m := byHWID[k]
		if len(m) < 2 {
			continue
		}
		parts := strings.SplitN(k, "|", 2)
		scope, hwid := parts[0], parts[1]
		items := make([]DriverCompareEntry, 0, len(m))
		for _, it := range m {
			items = append(items, it)
		}
		sig := memberSignature(scope, items)
		if seenMemberSigs[sig] {
			continue
		}
		cl := clusters[sig]
		if cl == nil {
			cl = &hwidCluster{scope: scope, items: items}
			clusters[sig] = cl
		}
		cl.hwids = append(cl.hwids, hwid)
	}
	clusterSigs := make([]string, 0, len(clusters))
	for sig := range clusters {
		clusterSigs = append(clusterSigs, sig)
	}
	sort.Strings(clusterSigs)
	for _, sig := range clusterSigs {
		cl := clusters[sig]
		sort.Strings(cl.hwids)
		ranked := rankCompareGroupItems(cl.items)
		res.Groups = append(res.Groups, DriverCompareGroup{
			Kind:      "hardware_id",
			Scope:     cl.scope,
			Key:       cl.hwids[0],
			ExtraKeys: len(cl.hwids) - 1,
			Label:     groupLabel(ranked),
			SamePack:  groupSamePack(ranked),
			Items:     ranked,
		})
		res.Summary.HWIDGroups++
	}

	sort.SliceStable(res.Groups, func(i, j int) bool {
		if res.Groups[i].SamePack != res.Groups[j].SamePack {
			return res.Groups[i].SamePack
		}
		if res.Groups[i].Kind != res.Groups[j].Kind {
			return res.Groups[i].Kind == "sha256"
		}
		return res.Groups[i].Key < res.Groups[j].Key
	})
	res.Summary.TotalGroups = len(res.Groups)
	res.Summary.TotalEntries = len(entries)
	return res
}

func filterDriverCompareEntries(entries []DriverCompareEntry, q string) []DriverCompareEntry {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return entries
	}
	tokens := strings.Fields(q)
	out := make([]DriverCompareEntry, 0, len(entries))
	for _, e := range entries {
		hay := strings.ToLower(strings.Join([]string{
			e.PackTitle, e.PackSlug, e.EntryName, e.INFPath, path.Base(e.INFPath),
			e.INFSHA256, e.ContentSHA256, e.PkgSHA256,
			e.Class, e.Provider, e.DriverDate, e.DriverVersion,
			strings.Join(e.HardwareIDs, " "),
		}, " "))
		matched := true
		for _, tok := range tokens {
			if !strings.Contains(hay, tok) {
				matched = false
				break
			}
		}
		if matched {
			out = append(out, e)
		}
	}
	return out
}

func (s *Server) collectDriverCompareEntries(ctx context.Context, scope string, packIDFilter int64, isAdmin bool) ([]DriverCompareEntry, error) {
	var out []DriverCompareEntry
	if scope == "" || scope == "all" || scope == "os" {
		if osStore := s.osDriverStore(); osStore != nil {
			packs, err := osStore.ListOSDriverPacks(ctx)
			if err != nil {
				return nil, err
			}
			api := s.osDriverAPI()
			for _, pack := range packs {
				if packIDFilter > 0 && pack.ID != packIDFilter {
					continue
				}
				if api == nil {
					continue
				}
				contents, err := api.InspectOSDriverPack(ctx, pack.Slug)
				if err != nil {
					continue
				}
				packTitle := pack.Title
				if packTitle == "" {
					packTitle = pack.Slug
				}
				for _, entry := range contents.Entries {
					infNames := make([]string, 0, len(entry.INFs))
					for _, x := range entry.INFs {
						infNames = append(infNames, path.Base(x.Path))
					}
					for _, inf := range entry.INFs {
						id := "os:" + strconv.FormatInt(pack.ID, 10) + ":" + entry.Name + ":" + inf.Path
						out = append(out, DriverCompareEntry{
							ID:            id,
							Scope:         "os",
							PackID:        pack.ID,
							PackTitle:     packTitle,
							PackSlug:      pack.Slug,
							IsCommon:      pack.IsCommon,
							EntryName:     entry.Name,
							INFPath:       inf.Path,
							INFSHA256:     inf.SHA256,
							ContentSHA256: entry.ContentSHA256,
							Class:         inf.Class,
							Provider:      inf.Provider,
							Architecture:  inf.Architecture,
							DriverDate:    inf.DriverDate,
							DriverVersion: inf.DriverVersion,
							FileModTime:   inf.ModTime,
							UploadedAt:    pack.CreatedAt,
							SizeBytes:     entry.SizeBytes,
							INFCount:      len(entry.INFs),
							INFNames:      infNames,
							HardwareIDs:   inf.HardwareIDs,
							CanDelete:     isAdmin,
						})
					}
				}
			}
		}
	}
	if packIDFilter == 0 && (scope == "" || scope == "all" || scope == "winpe") {
		pkgs, err := s.Store.DriverPackages(ctx)
		if err != nil {
			return nil, err
		}
		configs, _ := s.Store.DriverConfigs(ctx)
		profiles, _ := s.Store.WindowsProfiles(ctx)
		usage := s.loadDriverUsage(ctx, profiles, configs)
		for _, pkg := range pkgs {
			inUse := !usage.Available || len(usage.Packages[pkg.SHA256]) > 0
			reason := ""
			if !usage.Available {
				reason = "Не удалось проверить использование"
			} else if len(usage.Packages[pkg.SHA256]) > 0 {
				reason = "Используется конфигурацией WinPE"
			}
			pkgTitle := pkg.Title
			if pkgTitle == "" {
				short := pkg.SHA256
				if len(short) > 8 {
					short = short[:8]
				}
				pkgTitle = short
			}
			for _, inf := range pkg.Inventory.INFs {
				infSHA := inf.SHA256
				infMT := inf.ModTime
				if infSHA == "" || infMT.IsZero() {
					for _, f := range pkg.Inventory.Files {
						if strings.EqualFold(f.Path, inf.Path) {
							if infSHA == "" {
								infSHA = f.SHA256
							}
							if infMT.IsZero() {
								infMT = f.ModTime
							}
							break
						}
					}
				}
				out = append(out, DriverCompareEntry{
					ID:            "winpe:" + pkg.SHA256 + ":" + inf.Path,
					Scope:         "winpe",
					PackTitle:     pkgTitle,
					PkgSHA256:     pkg.SHA256,
					INFPath:       inf.Path,
					INFSHA256:     infSHA,
					ContentSHA256: pkg.SHA256,
					Class:         inf.Class,
					Provider:      inf.Provider,
					Architecture:  inf.Architecture,
					DriverDate:    inf.DriverDate,
					DriverVersion: inf.DriverVersion,
					FileModTime:   infMT,
					UploadedAt:    pkg.CreatedAt,
					SizeBytes:     pkg.TotalSize(),
					HardwareIDs:   inf.HardwareIDs,
					CanDelete:     isAdmin && !inUse,
					InUse:         inUse,
					DeleteReason:  reason,
				})
			}
		}
	}
	return out, nil
}

//go:embed driver_compare.js
var driverCompareJS []byte

func (s *Server) driverCompareScript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	_, _ = w.Write(driverCompareJS)
}

func (s *Server) driverCompareJSON(w http.ResponseWriter, r *http.Request) {
	scope := strings.TrimSpace(r.URL.Query().Get("scope"))
	if scope != "os" && scope != "winpe" {
		scope = "all"
	}
	var packID int64
	if raw := strings.TrimSpace(r.URL.Query().Get("pack_id")); raw != "" {
		if id, err := strconv.ParseInt(raw, 10, 64); err == nil && id > 0 {
			packID = id
			scope = "os"
		}
	}
	isAdmin := requestInfo(r).User.Role == "admin"
	entries, err := s.collectDriverCompareEntries(r.Context(), scope, packID, isAdmin)
	if err != nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Не удалось прочитать драйверы")
		return
	}
	res := CompareDrivers(entries)
	if q := strings.TrimSpace(r.URL.Query().Get("q")); q != "" {
		res.Entries = filterDriverCompareEntries(entries, q)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(res)
}

type driverCompareDeleteRequest struct {
	Items []struct {
		Scope     string `json:"scope"`
		PackID    int64  `json:"pack_id,omitempty"`
		EntryName string `json:"entry_name,omitempty"`
		PkgSHA256 string `json:"pkg_sha256,omitempty"`
	} `json:"items"`
}

type driverCompareDeleteResponse struct {
	Deleted int      `json:"deleted"`
	Errors  []string `json:"errors,omitempty"`
}

func (s *Server) driverCompareDelete(w http.ResponseWriter, r *http.Request) {
	var req driverCompareDeleteRequest
	if rawItems := strings.TrimSpace(r.FormValue("items")); rawItems != "" {
		if err := json.Unmarshal([]byte(rawItems), &req.Items); err != nil {
			writeJSONError(w, http.StatusBadRequest, "Некорректный запрос")
			return
		}
	} else {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			writeJSONError(w, http.StatusBadRequest, "Некорректный запрос")
			return
		}
	}
	if len(req.Items) == 0 {
		writeJSONError(w, http.StatusBadRequest, "Ничего не выбрано для удаления")
		return
	}
	info := requestInfo(r)
	resp := driverCompareDeleteResponse{}

	osByPack := map[int64][]string{}
	seenOS := map[string]bool{}
	seenWinPE := map[string]bool{}
	var winpeSHAs []string
	for _, it := range req.Items {
		switch it.Scope {
		case "os":
			name := strings.TrimSpace(it.EntryName)
			if it.PackID <= 0 || name == "" {
				continue
			}
			k := strconv.FormatInt(it.PackID, 10) + ":" + name
			if !seenOS[k] {
				seenOS[k] = true
				osByPack[it.PackID] = append(osByPack[it.PackID], name)
			}
		case "winpe":
			sha := strings.TrimSpace(it.PkgSHA256)
			if !validAnswerHash(sha) {
				continue
			}
			if !seenWinPE[sha] {
				seenWinPE[sha] = true
				winpeSHAs = append(winpeSHAs, sha)
			}
		}
	}

	if len(osByPack) > 0 {
		osStore := s.osDriverStore()
		api := s.osDriverAPI()
		if osStore == nil || api == nil {
			resp.Errors = append(resp.Errors, "Служба драйверов ОС недоступна")
		} else {
			for packID, names := range osByPack {
				pack, err := osStore.OSDriverPack(r.Context(), packID)
				if err != nil {
					resp.Errors = append(resp.Errors, "Пакет драйверов ОС не найден")
					continue
				}
				scan, err := api.DeleteOSDriverEntries(r.Context(), pack.Slug, names)
				if err != nil {
					resp.Errors = append(resp.Errors, pack.Slug+": "+err.Error())
					continue
				}
				updated, uErr := osStore.UpdateOSDriverPackStats(r.Context(), pack.ID, scan)
				if uErr == nil && len(updated.DisabledEntries) > 0 {
					if pruned, changed := pruneDisabledEntries(updated.DisabledEntries, scan.DirNames); changed {
						_, _ = osStore.SetOSDriverPackDisabledEntries(r.Context(), pack.ID, pruned)
					}
				}
				_ = s.Store.Audit(r.Context(), info.User.ID, "os_drivers.delete_items", "ok", fmt.Sprintf("id=%d slug=%s deleted=%s inf=%d files=%d size=%d", pack.ID, pack.Slug, strings.Join(names, ","), scan.INFCount, scan.FileCount, scan.SizeBytes))
				resp.Deleted += len(names)
			}
		}
	}

	for _, sha := range winpeSHAs {
		status, msg := s.removeDriverPackage(r.Context(), info.User.ID, sha)
		if status != 0 {
			resp.Errors = append(resp.Errors, sha[:8]+": "+msg)
			continue
		}
		resp.Deleted++
	}
	if resp.Deleted > 0 {
		s.InvalidateResourceAuthorsCache()
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}
