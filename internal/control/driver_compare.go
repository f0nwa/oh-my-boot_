package control

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"omb/internal/drivers"
)

type DriverCompareEntry struct {
	ID              string    `json:"id"`
	Scope           string    `json:"scope"` // "os" or "winpe"
	PackID          int64     `json:"pack_id,omitempty"`
	PackTitle       string    `json:"pack_title"`
	PackSlug        string    `json:"pack_slug,omitempty"`
	IsCommon        bool      `json:"is_common,omitempty"`
	EntryName       string    `json:"entry_name,omitempty"`
	PkgSHA256       string    `json:"pkg_sha256,omitempty"`
	INFPath         string    `json:"inf_path"`
	INFSHA256       string    `json:"inf_sha256,omitempty"`
	ContentSHA256   string    `json:"content_sha256,omitempty"`
	Class           string    `json:"class,omitempty"`
	Provider        string    `json:"provider,omitempty"`
	ExtensionID     string    `json:"extension_id,omitempty"`
	Architecture    string    `json:"architecture,omitempty"`
	DriverDate      string    `json:"driver_date,omitempty"`
	DriverVersion   string    `json:"driver_version,omitempty"`
	FileModTime     time.Time `json:"file_mtime,omitempty"`
	UploadedAt      time.Time `json:"uploaded_at,omitempty"`
	SizeBytes       int64     `json:"size_bytes,omitempty"`
	FolderFileCount int       `json:"folder_file_count,omitempty"`
	INFCount        int       `json:"inf_count,omitempty"`
	INFNames        []string  `json:"inf_names,omitempty"`
	SharedINFs      []string  `json:"shared_infs,omitempty"`
	UniqueINFs      []string  `json:"unique_infs,omitempty"`
	DeleteKind      string    `json:"delete_kind,omitempty"` // "folder", "dir", "file", "pkg"
	DeleteTarget    string    `json:"delete_target,omitempty"`
	DeleteFileCount int       `json:"delete_file_count,omitempty"`
	DeleteSizeBytes int64     `json:"delete_size_bytes,omitempty"`
	HardwareIDs     []string  `json:"hardware_ids,omitempty"`
	AgeStatus       string    `json:"age_status,omitempty"` // "newest", "older", "same"
	AgeReason       string    `json:"age_reason,omitempty"` // "driver_ver", "file_mtime", "uploaded_at", "same"
	CanDelete       bool      `json:"can_delete"`
	InUse           bool      `json:"in_use,omitempty"`
	DeleteReason    string    `json:"delete_reason,omitempty"`
}

