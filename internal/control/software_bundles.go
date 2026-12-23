package control

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

type softwareBundleRef struct {
	ID   int64
	Name string
}

type softwareBundleRow struct {
	ID           int64
	Name         string
	Description  string
	TargetOS     string
	OSLabel      string
	PackageIDs   []int64
	PackageCount int
	TotalBytes   int64
	SizeLabel    string
	PreviewNames string
	Usages       []softwareUsageRef
	CreatedBy    string
	CreatedAt    time.Time
	UpdatedBy    string
	UpdatedAt    *time.Time
	CanDelete    bool
}

type softwareBundleEditorPkgJSON struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Slug        string `json:"slug"`
	TargetOS    string `json:"target_os"`
	ExecContext string `json:"exec_context"`
	TotalBytes  int64  `json:"total_bytes"`
	SizeLabel   string `json:"size_label"`
}

type softwareBundleEditorItemJSON struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	TargetOS    string  `json:"target_os"`
	PackageIDs  []int64 `json:"package_ids"`
}

type softwareBundleEditorCatalogJSON struct {
	Packages []softwareBundleEditorPkgJSON  `json:"packages"`
	Bundles  []softwareBundleEditorItemJSON `json:"bundles"`
}

func (s *Server) buildSoftwareBundleUsages(ctx context.Context) map[int64][]softwareUsageRef {
	out := make(map[int64][]softwareUsageRef)
	swStore := s.softwareStore()
	if swStore == nil || s.Store == nil {
		return out
	}
	allItems, err := swStore.ListAllInstallationSoftwareItems(ctx)
	if err != nil || len(allItems) == 0 {
		return out
	}
	installations, err := s.Store.Installations(ctx)
	if err != nil {
		return out
	}
	instTitle := make(map[int64]string, len(installations))
	for _, inst := range installations {
		instTitle[inst.ID] = inst.Title
	}
	for instID, items := range allItems {
		title := instTitle[instID]
		if title == "" {
			continue
		}
		ref := softwareUsageRef{ID: instID, Title: title}
		seen := make(map[int64]bool)
		for _, it := range items {
			if it.Kind == InstallationSoftwareKindBundle && it.BundleID > 0 && !seen[it.BundleID] {
				seen[it.BundleID] = true
				out[it.BundleID] = append(out[it.BundleID], ref)
			}
		}
	}
	for bid := range out {
		sort.SliceStable(out[bid], func(i, j int) bool {
			return strings.ToLower(out[bid][i].Title) < strings.ToLower(out[bid][j].Title)
		})
	}
	return out
}

func buildPackageBundleUsages(bundles []SoftwareBundle) map[int64][]softwareBundleRef {
	out := make(map[int64][]softwareBundleRef)
	for _, b := range bundles {
		ref := softwareBundleRef{ID: b.ID, Name: b.Name}
		for _, pid := range b.PackageIDs {
			out[pid] = append(out[pid], ref)
		}
	}
	return out
}

func sortSoftwareBundleRows(rows []softwareBundleRow, sortBy, dir string) {
	desc := dir == "desc"
	updatedAtOf := func(r softwareBundleRow) time.Time {
		if r.UpdatedAt != nil {
			return *r.UpdatedAt
		}
		return time.Time{}
	}
	switch sortBy {
	case "name":
		sort.SliceStable(rows, func(i, j int) bool {
			if c := compareStrings(rows[i].Name, rows[j].Name, desc); c != 0 {
				return c < 0
			}
			return rows[i].ID < rows[j].ID
		})
	case "os":
		sort.SliceStable(rows, func(i, j int) bool {
			if c := compareStrings(rows[i].TargetOS, rows[j].TargetOS, desc); c != 0 {
				return c < 0
			}
			return rows[i].ID < rows[j].ID
		})
	case "count":
		sort.SliceStable(rows, func(i, j int) bool {
			if c := compareInts(rows[i].PackageCount, rows[j].PackageCount, desc); c != 0 {
				return c < 0
			}
			if c := compareInt64s(rows[i].TotalBytes, rows[j].TotalBytes, desc); c != 0 {
				return c < 0
			}
			return rows[i].ID < rows[j].ID
		})
	case "uses":
		sort.SliceStable(rows, func(i, j int) bool {
			if c := compareInts(len(rows[i].Usages), len(rows[j].Usages), desc); c != 0 {
				return c < 0
			}
			return rows[i].ID < rows[j].ID
		})
	case "created":
		sort.SliceStable(rows, func(i, j int) bool {
			if c := compareTimes(rows[i].CreatedAt, rows[j].CreatedAt, desc); c != 0 {
				return c < 0
			}
			return rows[i].ID < rows[j].ID
		})
	case "updated":
		sort.SliceStable(rows, func(i, j int) bool {
			if c := compareTimes(updatedAtOf(rows[i]), updatedAtOf(rows[j]), desc); c != 0 {
				return c < 0
			}
			return rows[i].ID < rows[j].ID
		})
	}
}

