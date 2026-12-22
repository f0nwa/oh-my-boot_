package control

import (
	"bytes"
	"embed"
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"omb/internal/agent"
	"omb/internal/boot"
	"omb/internal/images"
	"omb/internal/localstorage"
	"omb/internal/network"
)

type imageRow struct {
	AddedAt             *time.Time
	AddedVia            string
	Image               images.Image
	StorageName, Author      string
	StorageKind              string
	StorageUploads           bool
	StorageState             string
	StorageUnavailable       bool
	StorageScanning          bool
	StorageUnknown           bool
	Maintenance              bool
	MaintenanceInherited     bool
	MaintenanceReason        string
	MaintenanceActiveClients int
	DisplayName              string
	Kind, Problem            string
	Arch                     string
	VersionArch              string
	Summary                  string
	BootBuild                string
	Inspected                bool
	ServerBytes              int64
	ServerNote               string
	CleanupProfileID         int64
	Downloads                []imageDownload
	DeleteBlockedReason      string
	ActiveMigration          *images.MigrationJob
}

func (r imageRow) StorageBlocked() bool {
	return r.StorageUnavailable || r.StorageScanning || r.StorageUnknown
}

func (r imageRow) BulkDeleteBlockedReason() string {
	if r.ActiveMigration != nil {
		return "Образ перемещается в другое хранилище"
	}
	if r.StorageUnavailable {
		return "Хранилище недоступно"
	}
	if r.StorageScanning {
		return "Проверяется хранилище"
	}
	if r.StorageUnknown {
		return "Хранилище не проверено"
	}
	if r.Maintenance {
		return "Хранилище или образ в режиме обслуживания"
	}
	if r.DeleteBlockedReason != "" {
		return r.DeleteBlockedReason
	}
	if r.Image.Present && (r.StorageKind == "nfs" || r.StorageKind == "local_dir") && !r.StorageUploads {
		return "Хранилище доступно только для чтения"
	}
	return ""
}

func (r imageRow) MatchesTab(tab string) bool {
	switch tab {
	case "used":
		return len(r.Downloads) > 0
	case "free":
		return len(r.Downloads) == 0
	case "attention":
		return !r.Image.Present || r.Problem != "" || r.StorageBlocked() || r.Maintenance
	default:
		return true
	}
}

func imageFilters() []installationFilter {
	return []installationFilter{
		{"Все", "", "all"},
		{"В загрузках", "used", "used"},
		{"Свободные", "free", "free"},
		{"Требуют внимания", "attention", "attention"},
	}
}

func bootImageFilters() []installationFilter {
	return []installationFilter{
		{"Все", "", "all"},
		{"Отдельные", "file", "file"},
		{"Из ISO", "iso", "iso"},
	}
}

func installImageFilters() []installationFilter {
	return []installationFilter{
		{"Все", "", "all"},
		{".wim", "wim", "wim"},
		{".esd", "esd", "esd"},
	}
}

func normalizeImageTab(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "boot":
		return "boot"
	case "install":
		return "install"
	default:
		return "iso"
	}
}

type bootWIMRow struct {
	ID                       int64
	SourceKind               string // "iso", "file", "catalog"
	WindowsProfileID         int64
	SourceISOPath            string
	StorageID                int64
	StorageName              string
	StorageBlocked           bool
	Path                     string
	Title                    string
	SHA256                   string
	Size                     int64
	VersionArch              string
	HasSetupExe              bool
	State                    string // "ready", "error", "pending", "preparing", "unavailable", "uninspected"
	Error                    string
	Present                  bool
	Maintenance              bool
	MaintenanceInherited     bool
	MaintenanceActiveClients int
	Downloads                []imageDownload
	DeleteBlockedReason      string
	AddedAt                  *time.Time
	AddedVia                 string
	Author                   string
}

func (r bootWIMRow) MatchesFilter(show string) bool {
	switch show {
	case "file":
		return r.SourceKind != WIMSourceKindISO
	case "iso":
		return r.SourceKind == WIMSourceKindISO
	default:
		return true
	}
}

