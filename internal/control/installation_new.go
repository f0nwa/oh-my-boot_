package control

import (
	"context"
	_ "embed"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"omb/internal/agent"
	"omb/internal/images"
)

//go:embed installation_form.js
var installationFormJS []byte

//go:embed iso_check.js
var isoCheckJS []byte

func isoCheckScript(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(isoCheckJS)
}

func installationFormScript(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(installationFormJS)
}

type infChoice struct{ Value, Label, File, Class string }

type installationEditorActions struct {
	ID                int64
	Title             string
	InDraft, InActive bool
}

type installationDuplicateSource struct {
	ID               int64
	Title            string
	BootProfileValue string
}

func (a installationEditorActions) InMenu() bool { return a.InDraft || a.InActive }

// composeDuplicateTitle appends " (copy)" to an installation title while keeping
// it within the 80-character iPXE menu title limit.
func composeDuplicateTitle(title string) string {
	const suffix = " (copy)"
	const maxLen = 80
	title = strings.TrimSpace(title)
	if title == "" {
		return ""
	}
	runes := []rune(title)
	limit := maxLen - len([]rune(suffix))
	if len(runes) > limit {
		title = strings.TrimSpace(string(runes[:limit]))
	}
	return title + suffix
}

// packageChoice is a driver package offered on the installation form.
// Label holds its x64 INF base names as a fallback when Title is empty.
type packageChoice struct {
	SHA256      string
	Title       string
	Description string
	Label       string
	INFs        []infChoice
}

func packageChoices(packages []DriverPackage) []packageChoice {
	var out []packageChoice
	for _, pkg := range packages {
		choice := packageChoice{
			SHA256:      pkg.SHA256,
			Title:       pkg.Title,
			Description: pkg.Description,
		}
		var names []string
		for _, inf := range pkg.Inventory.INFs {
			if inf.Architecture != "amd64" {
				continue
			}
			name := strings.TrimSuffix(strings.TrimSuffix(path.Base(inf.Path), ".inf"), ".INF")
			names = append(names, name)
			label := inf.Path
			if inf.Class != "" {
				label += " · " + inf.Class
			}
			choice.INFs = append(choice.INFs, infChoice{Value: pkg.SHA256 + ":" + inf.Path, Label: label, File: inf.Path, Class: inf.Class})
		}
		if len(choice.INFs) == 0 {
			continue
		}
		choice.Label = strings.Join(names, ", ")
		out = append(out, choice)
	}
	return out
}

type bootProfileChoice struct {
	BootProfile
	State, Error, Path string
	Value, StorageName string
	DefaultTitle       string
	InstallFile        string
	InspectStorageID   int64
	WIMInfo            agent.WindowsWIMInfo
}

type bootWIMOption struct {
	ID               int64                `json:"id"`
	SourceKind       string               `json:"source_kind"`
	WindowsProfileID int64                `json:"windows_profile_id"`
	Title            string               `json:"title"`
	Path             string               `json:"path"`
	StorageName      string               `json:"storage_name"`
	Size             int64                `json:"size"`
	SizeText         string               `json:"size_text"`
	HasSetupExe      bool                 `json:"has_setup_exe"`
	Arch             string               `json:"arch"`
	Build            int                  `json:"build"`
	VersionSummary   string               `json:"version_summary"`
	WIMInfo          agent.WindowsWIMInfo `json:"wim_info"`
}

type installWIMOption struct {
	ID              int64                `json:"id"`
	BootProfileID   int64                `json:"boot_profile_id"`
	Title           string               `json:"title"`
	InstallFile     string               `json:"install_file"`
	Path            string               `json:"path"`
	StorageName     string               `json:"storage_name"`
	Size            int64                `json:"size"`
	SizeText        string               `json:"size_text"`
	Arch            string               `json:"arch"`
	Build           int                  `json:"build"`
	VersionSummary  string               `json:"version_summary"`
	EditionsSummary string               `json:"editions_summary"`
	EditionCount    int                  `json:"edition_count"`
	WIMInfo         agent.WindowsWIMInfo `json:"wim_info"`
}

func filterISOBootChoices(choices []bootProfileChoice) []bootProfileChoice {
	out := make([]bootProfileChoice, 0, len(choices))
	for _, c := range choices {
		if c.Kind != BootProfileWindowsWIM && c.Kind != BootProfileCustomWinPEWIM {
			out = append(out, c)
		}
	}
	return out
}

func isoChoiceCategory(c bootProfileChoice) string {
	switch c.Kind {
	case BootProfileWindowsISO:
		return "windows"
	case BootProfileUbuntuISO, BootProfileUbuntuBuiltin:
		return "linux"
	case BootProfileLinuxISO:
		if strings.HasPrefix(c.LinuxFamily, "live_") {
			return "tools"
		}
		return "linux"
	default:
		return "tools"
	}
}

func isoChoiceTypeLabel(c bootProfileChoice) string {
	switch c.Kind {
	case BootProfileWindowsISO:
		return "Windows"
	case BootProfileUbuntuISO, BootProfileUbuntuBuiltin:
		return "Ubuntu"
	case BootProfileCustomWinPEISO:
		return "WinPE · как есть"
	case BootProfileWinPEISO:
		return "WinPE"
	case BootProfileMemtestISO:
		return "Memtest86+"
	case BootProfileLinuxISO:
		switch c.LinuxFamily {
		case "live_sysrescue":
			return "SystemRescue · Live"
		case "live_clonezilla":
			return "Clonezilla · Live"
		case "live_gparted":
			return "GParted · Live"
		case "live_debian":
			return "Debian · Live"
		case "rhel_anaconda":
			switch c.LinuxDistro {
			case "redos":
				return "РЕД ОС · Anaconda"
			case "rocky":
				return "Rocky Linux · Anaconda"
			case "almalinux":
				return "AlmaLinux · Anaconda"
			case "fedora":
				return "Fedora · Anaconda"
			case "centos":
				return "CentOS Stream · Anaconda"
			default:
				return "RHEL · Anaconda"
			}
		case "astra_installer":
			return "Astra Linux · Preseed"
		case "alt_propagator":
			return "ALT Linux · Alterator"
		default:
			return "Debian · netboot"
		}
	default:
		if c.State == "unverified" {
			return "Не проверено"
		}
		if c.State == "unsupported" {
			return "Не поддерживается"
		}
		return "ISO"
	}
}

func filterWIMBootChoices(choices []bootProfileChoice) []bootProfileChoice {
	out := make([]bootProfileChoice, 0, len(choices))
	for _, c := range choices {
		if c.Kind == BootProfileWindowsWIM {
			out = append(out, c)
		}
	}
	return out
}

func filterCustomWinPEBootChoices(choices []bootProfileChoice) []bootProfileChoice {
	out := make([]bootProfileChoice, 0, len(choices))
	for _, c := range choices {
		if c.Kind == BootProfileCustomWinPEWIM {
			out = append(out, c)
		}
	}
	return out
}

func findSelectedBootWIMOption(opts []bootWIMOption, form url.Values) *bootWIMOption {
	if form == nil {
		return nil
	}
	id, err := strconv.ParseInt(strings.TrimSpace(form.Get("boot_image_id")), 10, 64)
	if err != nil || id <= 0 {
		return nil
	}
	for i := range opts {
		if opts[i].ID == id {
			return &opts[i]
		}
	}
	return nil
}