type DriverCompareGroup struct {
	Kind       string               `json:"kind"`        // "folder_duplicate", "sha256", or "hardware_id"
	Scope      string               `json:"scope"`       // "os" or "winpe"
	DeleteMode string               `json:"delete_mode"` // "folder", "inf", or "winpe"
	Key        string               `json:"key"`
	ExtraKeys  int                  `json:"extra_keys,omitempty"`
	Label      string               `json:"label,omitempty"`
	SamePack   bool                 `json:"same_pack,omitempty"`
	Items      []DriverCompareEntry `json:"items"`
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

func driverCompareFolderKey(e DriverCompareEntry) string {
	if e.Scope == "os" {
		return "os:" + strconv.FormatInt(e.PackID, 10) + ":" + e.EntryName
	}
	return "winpe:" + e.PkgSHA256
}

func driverCompareINFKey(e DriverCompareEntry) string {
	if e.Scope == "os" {
		return "os:" + strconv.FormatInt(e.PackID, 10) + ":" + e.EntryName + ":" + e.INFPath
	}
	return "winpe:" + e.PkgSHA256 + ":" + e.INFPath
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

func memberFolderSignature(scope string, items []DriverCompareEntry) string {
	seen := map[string]bool{}
	keys := make([]string, 0, len(items))
	for _, it := range items {
		k := driverCompareFolderKey(it)
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return scope + "|" + strings.Join(keys, ",")
}

func memberINFSignature(scope string, items []DriverCompareEntry) string {
	keys := make([]string, 0, len(items))
	for _, it := range items {
		keys = append(keys, driverCompareINFKey(it))
	}
	sort.Strings(keys)
	return scope + "|" + strings.Join(keys, ",")
}

func dedupeNamesPreserveOrder(names []string) []string {
	if len(names) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(names))
	out := make([]string, 0, len(names))
	for _, n := range names {
		low := strings.ToLower(strings.TrimSpace(n))
		if low == "" || seen[low] {
			continue
		}
		seen[low] = true
		out = append(out, n)
	}
	return out
}

func populateGroupFolderDiff(items []DriverCompareEntry, groupKind string) {
	if len(items) == 0 {
		return
	}
	if groupKind == "folder_duplicate" {
		for i := range items {
			items[i].SharedINFs = dedupeNamesPreserveOrder(items[i].INFNames)
			items[i].UniqueINFs = nil
			if items[i].Scope == "os" {
				items[i].DeleteKind = "folder"
				items[i].DeleteTarget = items[i].EntryName
				items[i].DeleteFileCount = items[i].FolderFileCount
				items[i].DeleteSizeBytes = items[i].SizeBytes
			}
		}
		return
	}
	for i := range items {
		if len(items[i].INFNames) == 0 {
			continue
		}
		myFolder := driverCompareFolderKey(items[i])
		peerNames := map[string]bool{}
		hasPeerFolder := false
		for j := range items {
			if driverCompareFolderKey(items[j]) == myFolder {
				continue
			}
			hasPeerFolder = true
			for _, n := range items[j].INFNames {
				peerNames[strings.ToLower(strings.TrimSpace(n))] = true
			}
		}
		if !hasPeerFolder {
			continue
		}
		curINF := strings.ToLower(path.Base(items[i].INFPath))
		var shared, uniq []string
		for _, n := range dedupeNamesPreserveOrder(items[i].INFNames) {
			low := strings.ToLower(strings.TrimSpace(n))
			if peerNames[low] {
				if low != curINF {
					shared = append(shared, n)
				}
			} else {
				uniq = append(uniq, n)
			}
		}
		items[i].SharedINFs = shared
		items[i].UniqueINFs = uniq
	}
}

func groupDeleteMode(scope, kind string) string {
	if scope != "os" {
		return "winpe"
	}
	if kind == "folder_duplicate" {
		return "folder"
	}
	return "inf"
}

func groupKindOrder(kind string) int {
	switch kind {
	case "folder_duplicate":
		return 0
	case "sha256":
		return 1
	default:
		return 2
	}
}

type driverVersionGroup struct {
	scope string
	hwids []string
	items []DriverCompareEntry
}

var driverVersionNumber = regexp.MustCompile(`^[0-9]+(\.[0-9]+)*$`)
var extensionGUID = regexp.MustCompile(`^\{[0-9A-F]{8}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{12}\}$`)

// The same device may require a base driver and several independent extensions.
// Only compare versions within a known class, provider and (for extensions) GUID.
func driverVersionGroups(entries []DriverCompareEntry) []driverVersionGroup {
	type key struct{ scope, class, provider, extension, hwid string }
	byDevice := make(map[key]map[string]*DriverCompareEntry)
	for i := range entries {
		e := &entries[i]
		k := key{
			scope:    e.Scope,
			class:    strings.ToUpper(strings.TrimSpace(e.Class)),
			provider: strings.ToUpper(strings.TrimSpace(e.Provider)),
		}
		if k.class == "" || k.provider == "" || strings.HasPrefix(k.class, "%") || strings.HasPrefix(k.provider, "%") {
			continue
		}
		if !driverVersionNumber.MatchString(strings.TrimSpace(e.DriverVersion)) {
			continue
		}
		if k.class == "EXTENSION" {
			k.extension = strings.ToUpper(strings.TrimSpace(e.ExtensionID))
			if !extensionGUID.MatchString(k.extension) {
				continue
			}
		}
		infKey := driverCompareINFKey(*e)
		for _, hwid := range e.HardwareIDs {
			k.hwid = strings.ToUpper(strings.TrimSpace(hwid))
			if k.hwid == "" {
				continue
			}
			if byDevice[k] == nil {
				byDevice[k] = make(map[string]*DriverCompareEntry)
			}
			if prev := byDevice[k][infKey]; prev == nil || compareEntryFreshness(*e, *prev) > 0 {
				byDevice[k][infKey] = e
			}
		}
	}

	// Collapse Hardware IDs shared by the same set of INF files.
	clusters := make(map[string]*driverVersionGroup)
	var signatures []string
	for k, members := range byDevice {
		if len(members) < 2 {
			continue
		}
		items := make([]DriverCompareEntry, 0, len(members))
		different := false
		for _, e := range members {
			if len(items) > 0 && drivers.CompareDriverVersions("", items[0].DriverVersion, "", e.DriverVersion) != 0 {
				different = true
			}
			items = append(items, *e)
		}
		if !different {
			continue
		}
		sig := memberINFSignature(k.scope, items)
		if clusters[sig] == nil {
			clusters[sig] = &driverVersionGroup{scope: k.scope, items: items}
			signatures = append(signatures, sig)
		}
		clusters[sig].hwids = append(clusters[sig].hwids, k.hwid)
	}
	sort.Strings(signatures)
	groups := make([]driverVersionGroup, 0, len(signatures))
	for _, sig := range signatures {
		cl := clusters[sig]
		sort.Strings(cl.hwids)
		groups = append(groups, *cl)
	}
	return groups
}

// CompareDrivers groups exact folder duplicates, per-INF SHA-256 duplicates, and
// Hardware ID overlaps across OS driver entries and WinPE driver packages,
// ranking each group from newest to oldest.
func CompareDrivers(entries []DriverCompareEntry) DriverCompareResult {
	res := DriverCompareResult{
		Groups:  []DriverCompareGroup{},
		Entries: entries,
	}
	folderDupSigs := map[string]bool{}
	seenINFSigs := map[string]bool{}

	// 1a. Exact folder duplicates by ContentSHA256 (OS subfolders / WinPE packages).
	byContent := map[string]map[string]DriverCompareEntry{}
	// 1b. Exact per-INF duplicates by INFSHA256.
	byINFSHA := map[string]map[string]DriverCompareEntry{}
	for _, e := range entries {
		folderKey := driverCompareFolderKey(e)
		infKey := driverCompareINFKey(e)
		if e.ContentSHA256 != "" {
			k := e.Scope + "|" + e.ContentSHA256
			if byContent[k] == nil {
				byContent[k] = map[string]DriverCompareEntry{}
			}
			if _, ok := byContent[k][folderKey]; !ok {
				byContent[k][folderKey] = e
			}
		}
		if e.INFSHA256 != "" {
			k := e.Scope + "|" + e.INFSHA256
			if byINFSHA[k] == nil {
				byINFSHA[k] = map[string]DriverCompareEntry{}
			}
			if _, ok := byINFSHA[k][infKey]; !ok {
				byINFSHA[k][infKey] = e
			}
		}
	}

	contentKeys := make([]string, 0, len(byContent))
	for k := range byContent {
		contentKeys = append(contentKeys, k)
	}
	sort.Strings(contentKeys)
	for _, k := range contentKeys {
		m := byContent[k]
		if len(m) < 2 {
			continue
		}
		parts := strings.SplitN(k, "|", 2)
		scope, hash := parts[0], parts[1]
		items := make([]DriverCompareEntry, 0, len(m))
		for _, it := range m {
			items = append(items, it)
		}
		folderSig := memberFolderSignature(scope, items)
		if folderDupSigs[folderSig] {
			continue
		}
		folderDupSigs[folderSig] = true
		ranked := rankCompareGroupItems(items)
		populateGroupFolderDiff(ranked, "folder_duplicate")
		res.Groups = append(res.Groups, DriverCompareGroup{
			Kind:       "folder_duplicate",
			Scope:      scope,
			DeleteMode: groupDeleteMode(scope, "folder_duplicate"),
			Key:        hash,
			Label:      groupLabel(ranked),
			SamePack:   groupSamePack(ranked),
			Items:      ranked,
		})
		res.Summary.SHAGroups++
	}

	infSHAKeys := make([]string, 0, len(byINFSHA))
	for k := range byINFSHA {
		infSHAKeys = append(infSHAKeys, k)
	}
	sort.Strings(infSHAKeys)
	for _, k := range infSHAKeys {
		m := byINFSHA[k]
		if len(m) < 2 {
			continue
		}
		parts := strings.SplitN(k, "|", 2)
		scope, hash := parts[0], parts[1]
		items := make([]DriverCompareEntry, 0, len(m))
		for _, it := range m {
			items = append(items, it)
		}
		if folderDupSigs[memberFolderSignature(scope, items)] {
			continue
		}
		infSig := memberINFSignature(scope, items)
		if seenINFSigs[infSig] {
			continue
		}
		seenINFSigs[infSig] = true
		ranked := rankCompareGroupItems(items)
		populateGroupFolderDiff(ranked, "sha256")
		res.Groups = append(res.Groups, DriverCompareGroup{
			Kind:       "sha256",
			Scope:      scope,
			DeleteMode: groupDeleteMode(scope, "sha256"),
			Key:        hash,
			Label:      groupLabel(ranked),
			SamePack:   groupSamePack(ranked),
			Items:      ranked,
		})
		res.Summary.SHAGroups++
	}

	// 2. Different versions of the same driver, excluding exact duplicates.
	for _, cl := range driverVersionGroups(entries) {
		if folderDupSigs[memberFolderSignature(cl.scope, cl.items)] || seenINFSigs[memberINFSignature(cl.scope, cl.items)] {
			continue
		}
		ranked := rankCompareGroupItems(cl.items)
		populateGroupFolderDiff(ranked, "hardware_id")
		res.Groups = append(res.Groups, DriverCompareGroup{
			Kind:       "hardware_id",
			Scope:      cl.scope,
			DeleteMode: groupDeleteMode(cl.scope, "hardware_id"),
			Key:        cl.hwids[0],
			ExtraKeys:  len(cl.hwids) - 1,
			Label:      groupLabel(ranked),
			SamePack:   groupSamePack(ranked),
			Items:      ranked,
		})
		res.Summary.HWIDGroups++
	}

	sort.SliceStable(res.Groups, func(i, j int) bool {
		if res.Groups[i].SamePack != res.Groups[j].SamePack {
			return res.Groups[i].SamePack
		}
		oi, oj := groupKindOrder(res.Groups[i].Kind), groupKindOrder(res.Groups[j].Kind)
		if oi != oj {
			return oi < oj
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
						delKind := inf.DeleteKind
						if delKind == "" {
							delKind = "file"
						}
						delTarget := inf.DeleteTarget
						if delTarget == "" {
							delTarget = inf.Path
						}
						delFiles := inf.DeleteFileCount
						if delFiles <= 0 {
							delFiles = 1
						}
						delSize := inf.DeleteSizeBytes
						if delSize <= 0 {
							delSize = inf.SizeBytes
						}
						out = append(out, DriverCompareEntry{
							ID:              id,
							Scope:           "os",
							PackID:          pack.ID,
							PackTitle:       packTitle,
							PackSlug:        pack.Slug,
							IsCommon:        pack.IsCommon,
							EntryName:       entry.Name,
							INFPath:         inf.Path,
							INFSHA256:       inf.SHA256,
							ContentSHA256:   entry.ContentSHA256,
							Class:           inf.Class,
							Provider:        inf.Provider,
							ExtensionID:     inf.ExtensionID,
							Architecture:    inf.Architecture,
							DriverDate:      inf.DriverDate,
							DriverVersion:   inf.DriverVersion,
							FileModTime:     inf.ModTime,
							UploadedAt:      pack.CreatedAt,
							SizeBytes:       entry.SizeBytes,
							FolderFileCount: entry.FileCount,
							INFCount:        len(entry.INFs),
							INFNames:        infNames,
							DeleteKind:      delKind,
							DeleteTarget:    delTarget,
							DeleteFileCount: delFiles,
							DeleteSizeBytes: delSize,
							HardwareIDs:     inf.HardwareIDs,
							CanDelete:       isAdmin,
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
			winpeINFNames := make([]string, 0, len(pkg.Inventory.INFs))
			for _, x := range pkg.Inventory.INFs {
				winpeINFNames = append(winpeINFNames, path.Base(x.Path))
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
					ID:              "winpe:" + pkg.SHA256 + ":" + inf.Path,
					Scope:           "winpe",
					PackTitle:       pkgTitle,
					PkgSHA256:       pkg.SHA256,
					INFPath:         inf.Path,
					INFSHA256:       infSHA,
					ContentSHA256:   pkg.SHA256,
					Class:           inf.Class,
					Provider:        inf.Provider,
					ExtensionID:     inf.ExtensionID,
					Architecture:    inf.Architecture,
					DriverDate:      inf.DriverDate,
					DriverVersion:   inf.DriverVersion,
					FileModTime:     infMT,
					UploadedAt:      pkg.CreatedAt,
					SizeBytes:       pkg.TotalSize(),
					FolderFileCount: len(pkg.Inventory.Files),
					INFCount:        len(pkg.Inventory.INFs),
					INFNames:        winpeINFNames,
					DeleteKind:      "pkg",
					DeleteTarget:    pkgTitle,
					DeleteFileCount: len(pkg.Inventory.Files),
					DeleteSizeBytes: pkg.TotalSize(),
					HardwareIDs:     inf.HardwareIDs,
					CanDelete:       isAdmin && !inUse,
					InUse:           inUse,
					DeleteReason:    reason,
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
		Scope      string `json:"scope"`
		DeleteMode string `json:"delete_mode,omitempty"` // "folder" or "inf"
		PackID     int64  `json:"pack_id,omitempty"`
		EntryName  string `json:"entry_name,omitempty"`
		INFPath    string `json:"inf_path,omitempty"`
		PkgSHA256  string `json:"pkg_sha256,omitempty"`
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

	osFoldersByPack := map[int64][]string{}
	osINFsByPack := map[int64][]string{}
	seenOSFolder := map[string]bool{}
	seenOSINF := map[string]bool{}
	seenWinPE := map[string]bool{}
	var winpeSHAs []string
	for _, it := range req.Items {
		switch it.Scope {
		case "os":
			if it.PackID <= 0 {
				continue
			}
			infPath := strings.TrimSpace(it.INFPath)
			mode := strings.TrimSpace(it.DeleteMode)
			if mode == "inf" || (mode == "" && infPath != "") {
				if infPath == "" {
					continue
				}
				k := strconv.FormatInt(it.PackID, 10) + ":" + infPath
				if !seenOSINF[k] {
					seenOSINF[k] = true
					osINFsByPack[it.PackID] = append(osINFsByPack[it.PackID], infPath)
				}
				continue
			}
			name := strings.TrimSpace(it.EntryName)
			if name == "" {
				continue
			}
			k := strconv.FormatInt(it.PackID, 10) + ":" + name
			if !seenOSFolder[k] {
				seenOSFolder[k] = true
				osFoldersByPack[it.PackID] = append(osFoldersByPack[it.PackID], name)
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

	if len(osFoldersByPack) > 0 || len(osINFsByPack) > 0 {
		osStore := s.osDriverStore()
		api := s.osDriverAPI()
		if osStore == nil || api == nil {
			resp.Errors = append(resp.Errors, "Служба драйверов ОС недоступна")
		} else {
			policyChanged := false
			for packID, names := range osFoldersByPack {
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
				policyChanged = true
				_ = s.Store.Audit(r.Context(), info.User.ID, "os_drivers.delete_items", "ok", fmt.Sprintf("id=%d slug=%s deleted=%s inf=%d files=%d size=%d", pack.ID, pack.Slug, strings.Join(names, ","), scan.INFCount, scan.FileCount, scan.SizeBytes))
				resp.Deleted += len(names)
			}
			for packID, paths := range osINFsByPack {
				pack, err := osStore.OSDriverPack(r.Context(), packID)
				if err != nil {
					resp.Errors = append(resp.Errors, "Пакет драйверов ОС не найден")
					continue
				}
				delRes, err := api.DeleteOSDriverINFs(r.Context(), pack.Slug, paths)
				if err != nil {
					resp.Errors = append(resp.Errors, pack.Slug+": "+err.Error())
					continue
				}
				updated, uErr := osStore.UpdateOSDriverPackStats(r.Context(), pack.ID, delRes.Scan)
				if uErr == nil && len(updated.DisabledEntries) > 0 {
					if pruned, changed := pruneDisabledEntries(updated.DisabledEntries, delRes.Scan.DirNames); changed {
						_, _ = osStore.SetOSDriverPackDisabledEntries(r.Context(), pack.ID, pruned)
					}
				}
				policyChanged = true
				deletedList := delRes.Deleted
				if len(deletedList) == 0 {
					deletedList = paths
				}
				_ = s.Store.Audit(r.Context(), info.User.ID, "os_drivers.delete_infs", "ok", fmt.Sprintf("id=%d slug=%s deleted=%s inf=%d files=%d size=%d", pack.ID, pack.Slug, strings.Join(deletedList, ","), delRes.Scan.INFCount, delRes.Scan.FileCount, delRes.Scan.SizeBytes))
				resp.Deleted += len(deletedList)
			}
			if policyChanged {
				_ = s.SyncOSDriversPolicy(r.Context())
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
