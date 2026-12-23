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
	"sort"
	"strconv"
	"strings"
	"time"

	"omb/internal/boot"
)

//go:embed software.js
var softwareJS []byte

func (s *Server) softwareScript(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(softwareJS)
}

func (s *Server) softwareStore() SoftwarePackageStore {
	if s == nil || s.Store == nil {
		return nil
	}
	st, _ := s.Store.(SoftwarePackageStore)
	return st
}

func (s *Server) softwareAPI() SoftwareAPI {
	if s == nil {
		return nil
	}
	if s.Software != nil {
		return s.Software
	}
	if s.Agent != nil {
		return s.Agent
	}
	return nil
}

// SyncSoftwarePolicy pushes all software packages and per-installation resolved bindings to omb-boot.
func (s *Server) SyncSoftwarePolicy(ctx context.Context) error {
	if s == nil || s.Boot == nil {
		return nil
	}
	swStore := s.softwareStore()
	if swStore == nil {
		return nil
	}
	pkgs, err := swStore.ListSoftwarePackages(ctx)
	if err != nil {
		return err
	}
	bundles, err := swStore.ListSoftwareBundles(ctx)
	if err != nil {
		return err
	}
	allItems, err := swStore.ListAllInstallationSoftwareItems(ctx)
	if err != nil {
		return err
	}
	byID := make(map[int64]SoftwarePackage, len(pkgs))
	bundleByID := make(map[int64]SoftwareBundle, len(bundles))
	for _, b := range bundles {
		bundleByID[b.ID] = b
	}
	policy := boot.SoftwarePolicy{
		Packages:      make(map[string]boot.SoftwarePolicyPackage, len(pkgs)),
		Installations: make(map[int64][]string, len(allItems)),
	}
	for _, p := range pkgs {
		byID[p.ID] = p
		files := make([]boot.SoftwarePolicyFile, 0, len(p.Files))
		for _, f := range p.Files {
			files = append(files, boot.SoftwarePolicyFile{
				Path:   f.Path,
				Size:   f.Size,
				SHA256: f.SHA256,
			})
		}
		policy.Packages[p.Slug] = boot.SoftwarePolicyPackage{
			Slug:           p.Slug,
			Name:           p.Name,
			TargetOS:       p.TargetOS,
			ActionMode:     p.ActionMode,
			ExecContext:    p.ExecContext,
			FirstUserOnly:  p.FirstUserOnly,
			DestDirWindows: p.DestDirWindows,
			DestDirUbuntu:  p.DestDirUbuntu,
			InstallCommand: p.InstallCommand,
			SuccessCodes:   parseSuccessCodes(p.SuccessCodes),
			TimeoutSeconds: p.TimeoutSeconds,
			Files:          files,
		}
	}
	for instID, items := range allItems {
		pkgIDs := ResolveInstallationSoftwareItems(items, bundleByID, byID)
		var slugs []string
		for _, pid := range pkgIDs {
			if p, ok := byID[pid]; ok {
				slugs = append(slugs, p.Slug)
			}
		}
		if len(slugs) > 0 {
			policy.Installations[instID] = slugs
		}
	}
	return s.Boot.SetSoftwarePolicy(ctx, policy)
}

type softwareUsageRef struct {
	ID    int64
	Title string
}

type softwareRow struct {
	ID             int64
	Slug           string
	Name           string
	Description    string
	TargetOS       string
	OSLabel        string
	ActionMode     string
	ActionLabel    string
	ActionDetail   string
	ExecContext    string
	ContextLabel   string
	FirstUserOnly  bool
	FileCount      int
	TotalBytes     int64
	SizeLabel      string
	Usages         []softwareUsageRef
	BundleUsages   []softwareBundleRef
	CreatedBy      string
	CreatedAt      time.Time
	UpdatedBy      string
	UpdatedAt      *time.Time
	CanDelete      bool
}

type softwarePageData struct {
	Tab              string // "packages" | "bundles"
	Show             string
	Query            string
	CanEdit          bool
	CanDelete        bool
	HasDeletable     bool
	SMBShareHint     string
	TotalPackages    int
	TotalBundles     int
	TotalAll         int
	TotalWindows     int
	TotalUbuntu      int
	TotalAny         int
	Rows             []softwareRow
	BundleRows       []softwareBundleRow
	BundleEditorJSON string
	EditBundleID     int64
}