func findSelectedInstallWIMOption(opts []installWIMOption, form url.Values) *installWIMOption {
	if form == nil {
		return nil
	}
	id, err := strconv.ParseInt(strings.TrimSpace(form.Get("install_image_id")), 10, 64)
	if err != nil || id <= 0 {
		return nil
	}
	for i := range opts {
		if opts[i].ID == id {
			return &opts[i]
		}
	}
	return nil
}

func wimArchAndBuild(info agent.WindowsWIMInfo) (string, int) {
	if !info.Known || len(info.Images) == 0 {
		return "", 0
	}
	chosen := info.Images[0]
	for _, img := range info.Images {
		if img.Build > chosen.Build {
			chosen = img
		}
	}
	return wimArchDisplay(chosen.Architecture), chosen.Build
}

func buildBootWIMOption(lang string, img WindowsBootImage, profilesByID map[int64]WindowsProfile, storagesByID map[int64]images.Storage, names map[string]string) bootWIMOption {
	opt := bootWIMOption{
		ID:               img.ID,
		SourceKind:       img.SourceKind,
		WindowsProfileID: img.WindowsProfileID,
		Title:            strings.TrimSpace(img.Title),
		Path:             img.Path,
		Size:             img.Size,
		HasSetupExe:      img.HasSetupExe,
		WIMInfo:          img.WIMInfo,
	}
	if img.SourceKind == WIMSourceKindISO {
		if p, ok := profilesByID[img.WindowsProfileID]; ok {
			opt.Path = p.Path
			if !opt.WIMInfo.Known && p.WIMInfo.Known {
				opt.WIMInfo = p.WIMInfo
			}
			if st, ok := storagesByID[p.StorageID]; ok {
				opt.StorageName = st.Name
			}
			if name := strings.TrimSpace(names[imageAuthorKey(p.StorageID, p.Path)]); name != "" {
				opt.Title = name
			} else if p.Path != "" {
				opt.Title = path.Base(p.Path)
			}
		}
	} else {
		if st, ok := storagesByID[img.StorageID]; ok {
			opt.StorageName = st.Name
		}
		if opt.Title == "" && img.Path != "" {
			opt.Title = path.Base(img.Path)
		}
	}
	if opt.Size > 0 {
		opt.SizeText = humanSize(lang, opt.Size)
	}
	opt.Arch, opt.Build = wimArchAndBuild(opt.WIMInfo)
	opt.VersionSummary = wimVersionSummary(opt.WIMInfo)
	return opt
}

func buildInstallWIMOption(lang string, img WindowsInstallImage, bpID int64, storagesByID map[int64]images.Storage) installWIMOption {
	opt := installWIMOption{
		ID:              img.ID,
		BootProfileID:   bpID,
		Title:           strings.TrimSpace(img.Title),
		InstallFile:     img.InstallFile,
		Path:            img.Path,
		Size:            img.Size,
		WIMInfo:         img.WIMInfo,
		EditionCount:    len(img.WIMInfo.Images),
		EditionsSummary: wimEditionsSummary(img.WIMInfo),
	}
	if opt.Title == "" && img.Path != "" {
		opt.Title = path.Base(img.Path)
	}
	if opt.InstallFile == "" {
		opt.InstallFile = "install.wim"
	}
	if st, ok := storagesByID[img.StorageID]; ok {
		opt.StorageName = st.Name
	}
	if opt.Size > 0 {
		opt.SizeText = humanSize(lang, opt.Size)
	}
	opt.Arch, opt.Build = wimArchAndBuild(opt.WIMInfo)
	opt.VersionSummary = wimVersionSummary(opt.WIMInfo)
	return opt
}

// bootProfileChoices checks the shared Ubuntu resources once per request.
func (s *Server) bootProfileChoices(ctx context.Context, shared []BootProfile, windows []WindowsProfile) []bootProfileChoice {
	var ubuntuProblem error
	ubuntuChecked := false
	var installByID map[int64]WindowsInstallImage
	var bootByID map[int64]WindowsBootImage
	if wimStore, ok := s.windowsWIMStore(); ok {
		if list, err := wimStore.ListWindowsInstallImages(ctx); err == nil {
			installByID = make(map[int64]WindowsInstallImage, len(list))
			for _, img := range list {
				installByID[img.ID] = img
			}
		}
		if list, err := wimStore.ListWindowsBootImages(ctx); err == nil {
			bootByID = make(map[int64]WindowsBootImage, len(list))
			for _, img := range list {
				bootByID[img.ID] = img
			}
		}
	}
	choices := make([]bootProfileChoice, 0, len(shared))
	for _, profile := range shared {
		choice := bootProfileChoice{BootProfile: profile, State: "unavailable", Error: "Профиль загрузки недоступен"}
		switch profile.Kind {
		case BootProfileMemtestISO:
			choice.Path = profile.MemtestPath
			if profile.MemtestSourceID > 0 && profile.MemtestStorageID > 0 && profile.MemtestPath != "" && ubuntuSourceDigest.MatchString(profile.MemtestSHA256) {
				if profile.MemtestState == "ready" {
					choice.State, choice.Error = "ready", ""
				} else {
					choice.Error = "Образ Memtest86+ недоступен"
				}
			}
		case BootProfileLinuxISO:
			if !IsLinuxBootableFamily(profile.LinuxFamily) {
				continue
			}
			choice.Path = profile.LinuxPath
			if profile.LinuxSourceID > 0 && profile.LinuxStorageID > 0 && profile.LinuxPath != "" && ubuntuSourceDigest.MatchString(profile.LinuxSHA256) {
				switch profile.LinuxState {
				case "verified", "ready":
					choice.State, choice.Error = profile.LinuxState, ""
				case "error":
					choice.State, choice.Error = "error", profile.LinuxError
				default:
					choice.Error = "Образ ещё не проверен"
				}
			}
		case BootProfileUbuntuISO:
			choice.Path = profile.UbuntuPath
			if profile.UbuntuSourceID > 0 && profile.UbuntuStorageID > 0 && profile.UbuntuPath != "" && ubuntuSourceDigest.MatchString(profile.UbuntuSHA256) {
				switch profile.UbuntuState {
				case "verified", "ready", "error":
					choice.State, choice.Error = profile.UbuntuState, ""
				case "preparing":
					choice.Error = "Образ подготавливается"
				default:
					choice.Error = "Образ ещё не проверен"
				}
			}
		case BootProfileUbuntuBuiltin:
			choice.State, choice.Error, choice.Path = "ready", "", profile.UbuntuPath
			if choice.Path == "" {
				choice.Path = profile.Title
			}
			if !ubuntuChecked {
				ubuntuProblem = s.checkUbuntuReadinessCached(ctx)
				ubuntuChecked = true
			}
			if ubuntuProblem != nil {
				choice.State, choice.Error = "unavailable", ubuntuProblem.Error()
			}
		case BootProfileWindowsISO, BootProfileWinPEISO, BootProfileCustomWinPEISO:
			for _, source := range windows {
				if source.ID == profile.WindowsProfileID {
					choice.State, choice.Error, choice.Path, choice.WIMInfo = source.State, source.Error, source.Path, source.WIMInfo
					if !profileBootable(source) && choice.State == "ready" {
						choice.State = "unavailable"
						if choice.Error == "" {
							choice.Error = "Профиль загрузки недоступен"
						}
					}
				}
			}
		case BootProfileCustomWinPEWIM:
			if img, ok := bootByID[profile.BootImageID]; ok {
				choice.State, choice.Error, choice.Path, choice.WIMInfo = img.State, img.Error, img.Path, img.WIMInfo
				if img.Title != "" {
					choice.Title = img.Title
				}
			}
		case BootProfileWindowsWIM:
			if img, ok := installByID[profile.InstallImageID]; ok {
				choice.State, choice.Error, choice.Path, choice.WIMInfo, choice.InstallFile = img.State, img.Error, img.Path, img.WIMInfo, img.InstallFile
				if img.Title != "" {
					choice.Title = img.Title
				}
			}
		}
		choices = append(choices, choice)
	}
	return choices
}