func parseBundlePackageIDs(values []string) []int64 {
	var out []int64
	seen := make(map[int64]bool, len(values))
	for _, raw := range values {
		id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if err != nil || id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func validateBundlePackages(bundleOS string, pkgIDs []int64, allPkgs []SoftwarePackage) error {
	byID := make(map[int64]SoftwarePackage, len(allPkgs))
	for _, p := range allPkgs {
		byID[p.ID] = p
	}
	for _, pid := range pkgIDs {
		p, ok := byID[pid]
		if !ok {
			return fmt.Errorf("пакет ПО #%d не найден", pid)
		}
		if !SoftwareBundleAllowsPackageOS(bundleOS, p.TargetOS) {
			return fmt.Errorf("пакет «%s» (%s) несовместим с ОС набора (%s)", p.Name, softwareOSLabel(p.TargetOS), softwareOSLabel(bundleOS))
		}
	}
	return nil
}

func (s *Server) validateBundleOSAgainstInstallations(ctx context.Context, bundleID int64, targetOS string) error {
	if targetOS == SoftwareOSAny || s.Store == nil {
		return nil
	}
	swStore := s.softwareStore()
	if swStore == nil {
		return nil
	}
	allItems, err := swStore.ListAllInstallationSoftwareItems(ctx)
	if err != nil {
		return nil
	}
	var instIDs []int64
	for instID, items := range allItems {
		for _, it := range items {
			if it.Kind == InstallationSoftwareKindBundle && it.BundleID == bundleID {
				instIDs = append(instIDs, instID)
				break
			}
		}
	}
	if len(instIDs) == 0 {
		return nil
	}
	insts, err := s.Store.Installations(ctx)
	if err != nil {
		return nil
	}
	profiles, err := s.Store.BootProfiles(ctx)
	if err != nil {
		return nil
	}
	profByID := make(map[int64]BootProfile, len(profiles))
	for _, p := range profiles {
		profByID[p.ID] = p
	}
	instSet := make(map[int64]bool, len(instIDs))
	for _, id := range instIDs {
		instSet[id] = true
	}
	var conflicts []string
	for _, inst := range insts {
		if !instSet[inst.ID] {
			continue
		}
		prof, ok := profByID[inst.BootProfileID]
		if !ok {
			continue
		}
		instOS := installationSoftwareOS(prof.Kind)
		if instOS != "" && instOS != targetOS {
			conflicts = append(conflicts, inst.Title)
		}
	}
	if len(conflicts) > 0 {
		sort.Strings(conflicts)
		return fmt.Errorf("нельзя сменить ОС набора: он привязан к несовместимым загрузкам (%s)", strings.Join(conflicts, ", "))
	}
	return nil
}

func installationSoftwareOS(profileKind string) string {
	switch profileKind {
	case BootProfileWindowsISO, BootProfileWindowsWIM:
		return SoftwareOSWindows
	case BootProfileUbuntuISO, BootProfileLinuxISO:
		return SoftwareOSUbuntu
	default:
		return ""
	}
}

func (s *Server) softwareBundleCreate(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	swStore := s.softwareStore()
	if swStore == nil {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, "/software?tab=bundles&err="+url.QueryEscape("Некорректные данные формы."), http.StatusSeeOther)
		return
	}
	b := SoftwareBundle{
		Name:        r.FormValue("name"),
		Description: r.FormValue("description"),
		TargetOS:    r.FormValue("target_os"),
		PackageIDs:  parseBundlePackageIDs(r.Form["package_id"]),
		CreatedBy:   info.User.Username,
	}
	clean, err := normalizeSoftwareBundle(b)
	if err != nil {
		http.Redirect(w, r, "/software?tab=bundles&err="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	pkgs, err := swStore.ListSoftwarePackages(r.Context())
	if err != nil {
		http.Redirect(w, r, "/software?tab=bundles&err="+url.QueryEscape("Не удалось проверить список пакетов ПО."), http.StatusSeeOther)
		return
	}
	if err := validateBundlePackages(clean.TargetOS, clean.PackageIDs, pkgs); err != nil {
		http.Redirect(w, r, "/software?tab=bundles&err="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	created, err := swStore.CreateSoftwareBundle(r.Context(), clean)
	if err != nil {
		msg := err.Error()
		if strings.Contains(strings.ToLower(msg), "unique") || strings.Contains(strings.ToLower(msg), "duplicate") {
			msg = "Набор ПО с таким названием уже существует."
		}
		http.Redirect(w, r, "/software?tab=bundles&err="+url.QueryEscape(msg), http.StatusSeeOther)
		return
	}
	if err := s.SyncSoftwarePolicy(r.Context()); err != nil {
		log.Printf("sync software policy: %v", err)
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "software_bundle.create", "ok", fmt.Sprintf("id=%d name=%s packages=%d", created.ID, created.Name, len(created.PackageIDs)))
	http.Redirect(w, r, "/software?tab=bundles&msg="+url.QueryEscape("Набор ПО создан."), http.StatusSeeOther)
}

func (s *Server) softwareBundleUpdate(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	swStore := s.softwareStore()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if swStore == nil || err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	cur, ok, err := swStore.GetSoftwareBundle(r.Context(), id)
	if err != nil || !ok {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, "/software?tab=bundles&err="+url.QueryEscape("Некорректные данные формы."), http.StatusSeeOther)
		return
	}
	cur.Name = r.FormValue("name")
	cur.Description = r.FormValue("description")
	cur.TargetOS = r.FormValue("target_os")
	cur.PackageIDs = parseBundlePackageIDs(r.Form["package_id"])
	cur.UpdatedBy = info.User.Username

	clean, err := normalizeSoftwareBundle(cur)
	if err != nil {
		http.Redirect(w, r, "/software?tab=bundles&err="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	pkgs, err := swStore.ListSoftwarePackages(r.Context())
	if err != nil {
		http.Redirect(w, r, "/software?tab=bundles&err="+url.QueryEscape("Не удалось проверить список пакетов ПО."), http.StatusSeeOther)
		return
	}
	if err := validateBundlePackages(clean.TargetOS, clean.PackageIDs, pkgs); err != nil {
		http.Redirect(w, r, "/software?tab=bundles&err="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	if err := s.validateBundleOSAgainstInstallations(r.Context(), id, clean.TargetOS); err != nil {
		http.Redirect(w, r, "/software?tab=bundles&err="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	clean.ID = id
	updated, err := swStore.UpdateSoftwareBundle(r.Context(), clean)
	if err != nil {
		msg := err.Error()
		if strings.Contains(strings.ToLower(msg), "unique") || strings.Contains(strings.ToLower(msg), "duplicate") {
			msg = "Набор ПО с таким названием уже существует."
		}
		http.Redirect(w, r, "/software?tab=bundles&err="+url.QueryEscape(msg), http.StatusSeeOther)
		return
	}
	if err := s.SyncSoftwarePolicy(r.Context()); err != nil {
		log.Printf("sync software policy: %v", err)
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "software_bundle.update", "ok", fmt.Sprintf("id=%d name=%s packages=%d", updated.ID, updated.Name, len(updated.PackageIDs)))
	http.Redirect(w, r, "/software?tab=bundles&msg="+url.QueryEscape("Набор ПО сохранён."), http.StatusSeeOther)
}

func (s *Server) softwareBundleDelete(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	swStore := s.softwareStore()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if swStore == nil || err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	b, ok, err := swStore.GetSoftwareBundle(r.Context(), id)
	if err != nil || !ok {
		http.NotFound(w, r)
		return
	}
	if len(s.buildSoftwareBundleUsages(r.Context())[b.ID]) > 0 {
		http.Redirect(w, r, "/software?tab=bundles&err="+url.QueryEscape("Набор ПО используется в загрузках. Сначала уберите его из загрузок."), http.StatusSeeOther)
		return
	}
	if err := swStore.DeleteSoftwareBundle(r.Context(), b.ID); err != nil {
		http.Redirect(w, r, "/software?tab=bundles&err="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	_ = s.SyncSoftwarePolicy(r.Context())
	_ = s.Store.Audit(r.Context(), info.User.ID, "software_bundle.delete", "ok", fmt.Sprintf("id=%d name=%s", b.ID, b.Name))
	http.Redirect(w, r, "/software?tab=bundles&msg="+url.QueryEscape("Набор ПО удалён."), http.StatusSeeOther)
}

func (s *Server) softwareBundleDeleteBatch(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	swStore := s.softwareStore()
	if swStore == nil {
		http.NotFound(w, r)
		return
	}
	_ = r.ParseForm()
	usages := s.buildSoftwareBundleUsages(r.Context())
	deleted, skipped := 0, 0
	for _, rawID := range r.Form["id"] {
		id, err := strconv.ParseInt(strings.TrimSpace(rawID), 10, 64)
		if err != nil || id <= 0 {
			continue
		}
		if len(usages[id]) > 0 {
			skipped++
			continue
		}
		b, ok, err := swStore.GetSoftwareBundle(r.Context(), id)
		if err != nil || !ok {
			continue
		}
		if err := swStore.DeleteSoftwareBundle(r.Context(), id); err == nil {
			_ = s.Store.Audit(r.Context(), info.User.ID, "software_bundle.delete", "ok", fmt.Sprintf("id=%d name=%s", b.ID, b.Name))
			deleted++
		}
	}
	_ = s.SyncSoftwarePolicy(r.Context())
	msg := fmt.Sprintf("Удалено наборов ПО: %d.", deleted)
	if skipped > 0 {
		msg += fmt.Sprintf(" Пропущено используемых: %d.", skipped)
	}
	http.Redirect(w, r, "/software?tab=bundles&msg="+url.QueryEscape(msg), http.StatusSeeOther)
}

func marshalBundleEditorCatalog(lang string, pkgs []SoftwarePackage, bundles []SoftwareBundle) string {
	payload := softwareBundleEditorCatalogJSON{
		Packages: make([]softwareBundleEditorPkgJSON, 0, len(pkgs)),
		Bundles:  make([]softwareBundleEditorItemJSON, 0, len(bundles)),
	}
	for _, p := range pkgs {
		payload.Packages = append(payload.Packages, softwareBundleEditorPkgJSON{
			ID:          p.ID,
			Name:        p.Name,
			Slug:        p.Slug,
			TargetOS:    p.TargetOS,
			ExecContext: p.ExecContext,
			TotalBytes:  p.TotalBytes,
			SizeLabel:   humanSize(lang, p.TotalBytes),
		})
	}
	for _, b := range bundles {
		ids := b.PackageIDs
		if ids == nil {
			ids = []int64{}
		}
		payload.Bundles = append(payload.Bundles, softwareBundleEditorItemJSON{
			ID:          b.ID,
			Name:        b.Name,
			Description: b.Description,
			TargetOS:    b.TargetOS,
			PackageIDs:  ids,
		})
	}
	raw, _ := json.Marshal(payload)
	return string(raw)
}