type installWIMRow struct {
	ID                       int64
	StorageID                int64
	StorageName              string
	StorageBlocked           bool
	Path                     string
	Title                    string
	InstallFile              string
	IsESD                    bool
	SHA256                   string
	Size                     int64
	Editions                 string
	IndexCount               int
	VersionArch              string
	State                    string // "ready", "error", "pending", "preparing", "unavailable", "uninspected"
	Error                    string
	Present                  bool
	Maintenance              bool
	MaintenanceInherited     bool
	MaintenanceActiveClients int
	Downloads                []imageDownload
	DeleteBlockedReason      string
	AddedAt                  *time.Time
	AddedVia                 string
	Author                   string
}

func (r installWIMRow) MatchesFilter(show string) bool {
	switch show {
	case "wim":
		return !r.IsESD
	case "esd":
		return r.IsESD
	default:
		return true
	}
}

func wimArchDisplay(arch string) string {
	switch strings.ToLower(strings.TrimSpace(arch)) {
	case "amd64", "x86_64", "x64":
		return "x64"
	case "x86", "i386", "386":
		return "x86"
	case "arm64", "aarch64":
		return "arm64"
	default:
		return strings.TrimSpace(arch)
	}
}

func wimVersionSummary(info agent.WindowsWIMInfo) string {
	if !info.Known || len(info.Images) == 0 {
		return ""
	}
	chosen := info.Images[0]
	for _, img := range info.Images {
		if img.Build > chosen.Build {
			chosen = img
		}
	}
	var parts []string
	if chosen.Build > 0 {
		parts = append(parts, "10.0."+strconv.Itoa(chosen.Build))
	}
	if arch := wimArchDisplay(chosen.Architecture); arch != "" {
		parts = append(parts, arch)
	}
	return strings.Join(parts, " · ")
}

func wimEditionsSummary(info agent.WindowsWIMInfo) string {
	if !info.Known || len(info.Images) == 0 {
		return ""
	}
	seen := make(map[string]bool, len(info.Images))
	var names []string
	for _, img := range info.Images {
		name := strings.TrimSpace(img.DisplayName)
		if name == "" {
			name = strings.TrimSpace(img.Name)
		}
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
		if len(names) == 3 {
			break
		}
	}
	out := strings.Join(names, ", ")
	if len(info.Images) > len(names) && len(names) == 3 {
		out += "…"
	}
	return out
}

func indexCountLabel(lang string, n int) string {
	if n <= 0 {
		return ""
	}
	if lang == langEN {
		if n == 1 {
			return "1 index"
		}
		return strconv.Itoa(n) + " indexes"
	}
	mod10, mod100 := n%10, n%100
	switch {
	case mod10 == 1 && mod100 != 11:
		return strconv.Itoa(n) + " индекс"
	case mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14):
		return strconv.Itoa(n) + " индекса"
	default:
		return strconv.Itoa(n) + " индексов"
	}
}

type imageDownload struct {
	ID    int64
	Title string
}

type menuVersionRow struct {
	MenuVersion
	Restorable         bool
	UnrestorableReason string
}