func (s *Server) installationNewPage(w http.ResponseWriter, r *http.Request) {
	data := pageData{Info: requestInfo(r), Error: pageError(r), Message: r.URL.Query().Get("message")}
	data.ImageInspectStatus = s.imageInspectManager().Snapshot(requestLang(r))
	if s.Agent != nil {
		if cfg, cfgErr := s.Agent.Config(r.Context()); cfgErr == nil {
			data.Network = cfg
			data.HasNetwork = true
		}
	}
	profiles, answers, _, err := s.menuSources(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	sources, err := s.installationMenuSources(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	packages, err := s.Store.DriverPackages(r.Context())
	if err != nil {
		http.Error(w, "Каталог драйверов недоступен", http.StatusInternalServerError)
		return
	}
	data.BootProfileChoices, err = s.downloadSourceChoices(r.Context(), sources.BootProfiles, profiles, r.PathValue("id") == "")
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	data.WindowsAnswerVariants, data.PackageChoices = answers, packageChoices(packages)
	data.UbuntuAutoinstalls = sources.Autoinstalls
	s.loadAnswerChecks(r.Context(), &data)
	if raw := r.PathValue("id"); raw != "" {
		data.EditInstallationID, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || data.EditInstallationID <= 0 {
			http.Error(w, "Неверная загрузка", http.StatusBadRequest)
			return
		}
	}
	data.Form = pageForm(r)
	data.LinuxAnswers = sources.LinuxAnswers
	hasMini := false
	for _, ls := range sources.LinuxSources {
		if ls.Family == "debian_repo" {
			data.LinuxRepoSources = append(data.LinuxRepoSources, ls)
		} else if ls.Family == "debian_netboot" {
			hasMini = true
		}
	}
	data.HasDebianRepoNoMini = len(data.LinuxRepoSources) > 0 && !hasMini
	if data.EditInstallationID > 0 {
		draft, active, err := s.currentDraft(r.Context())
		if err != nil {
			http.Error(w, "Не удалось прочитать черновик меню", http.StatusServiceUnavailable)
			return
		}
		for _, item := range sources.Installations {
			if item.ID == data.EditInstallationID {
				data.EditInstallation = &installationEditorActions{ID: item.ID, Title: item.Title, InDraft: draft.InstallationIndex(item.ID) >= 0, InActive: active.InstallationIndex(item.ID) >= 0}
				break
			}
		}
		if data.EditInstallation == nil {
			http.NotFound(w, r)
			return
		}
		historyVersion := int64(0)
		if rawVer := strings.TrimSpace(r.URL.Query().Get("history_version")); rawVer != "" {
			v, vErr := strconv.ParseInt(rawVer, 10, 64)
			if vErr != nil || v <= 0 {
				http.Error(w, "Неверная версия истории", http.StatusBadRequest)
				return
			}
			historyVersion = v
		}
		if hs := s.installationHistoryStore(); hs != nil {
			hist, histErr := hs.InstallationHistory(r.Context(), data.EditInstallationID, historyVersion, installationHistoryPageLimit)
			if histErr != nil {
				data.InstallationHistory = &InstallationHistoryPage{ThroughVersion: historyVersion, LoadError: true}
			} else {
				data.InstallationHistory = &hist
			}
		} else {
			data.InstallationHistory = &InstallationHistoryPage{ThroughVersion: historyVersion}
		}
	}
	if data.EditInstallationID > 0 && data.Form == nil {
		found := false
		for _, item := range sources.Installations {
			if item.ID == data.EditInstallationID {
				found = true
				data.Form = url.Values{"boot_profile_id": {strconv.FormatInt(item.BootProfileID, 10)}, "title": {item.Title}, "folder": {item.Folder}, "answer_id": {strconv.FormatInt(item.AnswerID, 10)}, "autoinstall_id": {strconv.FormatInt(item.AutoinstallID, 10)}, "after_install_server": {item.AfterInstallServer}, "after_install_client": {item.AfterInstallClient}, "os_drivers_mode": {item.OSDriversMode}, "kernel_cmdline": {item.KernelCmdline}, "linux_answer_id": {strconv.FormatInt(item.LinuxAnswerID, 10)}, "linux_repo_mode": {item.LinuxRepoMode}, "linux_repo_source_id": {strconv.FormatInt(item.LinuxRepoSourceID, 10)}, "linux_mirror_url": {item.LinuxMirrorURL}}
				for _, pid := range item.OSDriverPackIDs {
					data.Form.Add("os_driver_pack_ids", strconv.FormatInt(pid, 10))
				}
				if item.BootImageID > 0 {
					data.Form.Set("boot_image_id", strconv.FormatInt(item.BootImageID, 10))
				}
				if item.InstallImageID > 0 {
					data.Form.Set("install_image_id", strconv.FormatInt(item.InstallImageID, 10))
				}
				if item.DriverConfigID > 0 {
					configs, err := s.Store.DriverConfigs(r.Context())
					if err != nil {
						http.Error(w, "Не удалось прочитать конфигурации драйверов", http.StatusServiceUnavailable)
						return
					}
					for _, config := range configs {
						if config.ID == item.DriverConfigID {
							data.Form.Set("answer_id", strconv.FormatInt(config.AnswerID, 10))
							for _, inf := range config.PackageINFs {
								data.Form.Add("inf", inf.PackageSHA256+":"+inf.INFPath)
							}
						}
					}
				}
			}
		}
		if !found {
			http.NotFound(w, r)
			return
		}
	}
	if data.EditInstallationID == 0 {
		if rawFrom := strings.TrimSpace(r.URL.Query().Get("from")); rawFrom != "" {
			fromID, fromErr := strconv.ParseInt(rawFrom, 10, 64)
			if fromErr != nil || fromID <= 0 {
				http.Error(w, "Неверная загрузка", http.StatusBadRequest)
				return
			}
			var src *Installation
			for i := range sources.Installations {
				if sources.Installations[i].ID == fromID {
					src = &sources.Installations[i]
					break
				}
			}
			if src == nil {
				http.NotFound(w, r)
				return
			}
			bpVal := strconv.FormatInt(src.BootProfileID, 10)
			data.DuplicateFrom = &installationDuplicateSource{
				ID:               src.ID,
				Title:            src.Title,
				BootProfileValue: bpVal,
			}
			if data.Form == nil {
				data.Form = url.Values{
					"title":                {composeDuplicateTitle(src.Title)},
					"folder":               {src.Folder},
					"answer_id":            {strconv.FormatInt(src.AnswerID, 10)},
					"autoinstall_id":       {strconv.FormatInt(src.AutoinstallID, 10)},
					"after_install_server": {src.AfterInstallServer},
					"after_install_client": {src.AfterInstallClient},
					"os_drivers_mode":      {src.OSDriversMode},
					"kernel_cmdline":       {src.KernelCmdline},
					"linux_answer_id":      {strconv.FormatInt(src.LinuxAnswerID, 10)},
					"linux_repo_mode":      {src.LinuxRepoMode},
					"linux_repo_source_id": {strconv.FormatInt(src.LinuxRepoSourceID, 10)},
					"linux_mirror_url":     {src.LinuxMirrorURL},
				}
				for _, pid := range src.OSDriverPackIDs {
					data.Form.Add("os_driver_pack_ids", strconv.FormatInt(pid, 10))
				}
				for _, profile := range data.BootProfileChoices {
					if profile.Value == bpVal {
						data.Form.Set("boot_profile_id", bpVal)
						break
					}
				}
				if data.Form.Get("boot_profile_id") == "" {
					for _, profile := range data.BootProfileChoices {
						if profile.Kind != BootProfileWindowsWIM && profile.Selectable() {
							data.Form.Set("boot_profile_id", profile.Value)
							break
						}
					}
				}
				if src.BootImageID > 0 {
					data.Form.Set("boot_image_id", strconv.FormatInt(src.BootImageID, 10))
				}
				if src.InstallImageID > 0 {
					data.Form.Set("install_image_id", strconv.FormatInt(src.InstallImageID, 10))
				}
				if src.DriverConfigID > 0 {
					configs, err := s.Store.DriverConfigs(r.Context())
					if err != nil {
						http.Error(w, "Не удалось прочитать конфигурации драйверов", http.StatusServiceUnavailable)
						return
					}
					for _, config := range configs {
						if config.ID == src.DriverConfigID {
							data.Form.Set("answer_id", strconv.FormatInt(config.AnswerID, 10))
							for _, inf := range config.PackageINFs {
								data.Form.Add("inf", inf.PackageSHA256+":"+inf.INFPath)
							}
						}
					}
				}
			}
		}
	}
	if data.Form == nil {
		data.Form = url.Values{}
		selected := r.URL.Query().Get("boot_profile_id")
		if sid := r.URL.Query().Get("storage_id"); sid != "" {
			selected = "iso:" + sid + ":" + r.URL.Query().Get("path")
			for _, p := range profiles {
				if strconv.FormatInt(p.StorageID, 10) == sid && p.Path == r.URL.Query().Get("path") {
					for _, c := range data.BootProfileChoices {
						if c.WindowsProfileID == p.ID {
							selected = c.Value
						}
					}
				}
			}
		}
		if selected != "" {
			for _, profile := range data.BootProfileChoices {
				if selected == profile.Value {
					data.Form.Set("boot_profile_id", profile.Value)
					break
				}
			}
		} else {
			for _, profile := range data.BootProfileChoices {
				if profile.Kind != BootProfileWindowsWIM && profile.Selectable() {
					data.Form.Set("boot_profile_id", profile.Value)
					break
				}
			}
			if data.Form.Get("boot_profile_id") == "" {
				for _, profile := range data.BootProfileChoices {
					if profile.Selectable() {
						data.Form.Set("boot_profile_id", profile.Value)
						break
					}
				}
			}
		}
	}
	data.MenuFolders = collectMenuFolders(sources.Installations, nil)
	selectedBootImgID, _ := strconv.ParseInt(data.Form.Get("boot_image_id"), 10, 64)
	selectedInstallImgID, _ := strconv.ParseInt(data.Form.Get("install_image_id"), 10, 64)
	profilesByID := make(map[int64]WindowsProfile, len(profiles))
	for _, p := range profiles {
		profilesByID[p.ID] = p
	}
	bootProfileByInstallID := make(map[int64]int64, len(sources.BootProfiles))
	for _, bp := range sources.BootProfiles {
		if bp.Kind == BootProfileWindowsWIM && bp.InstallImageID > 0 {
			bootProfileByInstallID[bp.InstallImageID] = bp.ID
		}
	}
	storagesByID := map[int64]images.Storage{}
	if s.Images != nil {
		if cat, catErr := s.Images.Catalog(r.Context()); catErr == nil {
			for _, st := range cat.Storages {
				storagesByID[st.ID] = st
			}
		}
	}
	imgNames, _ := s.imageNames(r.Context())
	lang := requestLang(r)
	data.WindowsBootOptions = []bootWIMOption{}
	data.WindowsInstallOptions = []installWIMOption{}
	for _, img := range sources.BootImages {
		if img.State == "ready" || (selectedBootImgID > 0 && img.ID == selectedBootImgID) {
			enriched := enrichISOBootImageWIMInfo(img, profiles)
			data.WindowsBootOptions = append(data.WindowsBootOptions, buildBootWIMOption(lang, enriched, profilesByID, storagesByID, imgNames))
		}
	}
	for _, img := range sources.InstallImages {
		if img.State == "ready" || (selectedInstallImgID > 0 && img.ID == selectedInstallImgID) {
			data.WindowsInstallOptions = append(data.WindowsInstallOptions, buildInstallWIMOption(lang, img, bootProfileByInstallID[img.ID], storagesByID))
		}
	}
	for _, profile := range data.BootProfileChoices {
		if data.Form.Get("boot_profile_id") == profile.Value {
			data.SelectedBootKind = profile.Kind
			data.SelectedWIM = profile.WIMInfo
			if profile.Kind == BootProfileWindowsWIM && selectedInstallImgID == 0 && profile.InstallImageID > 0 {
				selectedInstallImgID = profile.InstallImageID
				data.Form.Set("install_image_id", strconv.FormatInt(profile.InstallImageID, 10))
			}
		}
	}
	if cert, certErr := s.activeSecureBootCertForSign(r.Context()); certErr == nil && cert != nil && len(cert.CertDER) > 0 {
		data.MemtestSecureBootActive = true
		data.MemtestSecureBootSubject = cert.Subject
	}
	if selectedInstallImgID > 0 {
		for _, img := range data.WindowsInstallOptions {
			if img.ID == selectedInstallImgID {
				data.SelectedWIM = img.WIMInfo
				break
			}
		}
	}
	if osStore := s.osDriverStore(); osStore != nil {
		if packs, err := osStore.ListOSDriverPacks(r.Context()); err == nil {
			data.OSDriverPacks = packs
		}
	}
	if swStore := s.softwareStore(); swStore != nil {
		if pkgs, err := swStore.ListSoftwarePackages(r.Context()); err == nil {
			data.SoftwarePackages = pkgs
			bundles, _ := swStore.ListSoftwareBundles(r.Context())
			data.SoftwareBundles = bundles
			data.SoftwareCatalogJSON = marshalBundleEditorCatalog(data.Info.User.Language, pkgs, bundles)
			pkgByID := make(map[int64]SoftwarePackage, len(pkgs))
			for _, p := range pkgs {
				pkgByID[p.ID] = p
			}
			bundleByID := make(map[int64]SoftwareBundle, len(bundles))
			for _, b := range bundles {
				bundleByID[b.ID] = b
			}
			var selItems []InstallationSoftwareItem
			if data.Form != nil && len(data.Form["software_items"]) > 0 {
				selItems = ParseInstallationSoftwareItemTokens(data.Form["software_items"])
			} else if data.Form != nil && len(data.Form["software_package_ids"]) > 0 {
				selItems = ParseInstallationSoftwareItemTokens(data.Form["software_package_ids"])
			} else if data.EditInstallationID > 0 {
				selItems, _ = swStore.ListInstallationSoftwareItems(r.Context(), data.EditInstallationID)
			} else if data.DuplicateFrom != nil && data.DuplicateFrom.ID > 0 {
				selItems, _ = swStore.ListInstallationSoftwareItems(r.Context(), data.DuplicateFrom.ID)
			}
			for _, it := range selItems {
				if it.Kind == InstallationSoftwareKindBundle {
					if _, ok := bundleByID[it.BundleID]; ok {
						data.SelectedSoftwareItems = append(data.SelectedSoftwareItems, it)
					}
				} else if it.Kind == InstallationSoftwareKindPackage {
					if _, ok := pkgByID[it.PackageID]; ok {
						data.SelectedSoftwareItems = append(data.SelectedSoftwareItems, it)
					}
				}
			}
		}
	}
	normalizeDriverForm(data.Form, data.PackageChoices)
	render(w, "installation_new", data)
}

func collectMenuFolders(items []Installation, rows []menuDraftRow) []string {
	seen := map[string]bool{}
	var out []string
	add := func(folder string) {
		folder = strings.TrimSpace(folder)
		if folder == "" || seen[folder] {
			return
		}
		seen[folder] = true
		out = append(out, folder)
	}
	for _, item := range items {
		add(item.Folder)
	}
	for _, row := range rows {
		add(row.Folder)
	}
	sort.Strings(out)
	return out
}

func normalizeDriverForm(form url.Values, choices []packageChoice) {
	if form == nil {
		return
	}
	selectedPackages := map[string]bool{}
	for _, sha := range form["package"] {
		selectedPackages[sha] = true
	}
	selectedINFs := map[string]bool{}
	var infs []string
	addINF := func(val string) {
		if val != "" && !selectedINFs[val] {
			selectedINFs[val] = true
			infs = append(infs, val)
		}
	}
	for _, val := range form["inf"] {
		addINF(val)
	}
	for _, choice := range choices {
		if selectedPackages[choice.SHA256] {
			for _, inf := range choice.INFs {
				addINF(inf.Value)
			}
		}
	}
	if len(infs) > 0 {
		form["inf"] = infs
	} else {
		delete(form, "inf")
	}
	var pkgs []string
	for _, choice := range choices {
		if len(choice.INFs) <= 1 {
			continue
		}
		all := true
		for _, inf := range choice.INFs {
			if !selectedINFs[inf.Value] {
				all = false
				break
			}
		}
		if all {
			pkgs = append(pkgs, choice.SHA256)
		}
	}
	if len(pkgs) > 0 {
		form["package"] = pkgs
	} else {
		delete(form, "package")
	}
}

// installationCreate saves an independent installation; adding it to a menu is separate.
func (s *Server) installationCreate(w http.ResponseWriter, r *http.Request) {
	editing := r.PathValue("id") != ""
	addToMenu := !editing && r.FormValue("add_to_menu") == "1"
	writesDraft := editing || addToMenu
	if writesDraft {
		if !s.lockIdleMenuDraft() {
			writeFormOperationError(w, r, http.StatusConflict, errMenuPublishing.Error())
			return
		}
	} else {
		s.draftMu.Lock()
	}
	locked := true
	defer func() {
		if locked {
			s.draftMu.Unlock()
		}
	}()
	profiles, answers, _, err := s.menuSources(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	sources, err := s.installationMenuSources(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	shared, profile, newSource, err := s.resolveDownloadSource(r, sources, profiles)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if shared.Kind == BootProfileUbuntuBuiltin {
		if err := s.checkUbuntuReadiness(r.Context()); err != nil {
			http.Error(w, fmt.Sprintf("Источник загрузки недоступен: %s", err.Error()), http.StatusBadRequest)
			return
		}
	}
	editID := int64(0)
	var previous Installation
	if raw := r.PathValue("id"); raw != "" {
		editID, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || editID <= 0 {
			http.Error(w, "Неверная загрузка", http.StatusBadRequest)
			return
		}
	}
	if editID > 0 {
		found := false
		for _, item := range sources.Installations {
			if item.ID == editID {
				found = true
				previous = item
				if newSource != nil || item.BootProfileID != shared.ID {
					http.Error(w, "Источник существующей загрузки нельзя заменить", http.StatusBadRequest)
					return
				}
			}
		}
		if !found {
			http.NotFound(w, r)
			return
		}
	}
	if shared.Kind == BootProfileWinPEISO && ((r.FormValue("answer_id") != "" && r.FormValue("answer_id") != "0") || (r.FormValue("autoinstall_id") != "" && r.FormValue("autoinstall_id") != "0") || (r.FormValue("boot_image_id") != "" && r.FormValue("boot_image_id") != "0") || (r.FormValue("install_image_id") != "" && r.FormValue("install_image_id") != "0")) {
		http.Error(w, "Сервисная WinPE не использует параметры установщика Windows", http.StatusBadRequest)
		return
	}
	if shared.Kind == BootProfileCustomWinPEISO && ((r.FormValue("answer_id") != "" && r.FormValue("answer_id") != "0") || (r.FormValue("autoinstall_id") != "" && r.FormValue("autoinstall_id") != "0") || (r.FormValue("boot_image_id") != "" && r.FormValue("boot_image_id") != "0") || (r.FormValue("install_image_id") != "" && r.FormValue("install_image_id") != "0") || len(r.Form["package"]) > 0 || len(r.Form["inf"]) > 0) {
		http.Error(w, "Свой WinPE загружается как есть и не использует скрипты установки или драйверы", http.StatusBadRequest)
		return
	}
	if shared.Kind == BootProfileCustomWinPEWIM && ((r.FormValue("answer_id") != "" && r.FormValue("answer_id") != "0") || (r.FormValue("autoinstall_id") != "" && r.FormValue("autoinstall_id") != "0") || (r.FormValue("install_image_id") != "" && r.FormValue("install_image_id") != "0") || len(r.Form["package"]) > 0 || len(r.Form["inf"]) > 0) {
		http.Error(w, "Свой WinPE загружается как есть и не использует скрипты установки, install.wim или драйверы", http.StatusBadRequest)
		return
	}
	if (shared.Kind == BootProfileUbuntuBuiltin || shared.Kind == BootProfileUbuntuISO) && ((r.FormValue("answer_id") != "" && r.FormValue("answer_id") != "0") || (r.FormValue("boot_image_id") != "" && r.FormValue("boot_image_id") != "0") || (r.FormValue("install_image_id") != "" && r.FormValue("install_image_id") != "0") || len(r.Form["package"]) > 0 || len(r.Form["inf"]) > 0) {
		http.Error(w, "Ubuntu не поддерживает компоненты Windows", http.StatusBadRequest)
		return
	}
	bootImageID, installImageID := int64(0), int64(0)
	if raw := strings.TrimSpace(r.FormValue("boot_image_id")); raw != "" && raw != "0" {
		bootImageID, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || bootImageID <= 0 {
			http.Error(w, "Неверный образ boot.wim", http.StatusBadRequest)
			return
		}
	}
	if raw := strings.TrimSpace(r.FormValue("install_image_id")); raw != "" && raw != "0" {
		installImageID, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || installImageID <= 0 {
			http.Error(w, "Неверный образ install.wim", http.StatusBadRequest)
			return
		}
	}
	if shared.Kind == BootProfileCustomWinPEWIM {
		if bootImageID == 0 {
			bootImageID = shared.BootImageID
		}
		if bootImageID != shared.BootImageID {
			http.Error(w, "Образ boot.wim должен совпадать с выбранным источником WinPE", http.StatusBadRequest)
			return
		}
	}
	if shared.Kind == BootProfileWindowsWIM {
		if installImageID == 0 {
			installImageID = shared.InstallImageID
		}
		if installImageID != shared.InstallImageID {
			http.Error(w, "Для загрузки из отдельного install.wim образ установки должен совпадать с выбранным источником", http.StatusBadRequest)
			return
		}
		if bootImageID <= 0 {
			http.Error(w, "Выберите готовый boot.wim с setup.exe для установки из отдельного install.wim", http.StatusBadRequest)
			return
		}
	}
	var selectedBootImg WindowsBootImage
	var selectedInstallImg WindowsInstallImage
	activeWIM := profile.WIMInfo
	if bootImageID > 0 || installImageID > 0 {
		wimStore, ok := s.windowsWIMStore()
		if !ok {
			http.Error(w, "Хранилище WIM-образов недоступно", http.StatusServiceUnavailable)
			return
		}
		if installImageID > 0 {
			selectedInstallImg, err = wimStore.GetWindowsInstallImage(r.Context(), installImageID)
			if err != nil || selectedInstallImg.State != "ready" {
				http.Error(w, "Выбранный install.wim не найден или не готов", http.StatusBadRequest)
				return
			}
			activeWIM = selectedInstallImg.WIMInfo
		}
		var pairBoot WindowsBootImage
		checkPair := false
		if bootImageID > 0 {
			selectedBootImg, err = wimStore.GetWindowsBootImage(r.Context(), bootImageID)
			if err != nil || selectedBootImg.State != "ready" {
				http.Error(w, "Выбранный boot.wim не найден или не готов", http.StatusBadRequest)
				return
			}
			pairBoot = enrichISOBootImageWIMInfo(selectedBootImg, profiles)
			checkPair = shared.Kind != BootProfileCustomWinPEWIM
		} else if installImageID > 0 && shared.Kind == BootProfileWindowsISO {
			pairBoot = WindowsBootImage{
				SourceKind:       WIMSourceKindISO,
				WindowsProfileID: profile.ID,
				HasSetupExe:      true,
				WIMInfo:          profile.WIMInfo,
			}
			if list, err := wimStore.ListWindowsBootImages(r.Context()); err == nil {
				for _, candidate := range list {
					if candidate.SourceKind == WIMSourceKindISO && candidate.WindowsProfileID == profile.ID {
						if candidate.WIMInfo.Known {
							pairBoot = candidate
						} else {
							pairBoot.ID = candidate.ID
							pairBoot.HasSetupExe = candidate.HasSetupExe
						}
						break
					}
				}
			}
			checkPair = true
		}
		if checkPair {
			pairCompat := CheckBootInstallCompat(pairBoot, activeWIM, shared.Kind == BootProfileWindowsISO)
			if pairCompat.Status == "incompatible" {
				http.Error(w, fmt.Sprintf("Несовместимая пара boot.wim и install.wim: %s", strings.Join(pairCompat.Errors, "; ")), http.StatusBadRequest)
				return
			}
			if pairCompat.Status == "warning" && r.FormValue("confirm_warnings") != "1" {
				http.Error(w, "Подтвердите предупреждения совместимости boot.wim и install.wim", http.StatusBadRequest)
				return
			}
		}
	}
	autoinstallID := int64(0)
	if raw := r.FormValue("autoinstall_id"); raw != "" && raw != "0" {
		autoinstallID, err = strconv.ParseInt(raw, 10, 64)
		found := false
		for _, file := range sources.Autoinstalls {
			if file.ID == autoinstallID && file.State == "validated" {
				found = true
			}
		}
		if err != nil || autoinstallID <= 0 || (shared.Kind != BootProfileUbuntuBuiltin && shared.Kind != BootProfileUbuntuISO) || !found {
			http.Error(w, "Выберите проверенный файл Autoinstall только для Ubuntu", http.StatusBadRequest)
			return
		}
		file, fileErr := s.Store.UbuntuAutoinstall(r.Context(), autoinstallID)
		if fileErr != nil {
			http.Error(w, "Файл Ubuntu Autoinstall недоступен", http.StatusServiceUnavailable)
			return
		}
		if file.Values.SourceID != "" {
			// Inspecting an ISO may take minutes; do not block menu edits while it runs.
			s.draftMu.Unlock()
			locked = false
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(16 * time.Minute))
			checkCtx, cancel := context.WithTimeout(r.Context(), 15*time.Minute)
			validationErr := s.validateUbuntuDownloadFile(checkCtx, shared, file.Values)
			cancel()
			if writesDraft {
				if !s.lockIdleMenuDraft() {
					writeFormOperationError(w, r, http.StatusConflict, errMenuPublishing.Error())
					return
				}
			} else {
				s.draftMu.Lock()
			}
			locked = true
			if validationErr != nil {
				http.Error(w, "Файл Autoinstall несовместим с выбранным ISO или метаданные образа недоступны", http.StatusBadRequest)
				return
			}
		}
	}
	answerID, answerTitle := int64(0), ""
	var selectedAnswer WindowsAnswerVariant
	if raw := r.FormValue("answer_id"); raw != "" && raw != "0" {
		answerID, err = strconv.ParseInt(raw, 10, 64)
		found := false
		for _, a := range answers {
			if a.ID == answerID {
				found, answerTitle, selectedAnswer = a.State == "ready", a.Title, a
			}
		}
		if err != nil || !found {
			http.Error(w, "Файл ответов не найден", http.StatusBadRequest)
			return
		}
		if (installImageID > 0 || profileBootable(profile)) && activeWIM.Known {
			compat := EvaluateWindowsAnswerCompatibility(selectedAnswer.Target, activeWIM)
			if compat.Status == "incompatible" {
				http.Error(w, fmt.Sprintf("Скрипт установки несовместим с образом: %s", strings.Join(compat.Errors, "; ")), http.StatusBadRequest)
				return
			}
			if compat.Status == "warning" && r.FormValue("confirm_warnings") != "1" {
				http.Error(w, "Подтвердите предупреждения совместимости скрипта установки", http.StatusBadRequest)
				return
			}
		}
	}
	title, folder := strings.TrimSpace(r.FormValue("title")), strings.TrimSpace(r.FormValue("folder"))
	if title == "" {
		title = composeMenuTitle(shared.Title, answerTitle)
	}
	if !safeMenuText(title, 80) || !isASCII(title) {
		http.Error(w, "Название в меню — только латиница, цифры и простые знаки, до 80 символов", http.StatusBadRequest)
		return
	}
	if validateMenuFolder(folder) != nil || !isASCII(folder) {
		http.Error(w, "Недопустимый каталог в меню", http.StatusBadRequest)
		return
	}
	draft, _, err := s.currentDraft(r.Context())
	if err != nil {
		http.Error(w, "Не удалось прочитать черновик меню", http.StatusServiceUnavailable)
		return
	}
	infs := r.Form["inf"]
	if selected := r.Form["package"]; len(selected) > 0 {
		packages, err := s.Store.DriverPackages(r.Context())
		if err != nil {
			http.Error(w, "Каталог драйверов недоступен", http.StatusServiceUnavailable)
			return
		}
		for _, sha := range selected {
			found := false
			for _, choice := range packageChoices(packages) {
				if choice.SHA256 == sha {
					found = true
					for _, inf := range choice.INFs {
						infs = append(infs, inf.Value)
					}
				}
			}
			if !found {
				http.Error(w, "Пакет драйверов не найден", http.StatusBadRequest)
				return
			}
		}
	}
	afterServer, err := normalizeAfterInstallSetting(r.FormValue("after_install_server"))
	if err != nil {
		http.Error(w, "Недопустимая настройка загрузки с диска", http.StatusBadRequest)
		return
	}
	afterClient, err := normalizeAfterInstallSetting(r.FormValue("after_install_client"))
	if err != nil {
		http.Error(w, "Недопустимая настройка порядка загрузки UEFI", http.StatusBadRequest)
		return
	}
	osDriversMode, err := normalizeOSDriversMode(r.FormValue("os_drivers_mode"))
	if err != nil {
		http.Error(w, "Недопустимый режим драйверов ОС", http.StatusBadRequest)
		return
	}
	var osDriverPackIDs []int64
	if osDriversMode == OSDriversModeManual {
		seenPack := map[int64]bool{}
		for _, rawPID := range r.Form["os_driver_pack_ids"] {
			pid, parseErr := strconv.ParseInt(strings.TrimSpace(rawPID), 10, 64)
			if parseErr == nil && pid > 0 && !seenPack[pid] {
				seenPack[pid] = true
				osDriverPackIDs = append(osDriverPackIDs, pid)
			}
		}
	}
	var kernelCmdline string
	if shared.Kind == BootProfileLinuxISO {
		var kerr error
		kernelCmdline, kerr = ValidateLinuxCmdline(r.FormValue("linux_kernel_cmdline"))
		if kerr != nil {
			http.Error(w, kerr.Error(), http.StatusBadRequest)
			return
		}
	} else {
		var kerr error
		kernelCmdline, kerr = ValidateMemtestCmdline(r.FormValue("kernel_cmdline"))
		if kerr != nil {
			http.Error(w, kerr.Error(), http.StatusBadRequest)
			return
		}
	}
	var linuxAnswerID, linuxRepoSourceID int64
	var linuxRepoMode, linuxMirrorURL string
	if shared.Kind == BootProfileLinuxISO {
		if IsLinuxLiveFamily(shared.LinuxFamily) {
			linuxRepoMode = "none"
		} else {
			if raw := strings.TrimSpace(r.FormValue("linux_answer_id")); raw != "" && raw != "0" {
				v, perr := strconv.ParseInt(raw, 10, 64)
				if perr != nil || v <= 0 {
					http.Error(w, "Неверный скрипт Preseed", http.StatusBadRequest)
					return
				}
				linuxAnswerID = v
			}
			linuxRepoMode = strings.TrimSpace(r.FormValue("linux_repo_mode"))
			if linuxRepoMode == "" {
				linuxRepoMode = "mirror"
			}
			if linuxRepoMode == "iso" {
				if !IsLinuxSelfHostedRepoFamily(shared.LinuxFamily) {
					raw := strings.TrimSpace(r.FormValue("linux_repo_source_id"))
					v, perr := strconv.ParseInt(raw, 10, 64)
					if perr != nil || v <= 0 {
						http.Error(w, "Выберите локальный ISO репозитория Debian", http.StatusBadRequest)
						return
					}
					linuxRepoSourceID = v
				}
			} else if linuxRepoMode == "mirror" {
				var merr error
				linuxMirrorURL, merr = ValidateLinuxMirrorURL(r.FormValue("linux_mirror_url"))
				if merr != nil {
					http.Error(w, merr.Error(), http.StatusBadRequest)
					return
				}
			}
		}
	}
	var selectedConfig *DriverConfig
	item := Installation{BootProfileID: shared.ID, Title: title, Folder: folder, AnswerID: answerID, BootImageID: bootImageID, InstallImageID: installImageID, AutoinstallID: autoinstallID, AfterInstallServer: afterServer, AfterInstallClient: afterClient, OSDriversMode: osDriversMode, OSDriverPackIDs: osDriverPackIDs, KernelCmdline: kernelCmdline, LinuxAnswerID: linuxAnswerID, LinuxRepoMode: linuxRepoMode, LinuxRepoSourceID: linuxRepoSourceID, LinuxMirrorURL: linuxMirrorURL}
	if len(infs) > 0 {
		unique := map[string]bool{}
		values := url.Values{"profile_id": {strconv.FormatInt(profile.ID, 10)}, "answer_id": {strconv.FormatInt(answerID, 10)}, "title": {title}, "folder": {folder}}
		for _, inf := range infs {
			if !unique[inf] {
				unique[inf] = true
				values.Add("inf", inf)
			}
		}
		packages, err := s.Store.DriverPackages(r.Context())
		if err != nil {
			http.Error(w, "Каталог драйверов недоступен", http.StatusServiceUnavailable)
			return
		}
		selectedINFs, err := selectDriverINFs(values["inf"], packages)
		config := DriverConfig{ProfileID: profile.ID, AnswerID: answerID, Title: title, Folder: folder, PackageINFs: selectedINFs, State: "pending"}
		if err != nil {
			http.Error(w, "Неверная конфигурация: "+err.Error(), http.StatusBadRequest)
			return
		}
		item.AnswerID = 0
		selectedConfig = &config
	}
	if newSource != nil {
		profile, err = s.Store.CreateWindowsProfile(r.Context(), *newSource)
		if err != nil {
			http.Error(w, "Не удалось сохранить источник ISO", http.StatusServiceUnavailable)
			return
		}
		bootProfiles, err := s.Store.BootProfiles(r.Context())
		if err != nil {
			http.Error(w, "Источник загрузки недоступен", http.StatusServiceUnavailable)
			return
		}
		for _, p := range bootProfiles {
			if isISOBootKind(p.Kind) && p.WindowsProfileID == profile.ID {
				shared = p
				item.BootProfileID = p.ID
			}
		}
		if item.BootProfileID == 0 {
			http.Error(w, "Источник загрузки недоступен", http.StatusServiceUnavailable)
			return
		}
	}
	if selectedConfig != nil {
		selectedConfig.ProfileID = profile.ID
		existing, err := s.Store.DriverConfigs(r.Context())
		if err != nil {
			http.Error(w, "Не удалось прочитать конфигурации драйверов", http.StatusServiceUnavailable)
			return
		}
		// Prefer the latest preparation; historical startup recipes stay frozen.
		// When split WIM overrides are active, only reuse the previous config if
		// the boot/install WIM selection has not changed.
		canReuseConfig := func(other DriverConfig) bool {
			if bootImageID == 0 && installImageID == 0 {
				return true
			}
			return editID > 0 && previous.DriverConfigID == other.ID && previous.BootImageID == bootImageID && previous.InstallImageID == installImageID
		}
		for i := len(existing) - 1; i >= 0; i-- {
			other := existing[i]
			if sameDriverSelection(other, *selectedConfig) && canReuseConfig(other) {
				if other.State == "ready" && other.ProfileID > 0 {
					if _, _, e := windowsMenuProfile(Installation{DriverConfigID: other.ID}, other.ProfileID, "", profiles, answers, existing); e != nil {
						continue
					}
				}
				*selectedConfig = other
				break
			}
		}
		if selectedConfig.ID == 0 {
			selectedConfig.Author = requestInfo(r).User.Username
			selectedConfig.AuthorInferred = false
			created, e := s.Store.CreateDriverConfig(r.Context(), *selectedConfig)
			if e != nil {
				http.Error(w, "Не удалось создать конфигурацию", http.StatusServiceUnavailable)
				return
			}
			_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "driver-config.create", "ok", fmt.Sprintf("id=%d profile=%d", created.ID, created.ProfileID))
			s.InvalidateResourceAuthorsCache()
			*selectedConfig = created
		}
		item.DriverConfigID = selectedConfig.ID
	}

	var swItems []InstallationSoftwareItem
	hasSwItems := false
	if s.softwareStore() != nil {
		hasSwItems = true
		if len(r.Form["software_items"]) > 0 {
			swItems = ParseInstallationSoftwareItemTokens(r.Form["software_items"])
		} else if len(r.Form["software_package_ids"]) > 0 {
			swItems = ParseInstallationSoftwareItemTokens(r.Form["software_package_ids"])
		}
	}
	if hs := s.installationHistoryStore(); hs != nil {
		opts := InstallationSaveOptions{
			Actor:               requestInfo(r).User,
			SoftwareItems:       swItems,
			HasSoftwarePackages: hasSwItems,
		}
		if editID > 0 {
			item.ID = editID
			if draft.InstallationIndex(editID) >= 0 {
				opts.Draft = &draft
			}
		}
		saved, changed, saveErr := hs.SaveInstallation(r.Context(), item, opts)
		if saveErr != nil {
			http.Error(w, "Не удалось сохранить загрузку", http.StatusServiceUnavailable)
			return
		}
		item = saved
		if editID == 0 {
			_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "installation.create", "ok", fmt.Sprintf("install_%d", item.ID))
			s.InvalidateResourceAuthorsCache()
		} else if changed {
			_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "installation.update", "ok", fmt.Sprintf("install_%d", item.ID))
			s.InvalidateResourceAuthorsCache()
		}
	} else {
		if editID > 0 {
			item.ID = editID
			err = s.Store.UpdateInstallation(r.Context(), item)
		} else {
			item, err = s.Store.CreateInstallation(r.Context(), item)
		}
		if err != nil {
			http.Error(w, "Не удалось сохранить загрузку", http.StatusServiceUnavailable)
			return
		}
		if editID > 0 && draft.InstallationIndex(editID) >= 0 {
			i := draft.InstallationIndex(editID)
			menuFolder := draft.Items[i].Folder
			if menuFolder == previous.Folder {
				menuFolder = folder
			}
			err = draft.UpdateInstallation(editID, title, menuFolder)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		if i := draft.InstallationIndex(item.ID); editID > 0 && i >= 0 {
			draft.Items[i].Components = installationComponents(item)
			if err := s.Store.SaveMenuDraft(r.Context(), draft); err != nil {
				http.Error(w, "Не удалось сохранить черновик меню", http.StatusServiceUnavailable)
				return
			}
		}
		if editID == 0 {
			_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "installation.create", "ok", fmt.Sprintf("install_%d", item.ID))
			s.InvalidateResourceAuthorsCache()
		} else {
			_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "installation.update", "ok", fmt.Sprintf("install_%d", item.ID))
			s.InvalidateResourceAuthorsCache()
		}
	}
	var addErr error
	var needsPreparation bool
	if addToMenu {
		needsPreparation = s.needsDownloadPreparation(r.Context(), item)
		if !needsPreparation {
			_, _, addErr = s.addInstallationToMenuDraftLocked(r.Context(), item.ID, requestInfo(r).User.ID)
		}
	}
	// The menu lock is released before queueing slow systemd/WIM work; preparation
	// runs in a background queue so the user can close the tab immediately.
	s.draftMu.Unlock()
	locked = false
	_ = s.SyncBootAfterInstall(r.Context())
	_ = s.SyncOSDriversPolicy(r.Context())
	if swStore := s.softwareStore(); swStore != nil && s.installationHistoryStore() == nil {
		_ = swStore.SetInstallationSoftwareItems(r.Context(), item.ID, swItems)
	}
	_ = s.SyncSoftwarePolicy(r.Context())
	if !addToMenu {
		needsPreparation = s.needsDownloadPreparation(r.Context(), item)
	}
	message := "Загрузка создана"
	if editID > 0 {
		message = "Загрузка сохранена"
	}
	if needsPreparation {
		s.enqueueDownloadPreparationWithMenu(item, requestInfo(r).User, addToMenu)
		if editID > 0 {
			message = "Загрузка сохранена. Подготовка поставлена в очередь — окно можно закрыть."
		} else if addToMenu {
			message = "Загрузка создана. После завершения подготовки она автоматически добавится в черновик меню — окно можно закрыть."
		} else {
			message = "Загрузка создана. Подготовка поставлена в очередь — окно можно закрыть."
		}
	} else if addToMenu {
		if addErr != nil {
			message = fmt.Sprintf("Загрузка создана, но не добавлена в черновик меню: %s", addErr.Error())
		} else {
			message = "Загрузка создана и добавлена в черновик меню"
		}
	}
	http.Redirect(w, r, "/installations?message="+url.QueryEscape(message), http.StatusSeeOther)
}