type softwareDetailPageData struct {
	Pkg           SoftwarePackage
	SizeLabel     string
	OSLabel       string
	ContextLabel  string
	ActionLabel   string
	Usages        []softwareUsageRef
	BundleUsages  []softwareBundleRef
	CanEdit       bool
	CanDelete     bool
	CanDeleteRole bool
	SMBShareHint  string
}

type softwareNewPageData struct {
	SMBShareHint string
}

func softwareOSLabel(targetOS string) string {
	switch targetOS {
	case SoftwareOSWindows:
		return "Windows"
	case SoftwareOSUbuntu:
		return "Ubuntu"
	default:
		return "Любая"
	}
}

func softwareActionLabel(mode string) string {
	switch mode {
	case boot.SoftwareActionCopy:
		return "Скопировать"
	case boot.SoftwareActionCopyInstall:
		return "Скопировать и установить"
	default:
		return "Установить"
	}
}

func softwareContextLabel(ctxMode string) string {
	if ctxMode == boot.SoftwareContextUser {
		return "При входе пользователя"
	}
	return "Система"
}

func softwareActionDetail(p SoftwarePackage) string {
	if p.ActionMode == boot.SoftwareActionCopy {
		if p.DestDirWindows != "" && p.DestDirUbuntu != "" {
			return p.DestDirWindows + " / " + p.DestDirUbuntu
		}
		if p.DestDirWindows != "" {
			return p.DestDirWindows
		}
		return p.DestDirUbuntu
	}
	return p.InstallCommand
}