type pageData struct {
	AnswerChecksKnown     bool
	WindowsChecks         map[int64]AnswerCheck
	UbuntuChecks          map[int64]AnswerCheck
	WindowsProfileChecks  map[int64][]AnswerCheck
	SelectedWIM           agent.WindowsWIMInfo
	MenuFolders           []string
	EventsAsync           bool
	UbuntuEditor          *ubuntuAutoinstallEditorView
	UbuntuAutoinstalls    []UbuntuAutoinstallSummary
	LinuxAnswerEditor     *linuxAnswerEditorData
	LinuxAnswers          []LinuxAnswerRecord
	LinuxRepoSources      []LinuxSourceRecord
	HasDebianRepoNoMini   bool
	AnswerTab             string
	MaintenanceStorages   map[int64]bool
	SystemEvents          []SystemEvent
	SystemErrorCount      int
	SystemResolvableCount int
	SystemSev             string
	SystemCat             string
	SystemEventError      string
	Editor                *editorView
	Journal               *journalView
	Wiki                  *wikiView
	Machine               *machineCard
	MachineLocalBoot      *machineLocalBootState
	MachineInstallReport     *boot.InstallReportRecord
	MailReportAvailable      bool
	MailReportDefaultTo      string
	MailReportModeLabel      string
	DeviceAPIEnabled         bool
	MachineInstallReports    []boot.InstallReportSummary
	MachineOSDrivers         *machineOSDriversSummary
	MachineOSDriverPackLinks map[string]machineOSDriverPackLink
	PrevInstallReportsCount  int
	HardwareChanges          []MachineHardwareChange
	HardwareChangeCategories []hardwareHistoryCategoryFilter
	HasHardwareHistoryTab    bool
	HardwareBaselineAt       *time.Time
	HardwareBaselineOS       string
	AttentionPolicy          MachineAttentionPolicy
	MachineTab               string
	MachineList           *machineList
	MacRuleList           *macRuleList
	MachineImport         *machineImportPlan
	PostScripts           *postScriptsPageData
	Software              *softwarePageData
	SoftwareNew           *softwareNewPageData
	SoftwareDetail        *softwareDetailPageData
	Info                  requestContext
	CSRF                  string
	Lang                  string
	Message               string
	Error                 string
	PasswordPolicy        PasswordPolicy
	FileServer            fileServerView
	DataRoot              *localstorage.DataRootState
	RelocateInfo          *agent.DataRelocateInfo
	Integrations          IntegrationsView
	LDAPEnabled           bool
	KeycloakEnabled       bool
	Username              string
	TOTPUnusedCodes       int
	TOTPRequired          bool
	TOTPConfigured        bool
	TOTPTrustedBrowsers   int
	TOTPThisBrowser       bool
	SystemTime            *systemTimeView
	SystemTimeError       string
	WebPort               *webPortView
	SystemUpdateEnabled   bool
	NowTime               time.Time
	BootStatus            string
	AgentStatus           string
	BootOK                bool
	AgentOK               bool
	EventError            string
	Events                []boot.Event
	EventsHasMore         bool
	EventsNextTime        string
	EventsNextID          int64
	EventsNextOffset      int
	Audit                 []AuditEvent
	Users                 []User
	Network               network.Config
	OldNetwork            network.Config
	UplinkInterfaces      []UplinkInterface
	Confirmation          string
	HasNetwork            bool
	Versions              []menuVersionRow
	VersionsCount         int
	CanClearMenuHistory   bool
	MenuClearConfirmSHA   string
	Draft                 MenuDraft
	DraftRows             []menuDraftRow
	Changes               []MenuChange
	Installations         []installationRow
	PackageChoices        []packageChoice
	BootProfileChoices    []bootProfileChoice
	SelectedBootKind         string
	MemtestSecureBootActive  bool
	MemtestSecureBootSubject string
	EditInstallationID    int64
	EditInstallation      *installationEditorActions
	DuplicateFrom         *installationDuplicateSource
	Form                  url.Values
	Query                 string
	Tab                   string
	Sort                  string
	Dir                   string
	PkgSort               string
	PkgDir                string
	ReturnTo              string
	MACFilter             string
	Machines              []machineRow
	Sessions              []bootSession
	Now                   *nowView
	Preview               *menuPreview
	InstallCounts         map[string]int
	ImageCounts           map[string]int
	ImageTab              string
	ImageTabCounts        map[string]int
	HasAnyISOImages       bool
	HasAnyBootWIMImages   bool
	HasAnyInstallWIMImages bool
	BootWIMImages          []bootWIMRow
	InstallWIMImages       []installWIMRow
	WindowsBootOptions     []bootWIMOption
	WindowsInstallOptions  []installWIMOption
	SearchResults         []searchResult
	SessionIndex          int
	DHCPEvents            []agent.DHCPEvent
	DHCPError             string
	AnswerFileUsage       answerFileUsage
	ActiveVersion         int64
	ImageError            string
	Recovery              *agent.RecoveryStatus
	RecoveryError         string
	RecoveryMinutes       int
	RescanSettings        *images.CatalogSettings
	RescanMinutes         int
	HashIndexEnabled      bool
	HashIndexRateMBps     int
	ImageInspectStatus    ImageInspectSnapshot
	Storages              []images.Storage
	ISOImages             []imageRow
	WindowsProfiles       []WindowsProfile
	WindowsAnswerVariants []WindowsAnswerVariant
	DriverPackages        []DriverPackage
	DriverUsage           driverUsage
	DriverConfigs         []DriverConfig
	ActiveTab              string
	OSDriverPacks          []OSDriverPack
	SoftwarePackages       []SoftwarePackage
	SoftwareBundles        []SoftwareBundle
	SelectedSoftwareItems  []InstallationSoftwareItem
	SoftwareCatalogJSON    string
	OSDriverPack           OSDriverPack
	OSDriverUsage          map[int64]OSDriverPackUsage
	OSDriverStats          map[string]OSDriverPackStatView
	OSDriverPackStat       OSDriverPackStatView
	DriverPackageEdited    map[string]ResourceEdit
	OSDriverEdited         map[int64]ResourceEdit
	OSDriversHasFiles      bool
	KnownMachineModels     []KnownMachineModel
	KnownMachineModelsJSON string
	InstallationHistory   *InstallationHistoryPage
	Metrics               SystemSnapshot
	StorageSpace          *storageSpaceView
	SecureBoot            *secureBootView
	catalogCache          *images.Catalog
}