// sameDriverSelection reports whether two configurations boot the same image
// with the same answer file and the same INF files.
func sameDriverSelection(a, b DriverConfig) bool {
	if a.ProfileID != b.ProfileID || a.AnswerID != b.AnswerID || len(a.PackageINFs) != len(b.PackageINFs) {
		return false
	}
	set := map[string]bool{}
	for _, inf := range a.PackageINFs {
		set[inf.PackageSHA256+":"+inf.INFPath] = true
	}
	for _, inf := range b.PackageINFs {
		if !set[inf.PackageSHA256+":"+inf.INFPath] {
			return false
		}
	}
	return true
}

// composeMenuTitle builds the installation menu title combining the OS profile title
// and the installation script title, deduplicating matching OS family prefixes.
func composeMenuTitle(osTitle, scriptTitle string) string {
	osTitle = strings.TrimSpace(osTitle)
	scriptTitle = strings.TrimSpace(scriptTitle)
	if osTitle == "" {
		return scriptTitle
	}
	if scriptTitle == "" {
		return osTitle
	}
	cleanScript := scriptTitle
	osWords := strings.Fields(osTitle)
	var prefixes []string
	// Order prefixes from longest to shortest so that full matches take precedence.
	prefixes = append(prefixes, strings.ToLower(osTitle))
	if len(osWords) >= 2 {
		prefixes = append(prefixes, strings.ToLower(osWords[0]+" "+osWords[1]))
	}
	prefixes = append(prefixes, strings.ToLower(osWords[0]))
	for _, p := range prefixes {
		if strings.HasPrefix(strings.ToLower(cleanScript), p) {
			cleanScript = strings.TrimSpace(strings.TrimLeft(cleanScript[len(p):], " -–—:_/"))
			break
		}
	}
	if cleanScript == "" {
		return osTitle
	}
	combined := osTitle + " - " + cleanScript
	runes := []rune(combined)
	if len(runes) > 80 {
		return strings.TrimSpace(string(runes[:80]))
	}
	return combined
}