func (s *Server) softwareSMBHint(ctx context.Context, reqHost, slug string) string {
	if s.Store == nil {
		return ""
	}
	cfg, err := s.Store.FileServerSettings(ctx)
	if err != nil || !cfg.SMBEnabled {
		return ""
	}
	host := strings.TrimSpace(reqHost)
	if idx := strings.LastIndex(host, ":"); idx > 0 && !strings.Contains(host[idx:], "]") {
		host = host[:idx]
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		host = "<server-ip>"
	}
	if slug != "" {
		return `\\` + host + `\software\` + slug
	}
	return `\\` + host + `\software`
}

func (s *Server) buildSoftwareUsages(ctx context.Context) map[int64][]softwareUsageRef {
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
			if it.Kind == InstallationSoftwareKindPackage && it.PackageID > 0 && !seen[it.PackageID] {
				seen[it.PackageID] = true
				out[it.PackageID] = append(out[it.PackageID], ref)
			}
		}
	}
	return out
}

func (s *Server) softwarePage(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	pd := pageData{
		Info:    info,
		Message: strings.TrimSpace(r.URL.Query().Get("msg")),
		Error:   strings.TrimSpace(r.URL.Query().Get("err")),
	}
	tab := strings.TrimSpace(r.URL.Query().Get("tab"))
	if tab != "bundles" {
		tab = "packages"
	}
	show := strings.TrimSpace(r.URL.Query().Get("show"))
	if show != "windows" && show != "ubuntu" && show != "any" {
		show = "all"
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	sortBy := strings.TrimSpace(r.URL.Query().Get("sort"))
	dir := strings.TrimSpace(r.URL.Query().Get("dir"))
	editBundleID, _ := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("edit")), 10, 64)
	pd.Query = q
	if tab == "bundles" {
		pd.Tab = "bundles"
	} else if show != "all" {
		pd.Tab = show
	}
	pd.Sort = sortBy
	pd.Dir = dir
	data := softwarePageData{
		Tab:          tab,
		Show:         show,
		Query:        q,
		CanEdit:      Allowed(info.User.Role, "menu"),
		CanDelete:    Allowed(info.User.Role, "delete"),
		SMBShareHint: s.softwareSMBHint(r.Context(), r.Host, ""),
		EditBundleID: editBundleID,
	}

	swStore := s.softwareStore()
	if swStore != nil {
		pkgs, err := swStore.ListSoftwarePackages(r.Context())
		bundles, bErr := swStore.ListSoftwareBundles(r.Context())
		if err != nil {
			pd.Error = "Не удалось загрузить список пакетов ПО."
		} else if bErr != nil {
			pd.Error = "Не удалось загрузить список наборов ПО."
		} else {
			data.TotalPackages = len(pkgs)
			data.TotalBundles = len(bundles)
			pkgByID := make(map[int64]SoftwarePackage, len(pkgs))
			for _, p := range pkgs {
				pkgByID[p.ID] = p
			}
			if tab == "bundles" {
				bundleUsages := s.buildSoftwareBundleUsages(r.Context())
				data.BundleEditorJSON = marshalBundleEditorCatalog(info.User.Language, pkgs, bundles)
				for _, b := range bundles {
					data.TotalAll++
					switch b.TargetOS {
					case SoftwareOSWindows:
						data.TotalWindows++
					case SoftwareOSUbuntu:
						data.TotalUbuntu++
					default:
						data.TotalAny++
					}
					if show != "all" && b.TargetOS != show {
						continue
					}
					var pkgNames []string
					var totalBytes int64
					for _, pid := range b.PackageIDs {
						if p, ok := pkgByID[pid]; ok {
							pkgNames = append(pkgNames, p.Name)
							totalBytes += p.TotalBytes
						}
					}
					if q != "" {
						fields := append([]string{b.Name, b.Description, b.CreatedBy, b.UpdatedBy}, pkgNames...)
						if !matchQueryTokens(q, fields...) {
							continue
						}
					}
					preview := ""
					if len(pkgNames) > 3 {
						preview = strings.Join(pkgNames[:3], ", ") + fmt.Sprintf(" +%d", len(pkgNames)-3)
					} else {
						preview = strings.Join(pkgNames, ", ")
					}
					u := bundleUsages[b.ID]
					rowCanDelete := data.CanDelete && len(u) == 0
					if rowCanDelete {
						data.HasDeletable = true
					}
					data.BundleRows = append(data.BundleRows, softwareBundleRow{
						ID:           b.ID,
						Name:         b.Name,
						Description:  b.Description,
						TargetOS:     b.TargetOS,
						OSLabel:      softwareOSLabel(b.TargetOS),
						PackageIDs:   b.PackageIDs,
						PackageCount: len(b.PackageIDs),
						TotalBytes:   totalBytes,
						SizeLabel:    humanSize(info.User.Language, totalBytes),
						PreviewNames: preview,
						Usages:       u,
						CreatedBy:    b.CreatedBy,
						CreatedAt:    b.CreatedAt,
						UpdatedBy:    b.UpdatedBy,
						UpdatedAt:    b.UpdatedAt,
						CanDelete:    rowCanDelete,
					})
				}
				if sortBy != "" {
					sortSoftwareBundleRows(data.BundleRows, sortBy, dir)
				}
			} else {
				usages := s.buildSoftwareUsages(r.Context())
				pkgBundles := buildPackageBundleUsages(bundles)
				for _, p := range pkgs {
					data.TotalAll++
					switch p.TargetOS {
					case SoftwareOSWindows:
						data.TotalWindows++
					case SoftwareOSUbuntu:
						data.TotalUbuntu++
					default:
						data.TotalAny++
					}
					if show != "all" && p.TargetOS != show {
						continue
					}
					if q != "" {
						if !matchQueryTokens(q, p.Name, p.Slug, p.Description, p.InstallCommand, p.DestDirWindows, p.DestDirUbuntu, p.CreatedBy, p.UpdatedBy) {
							continue
						}
					}
					u := usages[p.ID]
					bu := pkgBundles[p.ID]
					rowCanDelete := data.CanDelete && len(u) == 0 && len(bu) == 0
					if rowCanDelete {
						data.HasDeletable = true
					}
					data.Rows = append(data.Rows, softwareRow{
						ID:            p.ID,
						Slug:          p.Slug,
						Name:          p.Name,
						Description:   p.Description,
						TargetOS:      p.TargetOS,
						OSLabel:       softwareOSLabel(p.TargetOS),
						ActionMode:    p.ActionMode,
						ActionLabel:   softwareActionLabel(p.ActionMode),
						ActionDetail:  softwareActionDetail(p),
						ExecContext:   p.ExecContext,
						ContextLabel:  softwareContextLabel(p.ExecContext),
						FirstUserOnly: p.FirstUserOnly,
						FileCount:     p.FileCount,
						TotalBytes:    p.TotalBytes,
						SizeLabel:     humanSize(info.User.Language, p.TotalBytes),
						Usages:        u,
						BundleUsages:  bu,
						CreatedBy:     p.CreatedBy,
						CreatedAt:     p.CreatedAt,
						UpdatedBy:     p.UpdatedBy,
						UpdatedAt:     p.UpdatedAt,
						CanDelete:     rowCanDelete,
					})
				}
				if sortBy != "" {
					sortSoftwareRows(data.Rows, sortBy, dir)
				}
			}
		}
	}
	pd.Software = &data
	render(w, "software", pd)
}

func sortSoftwareRows(rows []softwareRow, sortBy, dir string) {
	desc := dir == "desc"
	updatedAtOf := func(r softwareRow) time.Time {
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
			if c := compareStrings(rows[i].Slug, rows[j].Slug, desc); c != 0 {
				return c < 0
			}
			return rows[i].ID < rows[j].ID
		})
	case "os":
		sort.SliceStable(rows, func(i, j int) bool {
			if c := compareStrings(rows[i].TargetOS, rows[j].TargetOS, desc); c != 0 {
				return c < 0
			}
			if c := compareStrings(rows[i].ExecContext, rows[j].ExecContext, desc); c != 0 {
				return c < 0
			}
			return rows[i].ID < rows[j].ID
		})
	case "action":
		sort.SliceStable(rows, func(i, j int) bool {
			if c := compareStrings(rows[i].ActionMode, rows[j].ActionMode, desc); c != 0 {
				return c < 0
			}
			if c := compareInts(rows[i].FileCount, rows[j].FileCount, desc); c != 0 {
				return c < 0
			}
			if c := compareInt64s(rows[i].TotalBytes, rows[j].TotalBytes, desc); c != 0 {
				return c < 0
			}
			return rows[i].ID < rows[j].ID
		})
	case "uses":
		sort.SliceStable(rows, func(i, j int) bool {
			if c := compareInts(len(rows[i].Usages)+len(rows[i].BundleUsages), len(rows[j].Usages)+len(rows[j].BundleUsages), desc); c != 0 {
				return c < 0
			}
			return rows[i].ID < rows[j].ID
		})
	case "created":
		sort.SliceStable(rows, func(i, j int) bool {
			if c := compareTimes(rows[i].CreatedAt, rows[j].CreatedAt, desc); c != 0 {
				return c < 0
			}
			if c := compareStrings(rows[i].CreatedBy, rows[j].CreatedBy, desc); c != 0 {
				return c < 0
			}
			return rows[i].ID < rows[j].ID
		})
	case "updated":
		sort.SliceStable(rows, func(i, j int) bool {
			if c := compareTimes(updatedAtOf(rows[i]), updatedAtOf(rows[j]), desc); c != 0 {
				return c < 0
			}
			if c := compareStrings(rows[i].UpdatedBy, rows[j].UpdatedBy, desc); c != 0 {
				return c < 0
			}
			return rows[i].ID < rows[j].ID
		})
	}
}

func (s *Server) softwareNewPage(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	pd := pageData{
		Info:    info,
		Message: strings.TrimSpace(r.URL.Query().Get("msg")),
		Error:   strings.TrimSpace(r.URL.Query().Get("err")),
		SoftwareNew: &softwareNewPageData{
			SMBShareHint: s.softwareSMBHint(r.Context(), r.Host, ""),
		},
	}
	render(w, "software_new", pd)
}

func (s *Server) softwareCreate(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	jsonMode := wantsJSON(r)
	fail := func(msg string, code int) {
		if jsonMode {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(code)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
			return
		}
		http.Redirect(w, r, "/software/new?err="+url.QueryEscape(msg), http.StatusSeeOther)
	}
	swStore := s.softwareStore()
	if swStore == nil {
		fail("software store unavailable", http.StatusServiceUnavailable)
		return
	}
	if err := r.ParseForm(); err != nil {
		fail("Некорректные данные формы.", http.StatusBadRequest)
		return
	}
	timeoutSec, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("timeout_seconds")))
	pkg := SoftwarePackage{
		Slug:           r.FormValue("slug"),
		Name:           r.FormValue("name"),
		Description:    r.FormValue("description"),
		TargetOS:       r.FormValue("target_os"),
		ActionMode:     r.FormValue("action_mode"),
		ExecContext:    r.FormValue("exec_context"),
		FirstUserOnly:  r.FormValue("first_user_only") == "1",
		DestDirWindows: r.FormValue("dest_dir_windows"),
		DestDirUbuntu:  r.FormValue("dest_dir_ubuntu"),
		InstallCommand: r.FormValue("install_command"),
		SuccessCodes:   r.FormValue("success_codes"),
		TimeoutSeconds: timeoutSec,
		CreatedBy:      info.User.Username,
	}
	created, err := swStore.CreateSoftwarePackage(r.Context(), pkg)
	if err != nil {
		fail(err.Error(), http.StatusBadRequest)
		return
	}
	if api := s.softwareAPI(); api != nil {
		if err := api.EnsureSoftwarePackageDir(r.Context(), created.Slug); err != nil {
			log.Printf("software ensure dir %s: %v", created.Slug, err)
		}
	}
	if err := s.SyncSoftwarePolicy(r.Context()); err != nil {
		log.Printf("sync software policy: %v", err)
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "software.create", "ok", fmt.Sprintf("slug=%s name=%s", created.Slug, created.Name))
	if jsonMode {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":       created.ID,
			"slug":     created.Slug,
			"redirect": fmt.Sprintf("/software/%d?msg=%s", created.ID, url.QueryEscape("Пакет создан и файлы загружены.")),
		})
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/software/%d?msg=%s", created.ID, url.QueryEscape("Пакет создан. Загрузите файлы через веб или SMB.")), http.StatusSeeOther)
}

func (s *Server) softwareSyncDisk(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	swStore := s.softwareStore()
	api := s.softwareAPI()
	if swStore == nil || api == nil {
		http.Redirect(w, r, "/software?err="+url.QueryEscape("Агент недоступен."), http.StatusSeeOther)
		return
	}
	scans, err := api.ScanAllSoftware(r.Context())
	if err != nil {
		http.Redirect(w, r, "/software?err="+url.QueryEscape("Не удалось просканировать каталог ПО: "+err.Error()), http.StatusSeeOther)
		return
	}
	existing, err := swStore.ListSoftwarePackages(r.Context())
	if err != nil {
		http.Redirect(w, r, "/software?err="+url.QueryEscape("Ошибка чтения БД."), http.StatusSeeOther)
		return
	}
	bySlug := make(map[string]SoftwarePackage, len(existing))
	for _, p := range existing {
		bySlug[p.Slug] = p
	}
	updated, discovered := 0, 0
	for _, sc := range scans {
		files := convertAgentSoftwareFiles(sc.Files)
		if cur, ok := bySlug[sc.Slug]; ok {
			if _, err := swStore.UpdateSoftwarePackageFiles(r.Context(), cur.ID, files, sc.TotalBytes, info.User.Username); err == nil {
				updated++
			}
		} else {
			_, err := swStore.CreateSoftwarePackage(r.Context(), SoftwarePackage{
				Slug:           sc.Slug,
				Name:           sc.Slug,
				TargetOS:       SoftwareOSWindows,
				ActionMode:     boot.SoftwareActionCopy,
				ExecContext:    boot.SoftwareContextSystem,
				DestDirWindows: `C:\Users\Public\Desktop\` + sc.Slug,
				Files:          files,
				TotalBytes:     sc.TotalBytes,
				CreatedBy:      info.User.Username,
			})
			if err == nil {
				discovered++
			}
		}
	}
	if err := s.SyncSoftwarePolicy(r.Context()); err != nil {
		log.Printf("sync software policy: %v", err)
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "software.sync", "ok", fmt.Sprintf("updated=%d discovered=%d", updated, discovered))
	msg := fmt.Sprintf("Синхронизация завершена: обновлено пакетов %d, найдено новых каталогов %d.", updated, discovered)
	ret := strings.TrimSpace(r.FormValue("return_to"))
	target := "/software"
	if strings.HasPrefix(ret, "/software") && !strings.HasPrefix(ret, "//") {
		if u, err := url.Parse(ret); err == nil && u.Scheme == "" && u.Host == "" {
			q := u.Query()
			q.Del("msg")
			q.Del("err")
			q.Set("msg", msg)
			u.RawQuery = q.Encode()
			target = u.String()
		}
	}
	if target == "/software" {
		target = "/software?msg=" + url.QueryEscape(msg)
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (s *Server) softwareDetailPage(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	swStore := s.softwareStore()
	if swStore == nil {
		http.NotFound(w, r)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	pkg, ok, err := swStore.GetSoftwarePackage(r.Context(), id)
	if err != nil || !ok {
		http.NotFound(w, r)
		return
	}
	usages := s.buildSoftwareUsages(r.Context())[pkg.ID]
	var bundleUsages []softwareBundleRef
	if bundles, err := swStore.ListSoftwareBundles(r.Context()); err == nil {
		bundleUsages = buildPackageBundleUsages(bundles)[pkg.ID]
	}
	canDelRole := Allowed(info.User.Role, "delete")
	canDel := canDelRole && len(usages) == 0 && len(bundleUsages) == 0
	pd := pageData{
		Info:    info,
		Message: strings.TrimSpace(r.URL.Query().Get("msg")),
		Error:   strings.TrimSpace(r.URL.Query().Get("err")),
		SoftwareDetail: &softwareDetailPageData{
			Pkg:           pkg,
			SizeLabel:     humanSize(info.User.Language, pkg.TotalBytes),
			OSLabel:       softwareOSLabel(pkg.TargetOS),
			ContextLabel:  softwareContextLabel(pkg.ExecContext),
			ActionLabel:   softwareActionLabel(pkg.ActionMode),
			Usages:        usages,
			BundleUsages:  bundleUsages,
			CanEdit:       Allowed(info.User.Role, "menu"),
			CanDelete:     canDel,
			CanDeleteRole: canDelRole,
			SMBShareHint:  s.softwareSMBHint(r.Context(), r.Host, pkg.Slug),
		},
	}
	render(w, "software_detail", pd)
}

func (s *Server) softwareUpdate(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	swStore := s.softwareStore()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if swStore == nil || err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	cur, ok, err := swStore.GetSoftwarePackage(r.Context(), id)
	if err != nil || !ok {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, fmt.Sprintf("/software/%d?err=%s", id, url.QueryEscape("Некорректные данные формы.")), http.StatusSeeOther)
		return
	}
	timeoutSec, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("timeout_seconds")))
	cur.Name = r.FormValue("name")
	cur.Description = r.FormValue("description")
	cur.TargetOS = r.FormValue("target_os")
	cur.ActionMode = r.FormValue("action_mode")
	cur.ExecContext = r.FormValue("exec_context")
	cur.FirstUserOnly = r.FormValue("first_user_only") == "1"
	cur.DestDirWindows = r.FormValue("dest_dir_windows")
	cur.DestDirUbuntu = r.FormValue("dest_dir_ubuntu")
	cur.InstallCommand = r.FormValue("install_command")
	cur.SuccessCodes = r.FormValue("success_codes")
	cur.TimeoutSeconds = timeoutSec
	cur.UpdatedBy = info.User.Username
	if bundles, berr := swStore.ListSoftwareBundles(r.Context()); berr == nil {
		cleanPreview, perr := normalizeSoftwarePackage(cur)
		if perr == nil {
			var conflicts []string
			for _, b := range bundles {
				for _, pid := range b.PackageIDs {
					if pid == cur.ID && !SoftwareBundleAllowsPackageOS(b.TargetOS, cleanPreview.TargetOS) {
						conflicts = append(conflicts, b.Name)
						break
					}
				}
			}
			if len(conflicts) > 0 {
				sort.Strings(conflicts)
				http.Redirect(w, r, fmt.Sprintf("/software/%d?err=%s", id, url.QueryEscape("Нельзя сменить ОС пакета: он входит в наборы с другой ОС ("+strings.Join(conflicts, ", ")+").")), http.StatusSeeOther)
				return
			}
		}
	}
	updated, err := swStore.UpdateSoftwarePackage(r.Context(), cur)
	if err != nil {
		http.Redirect(w, r, fmt.Sprintf("/software/%d?err=%s", id, url.QueryEscape(err.Error())), http.StatusSeeOther)
		return
	}
	if err := s.SyncSoftwarePolicy(r.Context()); err != nil {
		log.Printf("sync software policy: %v", err)
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "software.update", "ok", fmt.Sprintf("slug=%s name=%s", updated.Slug, updated.Name))
	http.Redirect(w, r, fmt.Sprintf("/software/%d?msg=%s", id, url.QueryEscape("Параметры пакета сохранены.")), http.StatusSeeOther)
}

func (s *Server) softwareUpload(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	jsonMode := wantsJSON(r)
	swStore := s.softwareStore()
	api := s.softwareAPI()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if swStore == nil || api == nil || err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	fail := func(msg string, code int) {
		if jsonMode {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(code)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/software/%d?err=%s", id, url.QueryEscape(msg)), http.StatusSeeOther)
	}
	pkg, ok, err := swStore.GetSoftwarePackage(r.Context(), id)
	if err != nil || !ok {
		http.NotFound(w, r)
		return
	}
	unpackZIP := r.URL.Query().Get("unpack_zip") == "1"
	scan, err := api.UploadSoftwareFiles(r.Context(), pkg.Slug, unpackZIP, r.Header.Get("Content-Type"), r.Body)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			fail(translate(normalizeLanguage(info.User.Language), softwareUploadTooLargeMsg), http.StatusRequestEntityTooLarge)
			return
		}
		fail("Ошибка загрузки файлов: "+err.Error(), http.StatusBadRequest)
		return
	}
	if _, err := swStore.UpdateSoftwarePackageFiles(r.Context(), pkg.ID, convertAgentSoftwareFiles(scan.Files), scan.TotalBytes, info.User.Username); err != nil {
		fail("Файлы загружены, но не удалось обновить БД.", http.StatusInternalServerError)
		return
	}
	if err := s.SyncSoftwarePolicy(r.Context()); err != nil {
		log.Printf("sync software policy: %v", err)
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "software.upload", "ok", fmt.Sprintf("slug=%s files=%d bytes=%d", pkg.Slug, scan.FileCount, scan.TotalBytes))
	if jsonMode {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":         true,
			"file_count": scan.FileCount,
			"redirect":   fmt.Sprintf("/software/%d?msg=%s", id, url.QueryEscape("Файлы загружены и проиндексированы.")),
		})
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/software/%d?msg=%s", id, url.QueryEscape("Файлы загружены и проиндексированы.")), http.StatusSeeOther)
}

func (s *Server) softwareRescanOne(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	swStore := s.softwareStore()
	api := s.softwareAPI()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if swStore == nil || api == nil || err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	pkg, ok, err := swStore.GetSoftwarePackage(r.Context(), id)
	if err != nil || !ok {
		http.NotFound(w, r)
		return
	}
	scan, err := api.ScanSoftwarePackage(r.Context(), pkg.Slug)
	if err != nil {
		http.Redirect(w, r, fmt.Sprintf("/software/%d?err=%s", id, url.QueryEscape(err.Error())), http.StatusSeeOther)
		return
	}
	_, _ = swStore.UpdateSoftwarePackageFiles(r.Context(), pkg.ID, convertAgentSoftwareFiles(scan.Files), scan.TotalBytes, info.User.Username)
	_ = s.SyncSoftwarePolicy(r.Context())
	_ = s.Store.Audit(r.Context(), info.User.ID, "software.rescan", "ok", fmt.Sprintf("slug=%s files=%d bytes=%d", pkg.Slug, len(scan.Files), scan.TotalBytes))
	http.Redirect(w, r, fmt.Sprintf("/software/%d?msg=%s", id, url.QueryEscape("Список файлов обновлён с диска.")), http.StatusSeeOther)
}

func (s *Server) softwareDeleteEntry(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	swStore := s.softwareStore()
	api := s.softwareAPI()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if swStore == nil || api == nil || err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	pkg, ok, err := swStore.GetSoftwarePackage(r.Context(), id)
	if err != nil || !ok {
		http.NotFound(w, r)
		return
	}
	rel := strings.TrimSpace(r.FormValue("path"))
	scan, err := api.DeleteSoftwareEntry(r.Context(), pkg.Slug, rel)
	if err != nil {
		http.Redirect(w, r, fmt.Sprintf("/software/%d?err=%s", id, url.QueryEscape(err.Error())), http.StatusSeeOther)
		return
	}
	_, _ = swStore.UpdateSoftwarePackageFiles(r.Context(), pkg.ID, convertAgentSoftwareFiles(scan.Files), scan.TotalBytes, info.User.Username)
	_ = s.SyncSoftwarePolicy(r.Context())
	_ = s.Store.Audit(r.Context(), info.User.ID, "software.file_delete", "ok", fmt.Sprintf("slug=%s path=%s", pkg.Slug, rel))
	http.Redirect(w, r, fmt.Sprintf("/software/%d?msg=%s", id, url.QueryEscape("Файл удалён.")), http.StatusSeeOther)
}

func (s *Server) softwareExport(w http.ResponseWriter, r *http.Request) {
	swStore := s.softwareStore()
	api := s.softwareAPI()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if swStore == nil || api == nil || err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	pkg, ok, err := swStore.GetSoftwarePackage(r.Context(), id)
	if err != nil || !ok {
		http.NotFound(w, r)
		return
	}
	rc, err := api.ExportSoftwarePackage(r.Context(), pkg.Slug)
	if err != nil {
		http.Error(w, "Не удалось выгрузить архив пакета.", http.StatusNotFound)
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.zip"`, pkg.Slug))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.Copy(w, rc)
}