func storageKindLabel(kind string) string {
	switch kind {
	case "smb":
		return "SMB"
	case "nfs":
		return "NFS"
	case "mounted":
		return "Смонтированный каталог"
	default:
		return "Локальный каталог"
	}
}

func storageKindDisplay(kind, nfsVersion string) string {
	switch kind {
	case "nfs":
		switch nfsVersion {
		case "4.1":
			return "NFSv4.1"
		case "3":
			return "NFSv3"
		default:
			return "NFS"
		}
	case "smb":
		return "SMB"
	case "local_dir":
		return "Локальная папка"
	case "mounted":
		return "Смонтированный каталог"
	default:
		return "Локальный каталог"
	}
}

func storageStateLabel(state string) string {
	switch state {
	case "ready":
		return "Доступно"
	case "scanning":
		return "Сканирование"
	case "unavailable":
		return "Недоступно"
	default:
		return "Не проверено"
	}
}

//go:embed templates
var templateFS embed.FS

// pagesByLanguage holds the admin templates parsed once per interface
// language, with t and lang bound to that language.
var pagesByLanguage = map[string]*template.Template{langRU: parsePages(langRU), langEN: parsePages(langEN)}

func parsePages(lang string) *template.Template {
	return template.Must(template.New("pages").Funcs(template.FuncMap{
		"storageKind":        storageKindLabel,
		"storageKindDisplay": storageKindDisplay,
		"storageState":       storageStateLabel,
		"roleLabel":          roleLabel,
		"roleDescription":    roleDescription,
		"t":                  func(text string) string { return translate(lang, text) },
		"codeEditorI18N":     func() string { return codeEditorI18NJSON(lang) },
		"lang":               func() string { return lang },
		"theme":              normalizeTheme,
		"nav":                navigationWithBadges,
		"subnav":             subnav,
		"formHas": func(form url.Values, key, value string) bool {
			for _, v := range form[key] {
				if v == value {
					return true
				}
			}
			return false
		},
		"dhcpKind":            dhcpKindLabel,
		"sysEventSev":         systemEventSeverityLabel,
		"sysEventCat":         systemEventCategoryLabel,
		"sysEventLinkLabel":   systemEventLinkLabel,
		"machineStage":        machineStageLabel,
		"machineCol":          machineCol,
		"hwView":              func(hw *boot.InstallReportHardware, threshold ...int) *machineHardwareView { return buildHardwareView(hw, lang, threshold...) },
		"hwHasData":           func(hw *boot.InstallReportHardware) bool { return !hw.IsEmpty() },
		"hwDiffLabel":         func(field string) string { return hardwareDiffFieldLabel(field, lang) },
		"osDriverPackLink": func(links map[string]machineOSDriverPackLink, raw string) machineOSDriverPackLink {
			return lookupOSDriverPackLink(links, raw)
		},
		"machineImportFields": func() []string { return []string{"name", "manufacturer", "product", "note"} },
		"deref":               func(v *bool) bool { return v != nil && *v },
		"dict": func(kv ...any) map[string]any {
			m := make(map[string]any, len(kv)/2)
			for i := 0; i+1 < len(kv); i += 2 {
				m[kv[i].(string)] = kv[i+1]
			}
			return m
		},
		"add":             func(a, b int) int { return a + b },
		"add1":            func(i int) int { return i + 1 },
		"list":            func(s ...string) []string { return s },
		"joinLines":       func(s []string) string { return strings.Join(s, "\n") },
		"fmtInt64":        func(v int64) string { return strconv.FormatInt(v, 10) },
		"filterList":             installationFilters,
		"imageFilterList":        imageFilters,
		"bootImageFilterList":    bootImageFilters,
		"installImageFilterList": installImageFilters,
		"indexCount":             func(n int) string { return indexCountLabel(lang, n) },
		"size":            func(n int64) string { return humanSize(lang, n) },
		"sizeU":           func(n uint64) string { return humanSize(lang, int64(n)) },
		"sharePct":        func(part, total int64) string { return formatSharePct(lang, part, total) },
		"clampPercent":    func(p int) int { return min(max(p, 0), 100) },
		"queuePos":        func(i int) int { return i + 1 },
		"hasEnoughSpace":  func(free, size int64) bool { return free >= size+(512<<20) },
		"arch":            isoArch,
		"usedPercent":     usedPercent,
		"usedBytes":       func(total, free int64) int64 { return max(total-free, 0) },
		"join":            joinStrings,
		"shortSHA":        shortSHA,
		"jsonAttr": func(v any) string {
			b, err := json.Marshal(v)
			if err != nil {
				return "{}"
			}
			return string(b)
		},
		"answerCheckSummary":     answerCheckCellSummary,
		"answerCheckMap":         answerCheckProfileMap,
		"readyWindowsAnswers":    filterReadyWindowsAnswers,
		"validatedUbuntuAnswers": filterValidatedUbuntuAutoinstalls,
		"linuxTemplatesJSON":     linuxTemplatesJSON,
		"bootChoicesForPage":     filterBootChoicesForPage,
		"isoBootChoices":         filterISOBootChoices,
		"isoChoiceCategory":      isoChoiceCategory,
		"isoChoiceTypeLabel":     isoChoiceTypeLabel,
		"wimBootChoices":         filterWIMBootChoices,
		"customWinPEBootChoices": filterCustomWinPEBootChoices,
		"selectedBootOption":     findSelectedBootWIMOption,
		"selectedInstallOption":  findSelectedInstallWIMOption,
		"stepMoreCount": func(total, limit int) int {
			if total > limit {
				return total - limit
			}
			return 0
		},
		"compatResult":         EvaluateWindowsAnswerCompatibility,
		"compatSummaryText":    func(c CompatibilityResult) string { return compatSummaryLabel(lang, c) },
		"selectedAnswerCompat": selectedAnswerCompatibility,
		"chipText":             func(s string) string { return chipText(lang, s) },
		"passwordState": func(u User, pol PasswordPolicy, now time.Time) PasswordState {
			if now.IsZero() {
				now = time.Now()
			}
			return EvaluatePasswordState(u, pol, now)
		},
		"passwordStatusLabel": func(st PasswordState) string { return formatPasswordStatusLabel(lang, st) },
		"passwordRuleLabel":   func(u User, pol PasswordPolicy) string { return formatPasswordRuleLabel(lang, u, pol) },
		"passwordWarnMessage": func(st PasswordState) string { return formatPasswordWarnMessage(lang, st) },
		"formatLocalDate": func(t time.Time) string {
			if t.IsZero() {
				return "—"
			}
			return t.In(serverLocation()).Format("02.01.2006")
		},
		"formatLocalDateTime": func(t time.Time) string {
			if t.IsZero() {
				return "—"
			}
			return t.In(serverLocation()).Format("02.01.2006 15:04")
		},
		"formatTimeRFC3339": formatInstallationTimeRFC3339,
		"installationChangeView": func(ch InstallationChange) installationChangeView {
			return buildInstallationChangeView(lang, ch)
		},
		"isWikiPath": func(p string) bool {
			return p == "/wiki" || strings.HasPrefix(p, "/wiki/")
		},
	}).ParseFS(templateFS, "templates/*.html"))
}

func compatSummaryLabel(lang string, c CompatibilityResult) string {
	translateAll := func(items []string) string {
		out := make([]string, 0, len(items))
		for _, item := range items {
			out = append(out, translate(lang, item))
		}
		return strings.Join(out, "; ")
	}
	switch c.Status {
	case "incompatible":
		return translateAll(c.Errors)
	case "warning":
		return translateAll(c.Warnings)
	}
	return translate(lang, c.MatchedSummary)
}

func selectedAnswerCompatibility(form url.Values, list []WindowsAnswerVariant, wim agent.WindowsWIMInfo) CompatibilityResult {
	if form == nil || !wim.Known {
		return CompatibilityResult{}
	}
	raw := form.Get("answer_id")
	if raw == "" || raw == "0" {
		return CompatibilityResult{}
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return CompatibilityResult{}
	}
	for _, a := range list {
		if a.ID == id && a.State == "ready" {
			return EvaluateWindowsAnswerCompatibility(a.Target, wim)
		}
	}
	return CompatibilityResult{}
}

func chipText(lang, s string) string {
	return translate(lang, s)
}

type answerCheckSummary struct {
	Known     bool
	Visible   []AnswerCheck
	MoreCount int
}

func answerCheckCellSummary(known bool, single AnswerCheck, byProfile []AnswerCheck) answerCheckSummary {
	if !known {
		return answerCheckSummary{}
	}
	list := byProfile
	if len(list) == 0 && single.ID > 0 {
		list = []AnswerCheck{single}
	}
	const maxVisible = 3
	if len(list) > maxVisible {
		return answerCheckSummary{Known: true, Visible: list[:maxVisible], MoreCount: len(list) - maxVisible}
	}
	return answerCheckSummary{Known: true, Visible: list}
}