func (s *Server) softwareDelete(w http.ResponseWriter, r *http.Request) {
	swStore := s.softwareStore()
	if swStore == nil {
		http.NotFound(w, r)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	pkg, ok, err := swStore.GetSoftwarePackage(r.Context(), id)
	if err != nil || !ok {
		http.NotFound(w, r)
		return
	}
	if len(s.buildSoftwareUsages(r.Context())[pkg.ID]) > 0 {
		http.Redirect(w, r, fmt.Sprintf("/software/%d?err=%s", id, url.QueryEscape("Пакет используется в загрузках. Сначала уберите его из загрузок.")), http.StatusSeeOther)
		return
	}
	if bundles, berr := swStore.ListSoftwareBundles(r.Context()); berr == nil && len(buildPackageBundleUsages(bundles)[pkg.ID]) > 0 {
		http.Redirect(w, r, fmt.Sprintf("/software/%d?err=%s", id, url.QueryEscape("Пакет входит в наборы ПО. Сначала уберите его из наборов.")), http.StatusSeeOther)
		return
	}
	if err := swStore.DeleteSoftwarePackage(r.Context(), pkg.ID); err != nil {
		http.Redirect(w, r, fmt.Sprintf("/software/%d?err=%s", id, url.QueryEscape(err.Error())), http.StatusSeeOther)
		return
	}
	if api := s.softwareAPI(); api != nil {
		_ = api.DeleteSoftwarePackage(r.Context(), pkg.Slug)
	}
	_ = s.SyncSoftwarePolicy(r.Context())
	info := requestInfo(r)
	_ = s.Store.Audit(r.Context(), info.User.ID, "software.delete", "ok", fmt.Sprintf("slug=%s name=%s", pkg.Slug, pkg.Name))
	http.Redirect(w, r, "/software?msg="+url.QueryEscape("Пакет удалён."), http.StatusSeeOther)
}

func (s *Server) softwareDeleteBatch(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	swStore := s.softwareStore()
	if swStore == nil {
		http.NotFound(w, r)
		return
	}
	_ = r.ParseForm()
	usages := s.buildSoftwareUsages(r.Context())
	var pkgBundles map[int64][]softwareBundleRef
	if bundles, berr := swStore.ListSoftwareBundles(r.Context()); berr == nil {
		pkgBundles = buildPackageBundleUsages(bundles)
	}
	deleted, skipped := 0, 0
	for _, rawID := range r.Form["id"] {
		id, err := strconv.ParseInt(strings.TrimSpace(rawID), 10, 64)
		if err != nil || id <= 0 {
			continue
		}
		if len(usages[id]) > 0 || len(pkgBundles[id]) > 0 {
			skipped++
			continue
		}
		pkg, ok, err := swStore.GetSoftwarePackage(r.Context(), id)
		if err != nil || !ok {
			continue
		}
		if err := swStore.DeleteSoftwarePackage(r.Context(), id); err == nil {
			if api := s.softwareAPI(); api != nil {
				_ = api.DeleteSoftwarePackage(r.Context(), pkg.Slug)
			}
			_ = s.Store.Audit(r.Context(), info.User.ID, "software.delete", "ok", fmt.Sprintf("slug=%s name=%s", pkg.Slug, pkg.Name))
			deleted++
		}
	}
	_ = s.SyncSoftwarePolicy(r.Context())
	msg := fmt.Sprintf("Удалено пакетов: %d.", deleted)
	if skipped > 0 {
		msg += fmt.Sprintf(" Пропущено используемых: %d.", skipped)
	}
	ret := strings.TrimSpace(r.FormValue("return_to"))
	target := "/software"
	if strings.HasPrefix(ret, "/software") && !strings.HasPrefix(ret, "//") {
		if u, err := url.Parse(ret); err == nil && u.Scheme == "" && u.Host == "" {
			q := u.Query()
			q.Del("msg")
			q.Del("err")
			q.Set("msg", msg)
			u.RawQuery = q.Encode()
			target = u.String()
		}
	}
	if target == "/software" {
		target = "/software?msg=" + url.QueryEscape(msg)
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}