func answerCheckProfileMap(all map[int64][]AnswerCheck, answerID int64) map[string]AnswerCheck {
	checks := all[answerID]
	if len(checks) == 0 {
		return nil
	}
	out := make(map[string]AnswerCheck, len(checks))
	for _, c := range checks {
		if c.WindowsProfileID > 0 {
			out[strconv.FormatInt(c.WindowsProfileID, 10)] = c
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func filterReadyWindowsAnswers(list []WindowsAnswerVariant) []WindowsAnswerVariant {
	var out []WindowsAnswerVariant
	for _, item := range list {
		if item.State == "ready" {
			out = append(out, item)
		}
	}
	return out
}

func filterValidatedUbuntuAutoinstalls(list []UbuntuAutoinstallSummary) []UbuntuAutoinstallSummary {
	var out []UbuntuAutoinstallSummary
	for _, item := range list {
		if item.State == "validated" {
			out = append(out, item)
		}
	}
	return out
}

func filterBootChoicesForPage(list []bootProfileChoice, editID int64, selected string) []bootProfileChoice {
	if editID == 0 {
		return list
	}
	var out []bootProfileChoice
	for _, item := range list {
		if item.Value == selected {
			out = append(out, item)
		}
	}
	return out
}

func shortSHA(s string) string {
	if len(s) <= 8 {
		return s
	}
	return s[:4] + "…" + s[len(s)-4:]
}

func render(w http.ResponseWriter, name string, data pageData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var out bytes.Buffer
	lang := normalizeLanguage(data.Lang)
	if data.Lang == "" {
		lang = normalizeLanguage(data.Info.User.Language)
	}
	for _, field := range []*string{&data.Message, &data.Error, &data.ImageError, &data.EventError, &data.BootStatus, &data.AgentStatus, &data.DHCPError} {
		*field = translate(lang, *field)
	}
	if err := pagesByLanguage[lang].ExecuteTemplate(&out, name, data); err != nil {
		http.Error(w, translate(lang, "Ошибка отображения страницы"), 500)
		return
	}
	_, _ = w.Write(out.Bytes())
}

func roleLabel(role string) string {
	switch role {
	case "admin":
		return "Администратор"
	case "operator":
		return "Оператор"
	case "observer":
		return "Наблюдатель"
	default:
		return role
	}
}

func roleDescription(role string) string {
	switch role {
	case "admin":
		return "Все действия, включая сеть, пользователей и роли"
	case "operator":
		return "Импорт, подготовка и публикация образов; просмотр служб и загрузок"
	case "observer":
		return "Только просмотр состояния, каталога и журналов"
	default:
		return ""
	}
}

// humanSize writes a file size in gigabytes or megabytes, with the decimal
// separator of the interface language.
func humanSize(lang string, n int64) string {
	if n <= 0 {
		return "—"
	}
	value, unit := float64(n)/(1<<30), "ГБ"
	switch {
	case n >= 1<<40:
		value, unit = float64(n)/(1<<40), "ТБ"
	case n < 1<<20:
		value, unit = float64(n)/(1<<10), "КБ"
	case n < 1<<30:
		value, unit = float64(n)/(1<<20), "МБ"
	}
	text := strconv.FormatFloat(value, 'f', 1, 64)
	if lang != langEN {
		text = strings.Replace(text, ".", ",", 1)
	}
	return text + " " + translate(lang, unit)
}

func usedPercent(total, free int64) int {
	if total <= 0 {
		return 0
	}
	return int(min(max((total-free)*100/total, 0), 100))
}

// isoArch names the architecture an ISO file name says it is for.
func isoArch(name string) string {
	if strings.Contains(strings.ToLower(path.Base(name)), "arm64") {
		return "arm64"
	}
	return "x64"
}

// SortCol creates a TableColumn for a sortable table header.
func (p pageData) SortCol(targetCol, label, defaultDir string) TableColumn {
	params := url.Values{}
	if p.ImageTab != "" && p.ImageTab != "iso" {
		params.Set("tab", p.ImageTab)
	} else if p.ActiveTab == "os" {
		params.Set("tab", "os")
	}
	if p.Query != "" {
		params.Set("q", p.Query)
	}
	if p.Tab != "" {
		params.Set("show", p.Tab)
	}
	if p.PkgSort != "" {
		params.Set("pkg_sort", p.PkgSort)
		if p.PkgDir != "" {
			params.Set("pkg_dir", p.PkgDir)
		}
	}
	baseURL := p.Info.Path
	if baseURL == "" {
		baseURL = "/"
	}
	return MakeSortCol(baseURL, p.Sort, p.Dir, targetCol, label, defaultDir, params)
}

// PkgSortCol creates a TableColumn for the WinPE driver packages table on /drivers.
func (p pageData) PkgSortCol(targetCol, label, defaultDir string) TableColumn {
	params := url.Values{}
	if p.Query != "" {
		params.Set("q", p.Query)
	}
	if p.Sort != "" {
		params.Set("sort", p.Sort)
		if p.Dir != "" {
			params.Set("dir", p.Dir)
		}
	}
	baseURL := p.Info.Path
	if baseURL == "" {
		baseURL = "/"
	}
	return MakeSortColWithKeys(baseURL, "pkg_sort", "pkg_dir", p.PkgSort, p.PkgDir, targetCol, label, defaultDir, params)
}
