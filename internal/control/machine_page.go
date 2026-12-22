package control

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"omb/internal/agent"
	"omb/internal/boot"
)

var macAddress = regexp.MustCompile(`^[0-9a-f]{2}(:[0-9a-f]{2}){5}$`)

func installCompleteInstallationKey(rawPath string) string {
	u, err := url.Parse(rawPath)
	if err != nil {
		return ""
	}
	id := strings.TrimSpace(u.Query().Get("installation"))
	if id == "" || id == "0" {
		return ""
	}
	if n, err := strconv.ParseInt(id, 10, 64); err != nil || n <= 0 {
		return ""
	}
	return "install_" + id
}

func formatInstallCompleteDetail(rawPath string) string {
	u, err := url.Parse(rawPath)
	if err != nil {
		return ""
	}
	q := u.Query()
	var parts []string
	switch strings.ToLower(strings.TrimSpace(q.Get("os"))) {
	case "windows":
		parts = append(parts, "Windows")
	case "ubuntu":
		parts = append(parts, "Ubuntu")
	}
	if host := strings.TrimSpace(q.Get("host")); host != "" {
		parts = append(parts, host)
	}
	if serial := strings.TrimSpace(q.Get("serial")); serial != "" {
		parts = append(parts, "S/N "+serial)
	}
	return strings.Join(parts, " · ")
}

// bootSessionGap separates two boots of the same machine: a pause this long
// between its requests starts a new attempt.
const bootSessionGap = 10 * time.Minute

// machineStep is one line of a machine's boot timeline.
type machineStep struct {
	At     time.Time
	Stage  string // DHCP, TFTP, iPXE, Меню, Выбор, Файлы
	Text   string
	Raw    string
	Failed bool
	Bytes  int64 // bytes sent or read, shown after the text
	Size   int64 // with Bytes: the whole file
	// problem marks a boot file this step failed to deliver.
	problem string

	bootWIM         bool
	osDHCP          bool
	ubuntuStage     string
	ubuntuDetail    string
	localBootMode   string
	installComplete bool
	installKey      string
}

// bootSession is one boot attempt of a machine: its steps in time order and
// how far it got.
type bootSession struct {
	Start, End   time.Time
	Steps        []machineStep
	Choice       string
	Outcome      string // loader_failed, loader_rejected, dhcp_only, loader, menu, choice, files, stuck, winpe, winpe_left, copy, copy_broken, copied, ubuntu_install, ubuntu_done, ubuntu_failed
	CopyRead     int64  // install image read by Setup
	Problem      string // with files_failed: "missing:boot.wim" or "cut:boot.wim"
	UbuntuDetail string // detail/error reported by Ubuntu Subiquity/Curtin
	// Download is the boot file being sent now; only the latest boot has it.
	Download    *boot.Transfer
	bootWIMAt   time.Time
	bootEnd     time.Time
	stage       string
	ubuntuPhase string
	menuCount   int
}

type machineSummaryMeta struct {
	IP       string
	Firmware string
	LastSeen time.Time
	Boots    int
}

// OutcomeLabel names where the attempt stopped, in words.
func (b bootSession) OutcomeLabel() string {
	switch b.Outcome {
	case "loader_failed":
		return "Загрузчик не получен"
	case "loader_rejected":
		return "Прошивка отклонила загрузчик"
	case "dhcp_only":
		return "Дальше DHCP не видно"
	case "loader":
		return "Загрузчик получен, меню не запрошено"
	case "menu":
		return "Остановилась в меню"
	case "choice":
		return "Установка выбрана, загрузка файлов не началась"
	case "stuck":
		return "Застрял в WinPE: нет подключения к установщику"
	case "winpe":
		return "WinPE подключился к установщику"
	case "winpe_left":
		return "Установщик отключился до копирования"
	case "copy":
		return "Копирует Windows"
	case "copied":
		return "Файлы скопированы, перезагрузка"
	case "copy_broken":
		return "Связь прервалась во время копирования"
	case "files_failed":
		return "Файл установки не получен"
	case "ubuntu_install":
		return "Устанавливается Ubuntu"
	case "ubuntu_done":
		return "Ubuntu установлена, перезагрузка"
	case "install_complete":
		return "ОС установлена"
	case "ubuntu_failed":
		return "Ошибка установки Ubuntu"
	case "local_boot":
		return "Загрузка с диска"
	}
	return "Получила файлы установки"
}

// ProblemText says how a boot file failed; ProblemFile names it.
func (b bootSession) ProblemText() string { return problemText(b.Problem) }

func (b bootSession) ProblemFile() string { return problemFile(b.Problem) }

// OK reports whether the attempt reached the installation files.
func (b bootSession) OK() bool {
	switch b.Outcome {
	case "files", "winpe", "copy", "copied", "ubuntu_install", "ubuntu_done", "install_complete", "local_boot":
		return true
	}
	return false
}

// Failed reports whether the attempt hit an error rather than just stopping.
func (b bootSession) Failed() bool {
	return b.Outcome == "loader_failed" || b.Outcome == "loader_rejected" || b.Outcome == "files_failed" || b.Outcome == "stuck" || b.Outcome == "winpe_left" || b.Outcome == "copy_broken" || b.Outcome == "ubuntu_failed"
}

// Installing reports whether Setup took over, after which the machine no
// longer reports itself.
func (b bootSession) Installing() bool {
	return b.Outcome == "winpe" || b.Outcome == "copy" || b.Outcome == "copied" || b.Outcome == "ubuntu_install" || b.Outcome == "ubuntu_done"
}

// machineSessions builds the boot attempts of one MAC from the HTTP and
// DHCP/TFTP journals, newest first. names maps menu keys to titles.
func machineSessions(mac string, httpEvents []boot.Event, dhcp []agent.DHCPEvent, names map[string]string) []bootSession {
	return machineSessionsWith(mac, httpEvents, dhcp, installLog{}, names, time.Now())
}

// machineSessionsWith also places the machine's install-share moments in the
// boot they followed.
func machineSessionsWith(mac string, httpEvents []boot.Event, dhcp []agent.DHCPEvent, install installLog, names map[string]string, now time.Time) []bootSession {
	resolvedDHCP := resolveDHCPMACs(dhcp, httpEvents)
	osDHCP := markOSDHCP(resolvedDHCP)
	var macDHCP []agent.DHCPEvent
	var macOSDHCP []bool
	for i, e := range resolvedDHCP {
		if e.MAC == mac {
			macDHCP = append(macDHCP, e)
			macOSDHCP = append(macOSDHCP, osDHCP[i])
		}
	}
	var macHTTP []boot.Event
	for _, e := range httpEvents {
		if e.MAC == mac {
			macHTTP = append(macHTTP, e)
		}
	}
	var macInstall []installEvent
	for _, e := range install.Events {
		if e.MAC == mac {
			macInstall = append(macInstall, e)
		}
	}
	sessions, _ := buildMachineSessionsForMAC(macHTTP, macDHCP, macOSDHCP, macInstall, install.Known, install.Since, names, now)
	return sessions
}

// buildMachineSessionsForMAC is the single source of truth for turning one
// machine's DHCP/TFTP, HTTP and install-share events into chronological boot
// sessions (returned newest first) and summary metadata for machineRowsWith.
func buildMachineSessionsForMAC(httpEvents []boot.Event, dhcp []agent.DHCPEvent, osDHCP []bool, installEvents []installEvent, installKnown bool, installSince time.Time, names map[string]string, now time.Time) ([]bootSession, machineSummaryMeta) {
	var steps []machineStep
	var installCompleteSteps []machineStep
	var meta machineSummaryMeta
	var lastIPAt, lastFirmwareAt, firstOSDHCPAt time.Time
	recordIP := func(at time.Time, ip string) {
		if ip != "" && !at.Before(lastIPAt) {
			lastIPAt = at
			meta.IP = ip
		}
	}
	recordFirmware := func(at time.Time, fw string) {
		if fw != "" && !at.Before(lastFirmwareAt) {
			lastFirmwareAt = at
			meta.Firmware = fw
		}
	}
	recordSeen := func(at time.Time) {
		if at.After(meta.LastSeen) {
			meta.LastSeen = at
		}
	}
	type choice struct {
		at  time.Time
		key string
	}
	var choices []choice
	for i, e := range dhcp {
		isOS := i < len(osDHCP) && osDHCP[i]
		recordIP(e.At, e.IP)
		if isOS {
			if firstOSDHCPAt.IsZero() || e.At.Before(firstOSDHCPAt) {
				firstOSDHCPAt = e.At
			}
		} else {
			recordSeen(e.At)
		}
		step := machineStep{At: e.At, Stage: "DHCP", Text: dhcpKindLabel(e.Kind), Raw: strings.TrimSpace(e.IP + " " + e.Detail), osDHCP: isOS}
		switch e.Kind {
		case "tftp-sent":
			if isAutoexecFile(e.Detail) {
				step.Stage, step.Text, step.Raw = "iPXE", "iPXE взял настройки сети прошивки", e.Detail
			} else {
				step.Stage, step.Text, step.Raw = "TFTP", "Загрузчик отдан", e.Detail
				recordFirmware(e.At, firmwareOf(e.Detail))
			}
		case "tftp-failed":
			if isAutoexecFile(e.Detail) {
				step.Stage, step.Text, step.Raw, step.Failed = "iPXE", "Стартовый скрипт iPXE не отдан", e.Detail, true
			} else {
				step.Stage, step.Text, step.Raw, step.Failed = "TFTP", "Загрузчик не отдан", e.Detail, true
				recordFirmware(e.At, firmwareOf(e.Detail))
			}
		}
		steps = append(steps, step)
	}
	for _, e := range httpEvents {
		if e.Kind == "hello" {
			text := "Машина сообщила о себе"
			if manufacturer, product, version, _, serial, _, ok := helloDetails(e); ok {
				raw := strings.TrimSpace(strings.Join([]string{manufacturer, product}, " "))
				if version != "" && !strings.EqualFold(version, product) {
					raw = strings.TrimSpace(raw + " (" + version + ")")
				}
				if serial != "" {
					raw += " · " + serial
				}
				steps = append(steps, machineStep{At: e.At, Stage: "iPXE", Text: text, Raw: raw})
			}
			continue
		}
		if e.Kind == "os_drivers" {
			_, rawQ, _ := strings.Cut(e.Path, "?")
			if q, err := url.ParseQuery(rawQ); err == nil {
				if packs := strings.TrimSpace(q.Get("packs")); packs != "" {
					steps = append(steps, machineStep{At: e.At, Stage: "WinPE", Text: "Подобраны драйверы ОС", Raw: packs})
				}
			}
			continue
		}
		if e.Kind == "os_drivers_run" {
			_, rawQ, _ := strings.Cut(e.Path, "?")
			if q, err := url.ParseQuery(rawQ); err == nil {
				pack := strings.TrimSpace(q.Get("pack"))
				status := strings.ToLower(strings.TrimSpace(q.Get("status")))
				code := strings.TrimSpace(q.Get("code"))
				if pack != "" {
					step := machineStep{At: e.At, Stage: "WinPE"}
					switch status {
					case "ok":
						step.Text = "Драйверы ОС установлены"
						step.Raw = pack + " · OK"
					case "missing":
						step.Text = "Папка драйверов ОС не найдена"
						step.Raw = pack
						step.Failed = true
					default:
						step.Text = "Ошибка установки драйверов ОС"
						if code != "" {
							step.Raw = pack + " · exit " + code
						} else {
							step.Raw = pack
						}
						step.Failed = true
					}
					steps = append(steps, step)
				}
			}
			continue
		}
		ip := eventIP(e.RemoteAddr)
		if e.Kind == "ubuntu_install" {
			if info, ok := parseUbuntuReportEvent(e); ok {
				recordIP(e.At, ip)
				recordSeen(e.At)
				steps = append(steps, ubuntuStep(e, info))
			}
			continue
		}
		if e.Kind == "local_boot" {
			recordIP(e.At, ip)
			recordSeen(e.At)
			mode := parseLocalBootEventMode(e)
			step := machineStep{At: e.At, Stage: "Диск", Text: "Загрузка с диска (пауза)", localBootMode: "pause"}
			switch mode {
			case "disk":
				step.Text = "Загрузка с диска (сразу)"
				step.localBootMode = "disk"
			case "menu_key":
				step.Stage = "Меню"
				step.Text = "Меню по клавише M"
				step.localBootMode = "menu_key"
			case "expired":
				step.Stage = "Меню"
				step.Text = "Окно загрузки с диска истекло — показано меню"
				step.localBootMode = "expired"
			}
			steps = append(steps, step)
			continue
		}
		if e.Kind == "software" {
			recordIP(e.At, ip)
			recordSeen(e.At)
			if fileProblem(e) != "" {
				installCompleteSteps = append(installCompleteSteps, machineStep{
					At:     e.At,
					Stage:  "ПО",
					Text:   "Ошибка загрузки файла ПО",
					Raw:    fileName(e.Path),
					Failed: true,
				})
			}
			continue
		}
		if e.Kind == "software_run" {
			recordIP(e.At, ip)
			recordSeen(e.At)
			_, rawQ, _ := strings.Cut(e.Path, "?")
			if q, err := url.ParseQuery(rawQ); err == nil {
				slug := strings.TrimSpace(q.Get("slug"))
				label := strings.TrimSpace(q.Get("name"))
				if label == "" {
					label = slug
				}
				status := strings.ToLower(strings.TrimSpace(q.Get("status")))
				code := strings.TrimSpace(q.Get("code"))
				if label != "" {
					step := machineStep{
						At:         e.At,
						Stage:      "ПО",
						installKey: installCompleteInstallationKey(e.Path),
					}
					switch status {
					case "installed":
						step.Text = "Пакет ПО установлен"
						if code != "" {
							step.Raw = label + " · exit " + code
						} else {
							step.Raw = label
						}
					case "copied":
						step.Text = "Файлы ПО скопированы"
						step.Raw = label
					case "staged_for_user":
						step.Text = "ПО подготовлено для входа"
						step.Raw = label
					default:
						step.Text = "Ошибка установки ПО"
						if code != "" {
							step.Raw = label + " · exit " + code
						} else {
							step.Raw = label
						}
						step.Failed = true
					}
					installCompleteSteps = append(installCompleteSteps, step)
				}
			}
			continue
		}
		if e.Kind == "install_complete" {
			recordIP(e.At, ip)
			recordSeen(e.At)
			detail := formatInstallCompleteDetail(e.Path)
			installCompleteSteps = append(installCompleteSteps, machineStep{
				At:              e.At,
				Stage:           "Установка",
				Text:            "Первый запуск ОС подтверждён",
				Raw:             detail,
				installComplete: true,
				installKey:      installCompleteInstallationKey(e.Path),
			})
			continue
		}
		key := choiceKey(e)
		if e.Kind == "choice" && key == "" {
			continue
		}
		recordIP(e.At, ip)
		recordSeen(e.At)
		problem := fileProblem(e)
		step := machineStep{At: e.At, Stage: "Файлы", Text: "Файл загрузки", Raw: e.Path, bootWIM: isBootWIM(e) && problem == "", Size: e.Size, Bytes: e.Bytes}
		switch problem {
		case "missing":
			step.Text, step.Failed, step.problem = "Файл не найден", true, "missing:"+fileName(e.Path)
		case "cut":
			step.Text, step.Failed, step.problem = "Передача прервалась", true, "cut:"+fileName(e.Path)
		}
		switch {
		case e.Kind == "menu":
			step.Stage, step.Text = "Меню", "Показано меню"
		case key != "":
			title := names[key]
			if title == "" {
				title = key
			}
			step.Stage = "Выбор"
			step.installKey = key
			if problem == "" {
				step.Text = title
			}
			choices = append(choices, choice{e.At, title})
		}
		steps = append(steps, step)
	}
	sort.SliceStable(steps, func(i, j int) bool { return steps[i].At.Before(steps[j].At) })
	var sessions []bootSession
	var progress bootProgress
	for _, step := range steps {
		if step.ubuntuStage != "" {
			if len(sessions) == 0 {
				sessions = append(sessions, bootSession{Start: step.At, bootEnd: step.At})
				progress = bootProgress{}
			}
			progress.addUbuntu(step.ubuntuStage)
			current := &sessions[len(sessions)-1]
			current.Steps = append(current.Steps, step)
			current.End = step.At
			current.bootEnd = step.At
			continue
		}
		if step.installComplete {
			if len(sessions) == 0 {
				sessions = append(sessions, bootSession{Start: step.At, bootEnd: step.At})
				progress = bootProgress{}
			}
			progress.addInstallComplete()
			current := &sessions[len(sessions)-1]
			current.Steps = append(current.Steps, step)
			current.End = step.At
			current.bootEnd = step.At
			continue
		}
		if step.osDHCP {
			// A named DHCP lease comes from a running OS or installer (such as
			// WinPE minint-*). Keep it inside an active boot that already
			// fetched boot files for diagnostics, but never open a new PXE
			// session or advance bootEnd for bootSessionGap.
			if len(sessions) > 0 && progress.files && step.At.Sub(sessions[len(sessions)-1].bootEnd) <= bootSessionGap {
				current := &sessions[len(sessions)-1]
				current.Steps = append(current.Steps, step)
				if step.At.After(current.End) {
					current.End = step.At
				}
			}
			continue
		}
		stage := stepStage(step)
		if len(sessions) == 0 || step.At.Sub(sessions[len(sessions)-1].bootEnd) > bootSessionGap || progress.restartedBy(stage) {
			sessions = append(sessions, bootSession{Start: step.At, bootEnd: step.At})
			progress = bootProgress{}
		}
		progress.add(stage)
		current := &sessions[len(sessions)-1]
		current.Steps = append(current.Steps, step)
		current.End = step.At
		current.bootEnd = step.At
		if step.bootWIM {
			current.bootWIMAt = step.At
		}
	}
	// Setup can run long after the last boot request, so share moments join
	// the latest boot that started before them instead of opening a new one.
	installState := make([]int, len(sessions))
	for _, e := range installEvents {
		recordSeen(e.At)
		if len(sessions) == 0 {
			sessions = append(sessions, bootSession{Start: e.Started, End: e.At, bootEnd: e.At})
			installState = append(installState, 0)
		}
		// The boot the share session began in, not the one running when
		// Samba last listed it.
		for i := len(sessions) - 1; i >= 0; i-- {
			if !sessions[i].Start.After(e.Started) {
				if e.Kind != "seen" {
					sessions[i].Steps = append(sessions[i].Steps, installStep(e))
				}
				installState[i] = max(installState[i], e.State)
				sessions[i].CopyRead = max(sessions[i].CopyRead, e.Read)
				if e.At.After(sessions[i].End) {
					sessions[i].End = e.At
				}
				break
			}
		}
	}
	// Attach first-boot OS completion reports to the matching installation
	// session rather than intermediate local-boot gate passes after reboot.
	sort.SliceStable(installCompleteSteps, func(a, b int) bool { return installCompleteSteps[a].At.Before(installCompleteSteps[b].At) })
	for _, cs := range installCompleteSteps {
		target := -1
		if cs.installKey != "" {
			for i := len(sessions) - 1; i >= 0; i-- {
				if sessions[i].Start.After(cs.At) {
					continue
				}
				for _, st := range sessions[i].Steps {
					if st.installKey == cs.installKey && !st.installComplete && st.Stage != "ПО" {
						target = i
						break
					}
				}
				if target >= 0 {
					break
				}
			}
		}
		if target < 0 {
			for i := len(sessions) - 1; i >= 0; i-- {
				if sessions[i].Start.After(cs.At) {
					continue
				}
				if installState[i] > 0 || sessionHasInstallActivity(sessions[i]) {
					target = i
					break
				}
			}
		}
		if target < 0 {
			for i := len(sessions) - 1; i >= 0; i-- {
				if !sessions[i].Start.After(cs.At) {
					target = i
					break
				}
			}
		}
		if target < 0 {
			sessions = append(sessions, bootSession{Start: cs.At, End: cs.At, bootEnd: cs.At, Steps: []machineStep{cs}})
			installState = append(installState, 0)
			continue
		}
		sessions[target].Steps = append(sessions[target].Steps, cs)
		if cs.At.After(sessions[target].End) {
			sessions[target].End = cs.At
		}
	}
	for i := range sessions {
		sort.SliceStable(sessions[i].Steps, func(a, b int) bool { return sessions[i].Steps[a].At.Before(sessions[i].Steps[b].At) })
	}
	for i := range sessions {
		session := &sessions[i]
		var progress bootProgress
		var shimAt time.Time
		problems := map[string]string{}
		for j := range session.Steps {
			step := &session.Steps[j]
			if step.Stage == "Файлы" {
				// The last request for a file decides: a retry that worked
				// clears the earlier failure.
				problems[fileName(step.Raw)] = step.problem
			}
			switch {
			case step.installComplete:
				progress.addInstallComplete()
			case step.ubuntuStage != "":
				progress.addUbuntu(step.ubuntuStage)
				session.ubuntuPhase = step.ubuntuStage
				if step.ubuntuDetail != "" {
					session.UbuntuDetail = step.ubuntuDetail
				}
			case step.Stage == "Установка":
				// counted from the share sessions below
			case step.problem != "":
				progress.add("files")
			case step.Stage == "iPXE" && isAutoexecFile(step.Raw):
				if !step.Failed {
					progress.add("ipxe")
				}
			case step.Failed:
				progress.add("loader_failed")
			case step.Stage == "TFTP":
				progress.add(loaderStage(step.Raw))
				if loaderStage(step.Raw) == "loader_shim" {
					shimAt = step.At
				}
			case step.Stage == "DHCP" && progress.loaderSent && !step.osDHCP && !progress.files:
				// iPXE asks for an address itself after the loader.
				step.Stage, step.Text = "iPXE", "iPXE запросил адрес"
				progress.add("pxe")
			case localBootShowsMenu(step.localBootMode):
				progress.add("local_boot_menu")
			case step.localBootMode != "":
				progress.add("local_boot")
			case step.Stage == "Меню":
				progress.add("menu")
				session.menuCount++
			case step.Stage == "Выбор":
				progress.add("choice")
			case step.Stage == "Файлы":
				progress.add("files")
			}
		}
		// A failed transfer followed by a good one is the UEFI shim checking
		// the file size; it is not an error.
		if progress.loaderSent {
			for j := range session.Steps {
				if session.Steps[j].Failed && session.Steps[j].Stage == "TFTP" {
					session.Steps[j].Failed, session.Steps[j].Text = false, "Передача прервана клиентом и повторена"
				}
			}
		}
		if progress.ipxe || progress.menu {
			for j := range session.Steps {
				if session.Steps[j].Failed && session.Steps[j].Stage == "iPXE" && isAutoexecFile(session.Steps[j].Raw) {
					session.Steps[j].Failed, session.Steps[j].Text = false, "Передача прервана клиентом и повторена"
				}
			}
		}
		var failed []string
		for _, problem := range problems {
			if problem != "" {
				failed = append(failed, problem)
			}
		}
		sort.Strings(failed)
		progress.addInstall(installState[i])
		stage := progress.stage()
		if progress.shimOnly() && now.Sub(shimAt) > shimRejectAfter {
			stage = "loader_rejected"
		}
		if stage == "files" && len(failed) > 0 {
			stage, session.Problem = "files_failed", failed[0]
		}
		// Only the latest boot can still be waiting for WinPE.
		if stage == "files" && installKnown && i == len(sessions)-1 && !session.bootWIMAt.IsZero() && session.bootWIMAt.After(installSince) && now.Sub(session.bootWIMAt) > stuckAfter {
			stage = "stuck"
		}
		session.stage = stage
		session.Outcome = map[string]string{"choice": "choice", "files": "files", "files_failed": "files_failed", "stuck": "stuck", "local_boot": "local_boot", "menu": "menu", "ipxe": "loader", "loader": "loader", "loader_failed": "loader_failed", "loader_rejected": "loader_rejected", "pxe": "dhcp_only", "winpe": "winpe", "winpe_left": "winpe_left", "copy_broken": "copy_broken", "copy": "copy", "copied": "copied", "ubuntu_install": "ubuntu_install", "ubuntu_done": "ubuntu_done", "ubuntu_failed": "ubuntu_failed", "install_complete": "install_complete"}[stage]
		// Do not count a gate redirect to local disk (where the menu was never
		// shown to the operator) as a menu boot.
		if stage == "local_boot" {
			session.menuCount = 0
		}
		meta.Boots += session.menuCount
		var chosenAt time.Time
		for _, c := range choices {
			if !c.at.Before(session.Start) && !c.at.After(session.End) && !c.at.Before(chosenAt) {
				chosenAt = c.at
				session.Choice = c.key
			}
		}
	}
	if meta.LastSeen.IsZero() {
		meta.LastSeen = firstOSDHCPAt
	}
	for i, j := 0, len(sessions)-1; i < j; i, j = i+1, j-1 {
		sessions[i], sessions[j] = sessions[j], sessions[i]
	}
	return sessions, meta
}

func sessionHasInstallActivity(s bootSession) bool {
	for _, st := range s.Steps {
		if st.Stage == "Выбор" || st.Stage == "Файлы" || st.Stage == "Установка" || st.ubuntuStage != "" {
			return true
		}
	}
	return false
}

// stepStage classifies a timeline step the way machineRows classifies log
// entries, to tell where a new boot begins.
func stepStage(step machineStep) string {
	switch {
	case step.Stage == "TFTP" && step.Failed:
		return "loader_failed"
	case step.Stage == "TFTP":
		return loaderStage(step.Raw)
	case step.Stage == "iPXE" && isAutoexecFile(step.Raw):
		if step.Failed {
			return ""
		}
		return "ipxe"
	case localBootShowsMenu(step.localBootMode):
		return "local_boot_menu"
	case step.localBootMode != "":
		return "local_boot"
	case step.Stage == "Меню":
		return "menu"
	case step.Stage == "Выбор":
		return "choice"
	case step.Stage == "Файлы":
		return "files"
	case step.Stage == "DHCP":
		return "pxe"
	}
	return ""
}

// filterDHCPByMAC filters DHCP and TFTP events down to the specified MAC address.
func filterDHCPByMAC(dhcp []agent.DHCPEvent, mac string) []agent.DHCPEvent {
	mac = strings.ToLower(mac)
	var out []agent.DHCPEvent
	for _, e := range dhcp {
		if strings.ToLower(e.MAC) == mac {
			out = append(out, e)
		}
	}
	return out
}

// filterDHCPNearHTTPEvents restricts DHCP events on a shared MAC to a ±20 min
// window around this machine's own HTTP events so leases from other physical
// machines sharing the same USB-Ethernet adapter do not pollute the timeline.
func filterDHCPNearHTTPEvents(dhcp []agent.DHCPEvent, httpEvents []boot.Event) []agent.DHCPEvent {
	if len(httpEvents) == 0 {
		return nil
	}
	const window = 20 * time.Minute
	var out []agent.DHCPEvent
	for _, d := range dhcp {
		for _, h := range httpEvents {
			diff := d.At.Sub(h.At)
			if diff < 0 {
				diff = -diff
			}
			if diff <= window {
				out = append(out, d)
				break
			}
		}
	}
	return out
}

// mergeMachineMACFallbackEvents folds in boot_events stored under "mac:<mac>"
// (such as /boot/menu.ipxe requested before /boot/hello and historical asset
// downloads recorded before hardware-key propagation in omb-boot) into the
// machine's hardware-keyed HTTP events. When the MAC is shared across multiple
// physical machines, only fallback events near this machine's own hardware
// events are included so another machine's boots do not leak into the timeline.
func (s *Server) mergeMachineMACFallbackEvents(ctx context.Context, hwEvents []boot.Event, known *MachineInfo, primaryMAC string, sharedMAC bool) []boot.Event {
	if s.Boot == nil {
		return hwEvents
	}
	var macs []string
	seenMAC := map[string]bool{}
	addMAC := func(raw string) {
		if norm, ok := boot.NormalizeMAC(raw); ok && !seenMAC[norm] {
			seenMAC[norm] = true
			macs = append(macs, norm)
		}
	}
	addMAC(primaryMAC)
	if known != nil {
		for _, mm := range known.MACs {
			addMAC(mm.MAC)
		}
	}
	if len(macs) == 0 {
		return hwEvents
	}
	if sharedMAC && len(hwEvents) == 0 {
		return hwEvents
	}
	type eventSig struct {
		atNS   int64
		kind   string
		path   string
		remote string
	}
	seenID := make(map[int64]bool, len(hwEvents))
	seenSig := make(map[eventSig]bool, len(hwEvents))
	merged := make([]boot.Event, 0, len(hwEvents))
	appendUnique := func(ev boot.Event) {
		if ev.ID > 0 {
			if seenID[ev.ID] {
				return
			}
			seenID[ev.ID] = true
		} else {
			sig := eventSig{atNS: ev.At.UnixNano(), kind: ev.Kind, path: ev.Path, remote: ev.RemoteAddr}
			if seenSig[sig] {
				return
			}
			seenSig[sig] = true
		}
		merged = append(merged, ev)
	}
	for _, ev := range hwEvents {
		appendUnique(ev)
	}
	for _, m := range macs {
		fallback, err := s.Boot.EventsPagedByKey(ctx, 500, nil, 0, "mac:"+m)
		if err != nil || len(fallback) == 0 {
			continue
		}
		if sharedMAC {
			fallback = filterMACEventsNearHardware(fallback, hwEvents)
		}
		for _, ev := range fallback {
			appendUnique(ev)
		}
	}
	return merged
}

// filterMACEventsNearHardware keeps only mac-keyed fallback events that occur
// shortly before (up to 2 min, e.g. /boot/menu.ipxe before /boot/hello) or
// after (up to 10 min, e.g. wimboot/boot.wim after /boot/choice) one of this
// machine's own hardware-keyed events.
func filterMACEventsNearHardware(fallback, hwEvents []boot.Event) []boot.Event {
	if len(hwEvents) == 0 || len(fallback) == 0 {
		return nil
	}
	const (
		beforeWindow = 2 * time.Minute
		afterWindow  = 10 * time.Minute
	)
	var out []boot.Event
	for _, f := range fallback {
		for _, h := range hwEvents {
			delta := f.At.Sub(h.At)
			if delta >= -beforeWindow && delta <= afterWindow {
				out = append(out, f)
				break
			}
		}
	}
	return out
}

// machineByMACPage resolves a MAC link (from DHCP logs or /now) to the matching
// machine card, a filtered /machines list when the MAC is shared, or a
// temporary MAC-only view when the MAC is not yet in the book.
func (s *Server) machineByMACPage(w http.ResponseWriter, r *http.Request) {
	mac := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("mac")))
	if mac == "" {
		mac = strings.ToLower(strings.TrimSpace(r.PostFormValue("mac")))
	}
	if !macAddress.MatchString(mac) {
		http.Error(w, "Неверный MAC-адрес", http.StatusBadRequest)
		return
	}
	if matches, ok := s.findMachinesByMAC(r.Context(), mac); ok {
		if len(matches) == 1 {
			q := r.URL.Query()
			q.Del("mac")
			target := fmt.Sprintf("/events/machines/%d", matches[0].ID)
			if enc := q.Encode(); enc != "" {
				target += "?" + enc
			}
			http.Redirect(w, r, target, http.StatusSeeOther)
			return
		}
		if len(matches) > 1 {
			http.Redirect(w, r, "/machines?q="+url.QueryEscape(mac), http.StatusSeeOther)
			return
		}
	}
	s.renderMachinePage(w, r, nil, mac)
}

// machinePage shows one machine by its numeric ID: where its boots stopped and
// every step of the selected attempt.
func (s *Server) machinePage(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "Неверный идентификатор машины", http.StatusBadRequest)
		return
	}
	machine, _, found := s.findMachineByID(r.Context(), id)
	if !found {
		http.NotFound(w, r)
		return
	}
	s.renderMachinePage(w, r, &machine, machine.MAC)
}

func (s *Server) renderMachinePage(w http.ResponseWriter, r *http.Request, knownMachine *MachineInfo, mac string) {
	data := pageData{Info: requestInfo(r), MACFilter: mac, Message: r.URL.Query().Get("message"), Error: pageError(r), Form: pageForm(r)}
	machineKey := "mac:" + mac
	sharedMAC := false
	if knownMachine != nil {
		machineKey = knownMachine.EffectiveKey()
		sharedMAC = knownMachine.SharedMACCount > 1 || knownMachine.SharedAdapterRule != nil
	}
	marks, aiPolicy, localBootOK := s.loadLocalBootContext(r.Context())
	if localBootOK {
		st := buildMachineLocalBootState(machineKey, marks, aiPolicy, time.Now())
		data.MachineLocalBoot = &st
	}
	var httpEvents []boot.Event
	if s.Boot == nil {
		data.EventError = "Служба Boot недоступна"
	} else if v, err := s.Boot.EventsPagedByKey(r.Context(), 500, nil, 0, machineKey); err != nil {
		data.EventError = "Журнал временно недоступен"
	} else {
		httpEvents = v
		if boot.IsHardwareMachineKey(machineKey) {
			httpEvents = s.mergeMachineMACFallbackEvents(r.Context(), httpEvents, knownMachine, mac, sharedMAC)
		}
	}
	var dhcp []agent.DHCPEvent
	if s.Agent == nil {
		data.DHCPError = "Журнал DHCP недоступен"
	} else if v, err := s.dhcpEvents(r.Context()); err != nil {
		data.DHCPError = "Журнал DHCP недоступен"
	} else {
		dhcp = v
	}
	names := s.menuNames(r.Context())
	now := time.Now()
	rawSMB, smbKnown := s.loadRawSMBSessions(r.Context())
	resolvedDHCP := resolveDHCPMACs(dhcp, httpEvents)
	macDHCP := filterDHCPByMAC(resolvedDHCP, mac)
	if sharedMAC {
		macDHCP = filterDHCPNearHTTPEvents(macDHCP, httpEvents)
	}
	if knownMachine != nil && knownMachine.HistoryClearedAt != nil && !knownMachine.HistoryClearedAt.IsZero() {
		clearedAt := *knownMachine.HistoryClearedAt
		httpEvents = filterBootEventsAfter(httpEvents, clearedAt)
		macDHCP = filterDHCPEventsAfter(macDHCP, clearedAt)
		if smbKnown {
			rawSMB = filterSMBSessionsAfter(rawSMB, clearedAt)
		}
	}
	var install installLog
	if smbKnown {
		install = installEvents(rawSMB, httpEvents)
	}
	rows := machineRowsWith(httpEvents, macDHCP, install, names, now)
	if len(rows) > 0 {
		transfers := s.bootTransfers(r.Context())
		attachDownloads(rows, transfers, now)
		attachActiveHTTPTransfers(rows, transfers, now)
	}
	if smbKnown {
		attachActiveSMBSessions(rows, rawSMB, httpEvents, now)
	}
	detectDHCPFlood(rows, macDHCP, now)
	allMachines, hasBook := s.machineBookList(r.Context(), rows, httpEvents)
	rules := s.macRules(r.Context())
	if hasBook {
		bookMap := make(map[string]MachineInfo, len(allMachines))
		for _, m := range allMachines {
			if _, exists := bookMap[m.MAC]; !exists {
				bookMap[m.MAC] = m
			}
		}
		describeMachines(rows, bookMap, rules)
	} else {
		describeMachines(rows, nil, rules)
	}
	var matchedRow *machineRow
	for _, row := range rows {
		if row.MAC == mac {
			r := row
			matchedRow = &r
			data.Machines = []machineRow{r}
			break
		}
	}
	if hasBook || knownMachine != nil {
		var info MachineInfo
		known := false
		if knownMachine != nil {
			info = *knownMachine
			known = true
			for _, m := range allMachines {
				if m.ID == knownMachine.ID {
					info = m
					break
				}
			}
		} else {
			matchedRule := rules.match(mac)
			info = MachineInfo{MAC: mac, Rule: matchedRule}
			if matchedRule != nil && matchedRule.SharedAdapter {
				info.SharedAdapterRule = matchedRule
			}
		}
		defaultDriver := ""
		if s.Agent != nil {
			if config, err := s.Agent.Config(r.Context()); err == nil {
				defaultDriver = config.DefaultDriver
			}
		}
		card := &machineCard{MachineInfo: info, Known: known, Label: machineLabel(&info, mac), EffectiveDriver: effectiveNetworkDriver(info, rules, defaultDriver)}
		if matchedRow != nil {
			card.ActiveSMB = matchedRow.ActiveSMB
			card.ActiveHTTP = matchedRow.ActiveHTTP
			card.DHCPFlood = matchedRow.DHCPFlood
			card.DHCPFloodCount = matchedRow.DHCPFloodCount
		}
		data.Machine = card
	}
	if s.Boot != nil {
		if rep, err := s.Boot.LatestInstallReport(r.Context(), machineKey); err == nil {
			data.MachineInstallReport = rep
			if data.Machine != nil && data.Machine.Hardware.IsEmpty() && rep != nil && !rep.Detail.Hardware.IsEmpty() {
				hw := *rep.Detail.Hardware
				at := rep.CreatedAt
				data.Machine.Hardware = &hw
				data.Machine.HardwareOS = rep.OSKind
				data.Machine.HardwareAt = &at
			}
		}
		if data.MachineInstallReport != nil {
			if list, err := s.Boot.ListInstallReports(r.Context(), machineKey); err == nil {
				data.MachineInstallReports = list
				if len(list) > 1 {
					data.PrevInstallReportsCount = len(list) - 1
				}
			}
		}
	}
	attnPolicy := s.machineAttentionPolicy(r.Context())
	data.AttentionPolicy = attnPolicy
	if rec, mcfg, _, merr := s.loadMailConfigAndSecrets(r.Context()); merr == nil && rec.Enabled {
		data.MailReportAvailable = true
		if strings.TrimSpace(mcfg.ReportsRecipients) != "" {
			data.MailReportDefaultTo = strings.TrimSpace(mcfg.ReportsRecipients)
		} else {
			data.MailReportDefaultTo = strings.TrimSpace(mcfg.DefaultRecipients)
		}
		switch rec.Mode {
		case "smtp":
			data.MailReportModeLabel = "SMTP"
		case "ews_smtp":
			data.MailReportModeLabel = "EWS → SMTP"
		default:
			data.MailReportModeLabel = "EWS"
		}
	}
	data.DeviceAPIEnabled = s.deviceAPIEnabled(r.Context())
	var osDriverPacks []OSDriverPack
	if ds := s.osDriverStore(); ds != nil {
		if list, err := ds.ListOSDriverPacks(r.Context()); err == nil {
			osDriverPacks = list
		}
	}
	packLinks := buildOSDriverPackLinkMap(osDriverPacks)
	if len(packLinks) > 0 {
		data.MachineOSDriverPackLinks = packLinks
	}
	data.MachineOSDrivers = buildMachineOSDriversSummary(data.MachineInstallReport, httpEvents, packLinks)
	lang := normalizeLanguage(data.Info.User.Language)
	if data.Machine != nil {
		data.Machine.Attention = EvaluateMachineAttention(data.Machine.MachineInfo, attnPolicy, lang)
		if data.Machine.ID > 0 {
			if hwStore, ok := s.Store.(MachineHardwareHistoryStore); ok {
				if list, err := hwStore.ListMachineHardwareChanges(r.Context(), data.Machine.ID, defaultHardwareHistoryLimit); err == nil {
					data.HardwareChanges, data.HardwareChangeCategories = prepareHardwareChangesForView(list, data.MachineInstallReports, lang)
				}
			}
		}
		if len(data.HardwareChanges) > 0 || !data.Machine.Hardware.IsEmpty() {
			data.HasHardwareHistoryTab = true
		}
		if len(data.HardwareChanges) > 0 && len(data.MachineInstallReports) > 0 && len(data.MachineInstallReports) < 20 {
			oldest := data.MachineInstallReports[len(data.MachineInstallReports)-1]
			oldestChange := data.HardwareChanges[len(data.HardwareChanges)-1]
			if !oldest.CreatedAt.After(oldestChange.ObservedAt) {
				t := oldest.CreatedAt
				data.HardwareBaselineAt = &t
				data.HardwareBaselineOS = oldest.OSKind
			}
		}
	}
	data.Sessions = machineSessionsWith(mac, httpEvents, macDHCP, install, names, now)
	if len(data.Machines) == 1 && len(data.Sessions) > 0 {
		data.Sessions[0].Download = data.Machines[0].Download
	}
	if n, err := strconv.Atoi(r.URL.Query().Get("boot")); err == nil && n >= 0 && n < len(data.Sessions) {
		data.SessionIndex = n
	}
	switch r.URL.Query().Get("tab") {
	case "hardware":
		if data.HasHardwareHistoryTab {
			data.MachineTab = "hardware"
		}
	case "reports":
		if data.MachineInstallReport != nil {
			data.MachineTab = "reports"
		}
	}
	if data.MachineTab == "" {
		if data.MachineInstallReport != nil && len(data.Sessions) == 0 {
			data.MachineTab = "reports"
		} else if len(data.Sessions) > 0 {
			data.MachineTab = "boots"
		} else if data.MachineInstallReport != nil {
			data.MachineTab = "reports"
		} else if data.HasHardwareHistoryTab {
			data.MachineTab = "hardware"
		} else {
			data.MachineTab = "boots"
		}
	}
	render(w, "machine", data)
}

// machineCard is the «Машина» block of a machine's page.
type machineCard struct {
	EffectiveDriver EffectiveNetworkDriver
	MachineInfo
	Known          bool
	Label          string
	ActiveSMB      *activeSMBSession
	ActiveHTTP     *activeHTTPTransfer
	DHCPFlood      bool
	DHCPFloodCount int
	Attention      MachineAttentionState
}

type machineOSDriverPackLink struct {
	ID    int64  `json:"id"`
	Title string `json:"title,omitempty"`
}

type machineOSDriverRunView struct {
	Pack        string `json:"pack"`
	PackID      int64  `json:"pack_id,omitempty"`
	PackTitle   string `json:"pack_title,omitempty"`
	Status      string `json:"status"` // "ok", "error", "missing", "matched"
	ExitCode    int    `json:"exit_code,omitempty"`
	HasExitCode bool   `json:"has_exit_code,omitempty"`
}

type machineOSDriversSummary struct {
	Source         string // "report" | "winpe"
	ObservedAt     time.Time
	Total          int
	OKCount        int
	ErrCount       int
	Items          []machineOSDriverRunView
	Preview        []machineOSDriverRunView
	RemainingCount int
	HasLog         bool
	Log            string
	HasReport      bool
}

func splitOSDriverPackSlug(raw string) string {
	s := strings.TrimSpace(strings.ReplaceAll(raw, `\`, "/"))
	s = strings.Trim(s, "/")
	if s == "" {
		return ""
	}
	if i := strings.IndexByte(s, '/'); i >= 0 {
		s = s[:i]
	}
	return strings.ToLower(strings.TrimSpace(s))
}

func buildOSDriverPackLinkMap(packs []OSDriverPack) map[string]machineOSDriverPackLink {
	if len(packs) == 0 {
		return nil
	}
	out := make(map[string]machineOSDriverPackLink, len(packs))
	for _, p := range packs {
		slug := strings.ToLower(strings.TrimSpace(p.Slug))
		if slug == "" || p.ID <= 0 {
			continue
		}
		out[slug] = machineOSDriverPackLink{ID: p.ID, Title: strings.TrimSpace(p.Title)}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func lookupOSDriverPackLink(links map[string]machineOSDriverPackLink, raw string) machineOSDriverPackLink {
	if len(links) == 0 {
		return machineOSDriverPackLink{}
	}
	slug := splitOSDriverPackSlug(raw)
	if slug == "" {
		return machineOSDriverPackLink{}
	}
	return links[slug]
}

const machineOSDriversPreviewLimit = 3

func buildMachineOSDriversSummary(rep *boot.InstallReportRecord, httpEvents []boot.Event, links map[string]machineOSDriverPackLink) *machineOSDriversSummary {
	var summary machineOSDriversSummary
	if rep != nil && len(rep.Detail.OSDriverRuns) > 0 {
		summary.Source = "report"
		summary.ObservedAt = rep.CreatedAt
		summary.HasReport = true
		summary.Log = rep.Detail.OSDriversLog
		summary.HasLog = strings.TrimSpace(rep.Detail.OSDriversLog) != ""
		summary.Items = make([]machineOSDriverRunView, 0, len(rep.Detail.OSDriverRuns))
		for _, r := range rep.Detail.OSDriverRuns {
			pack := strings.TrimSpace(r.Pack)
			if pack == "" {
				continue
			}
			link := lookupOSDriverPackLink(links, pack)
			st := strings.ToLower(strings.TrimSpace(r.Status))
			if st != "ok" && st != "missing" {
				st = "error"
			}
			summary.Items = append(summary.Items, machineOSDriverRunView{
				Pack:        pack,
				PackID:      link.ID,
				PackTitle:   link.Title,
				Status:      st,
				ExitCode:    r.ExitCode,
				HasExitCode: true,
			})
		}
	} else if len(httpEvents) > 0 {
		// Fallback to the latest WinPE attempt's os_drivers_run / os_drivers events.
		var latestAt time.Time
		for _, e := range httpEvents {
			if e.Kind == "os_drivers_run" || e.Kind == "os_drivers" {
				if e.At.After(latestAt) {
					latestAt = e.At
				}
			}
		}
		if !latestAt.IsZero() {
			windowStart := latestAt.Add(-bootSessionGap)
			type winpeEv struct {
				at   time.Time
				kind string
				path string
			}
			var recent []winpeEv
			for _, e := range httpEvents {
				if (e.Kind == "os_drivers_run" || e.Kind == "os_drivers") && !e.At.Before(windowStart) {
					recent = append(recent, winpeEv{at: e.At, kind: e.Kind, path: e.Path})
				}
			}
			sort.SliceStable(recent, func(i, j int) bool {
				return recent[i].at.Before(recent[j].at)
			})
			byPack := make(map[string]int)
			hasRun := false
			for _, ev := range recent {
				if ev.kind != "os_drivers_run" {
					continue
				}
				_, rawQ, _ := strings.Cut(ev.path, "?")
				q, err := url.ParseQuery(rawQ)
				if err != nil {
					continue
				}
				pack := strings.TrimSpace(q.Get("pack"))
				if pack == "" {
					continue
				}
				hasRun = true
				rawSt := strings.ToLower(strings.TrimSpace(q.Get("status")))
				st := "error"
				switch rawSt {
				case "ok":
					st = "ok"
				case "missing":
					st = "missing"
				}
				code := 0
				hasCode := false
				if rawCode := strings.TrimSpace(q.Get("code")); rawCode != "" {
					if n, err := strconv.Atoi(rawCode); err == nil {
						code = n
						hasCode = true
					}
				}
				link := lookupOSDriverPackLink(links, pack)
				item := machineOSDriverRunView{
					Pack:        pack,
					PackID:      link.ID,
					PackTitle:   link.Title,
					Status:      st,
					ExitCode:    code,
					HasExitCode: hasCode,
				}
				key := strings.ToLower(strings.ReplaceAll(pack, `\`, "/"))
				if idx, ok := byPack[key]; ok {
					summary.Items[idx] = item
				} else {
					byPack[key] = len(summary.Items)
					summary.Items = append(summary.Items, item)
				}
			}
			if !hasRun {
				for _, ev := range recent {
					if ev.kind != "os_drivers" {
						continue
					}
					_, rawQ, _ := strings.Cut(ev.path, "?")
					q, err := url.ParseQuery(rawQ)
					if err != nil {
						continue
					}
					for _, raw := range strings.Split(q.Get("packs"), ",") {
						pack := strings.TrimSpace(raw)
						if pack == "" {
							continue
						}
						key := strings.ToLower(strings.ReplaceAll(pack, `\`, "/"))
						if _, ok := byPack[key]; ok {
							continue
						}
						link := lookupOSDriverPackLink(links, pack)
						byPack[key] = len(summary.Items)
						summary.Items = append(summary.Items, machineOSDriverRunView{
							Pack:      pack,
							PackID:    link.ID,
							PackTitle: link.Title,
							Status:    "matched",
						})
					}
				}
			}
			if len(summary.Items) > 0 {
				summary.Source = "winpe"
				summary.ObservedAt = latestAt
				summary.HasReport = rep != nil
			}
		}
	}
	if len(summary.Items) == 0 {
		return nil
	}
	summary.Total = len(summary.Items)
	for _, it := range summary.Items {
		switch it.Status {
		case "ok":
			summary.OKCount++
		case "error", "missing":
			summary.ErrCount++
		}
	}
	if len(summary.Items) > machineOSDriversPreviewLimit {
		summary.Preview = summary.Items[:machineOSDriversPreviewLimit]
		summary.RemainingCount = len(summary.Items) - machineOSDriversPreviewLimit
	} else {
		summary.Preview = summary.Items
	}
	return &summary
}

// cleanMachineText trims a field typed into the machine form and checks its
// length and characters.
func cleanMachineText(value string, max int) (string, bool) {
	value = strings.TrimSpace(value)
	if len([]rune(value)) > max {
		return "", false
	}
	for _, r := range value {
		if r < 0x20 && r != '\n' && r != '\t' || r == 0x7f {
			return "", false
		}
	}
	return value, true
}

// parseMachineEdit reads the name, maker, model and note fields of a machine
// form; false when one is too long or holds control characters.
func parseMachineEdit(r *http.Request) (MachineEdit, bool) {
	var edit MachineEdit
	var valid [4]bool
	edit.Name, valid[0] = cleanMachineText(r.PostFormValue("name"), 80)
	edit.Manufacturer, valid[1] = cleanMachineText(r.PostFormValue("manufacturer"), 120)
	edit.Product, valid[2] = cleanMachineText(r.PostFormValue("product"), 120)
	edit.Note, valid[3] = cleanMachineText(r.PostFormValue("note"), 500)
	return edit, valid[0] && valid[1] && valid[2] && valid[3]
}

type machineEditJSONResponse struct {
	OK                   bool   `json:"ok"`
	Error                string `json:"error,omitempty"`
	Name                 string `json:"name"`
	OSHostname           string `json:"os_hostname"`
	MAC                  string `json:"mac"`
	Manufacturer         string `json:"manufacturer"`
	ManufacturerOverride string `json:"manufacturer_override"`
	Product              string `json:"product"`
	ProductOverride      string `json:"product_override"`
	Maker                string `json:"maker"`
	Model                string `json:"model"`
	Label                string `json:"label"`
	Note                 string `json:"note"`
}

func writeMachineEditJSON(w http.ResponseWriter, status int, payload machineEditJSONResponse) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// machineEdit stores a machine's name, note and maker or model override.
func (s *Server) machineEdit(w http.ResponseWriter, r *http.Request) {
	wantJSON := strings.Contains(r.Header.Get("Accept"), "application/json") || r.Header.Get("X-Requested-With") == "fetch"
	lang := normalizeLanguage(requestInfo(r).User.Language)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	book, ok := s.Store.(MachineBook)
	if err != nil || id <= 0 || !ok {
		if wantJSON {
			writeMachineEditJSON(w, http.StatusBadRequest, machineEditJSONResponse{Error: translate(lang, "Неверный идентификатор машины")})
			return
		}
		http.Error(w, "Неверный идентификатор машины", http.StatusBadRequest)
		return
	}
	machine, _, found := s.findMachineByID(r.Context(), id)
	if !found {
		if wantJSON {
			writeMachineEditJSON(w, http.StatusNotFound, machineEditJSONResponse{Error: translate(lang, "Машина не найдена")})
			return
		}
		http.NotFound(w, r)
		return
	}
	edit, valid := parseMachineEdit(r)
	if !valid {
		if wantJSON {
			writeMachineEditJSON(w, http.StatusBadRequest, machineEditJSONResponse{Error: translate(lang, "Слишком длинный текст или недопустимые символы")})
			return
		}
		http.Error(w, "Слишком длинный текст или недопустимые символы", http.StatusBadRequest)
		return
	}
	if err := book.EditMachine(r.Context(), id, edit); err != nil {
		if wantJSON {
			writeMachineEditJSON(w, http.StatusServiceUnavailable, machineEditJSONResponse{Error: translate(lang, "Не удалось сохранить машину")})
			return
		}
		http.Error(w, "Не удалось сохранить машину", http.StatusServiceUnavailable)
		return
	}
	_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "machine.edit", "ok", machine.MAC)
	if wantJSON {
		updated := machine
		updated.Name = edit.Name
		updated.ManufacturerOverride = edit.Manufacturer
		updated.ProductOverride = edit.Product
		updated.Note = edit.Note
		writeMachineEditJSON(w, http.StatusOK, machineEditJSONResponse{
			OK:                   true,
			Name:                 updated.Name,
			OSHostname:           updated.OSHostname,
			MAC:                  updated.MAC,
			Manufacturer:         updated.Manufacturer,
			ManufacturerOverride: updated.ManufacturerOverride,
			Product:              updated.Product,
			ProductOverride:      updated.ProductOverride,
			Maker:                updated.Maker(),
			Model:                updated.Model(),
			Label:                translate(lang, machineLabel(&updated, updated.MAC)),
			Note:                 updated.Note,
		})
		return
	}
	msg := fmt.Sprintf("Машина %s сохранена", machine.MAC)
	if edit.Name != "" {
		msg = fmt.Sprintf("Машина «%s» (%s) сохранена", edit.Name, machine.MAC)
	}
	http.Redirect(w, r, fmt.Sprintf("/events/machines/%d?message=%s", id, url.QueryEscape(msg)), http.StatusSeeOther)
}

// machineDelete removes a machine from the book.
func (s *Server) machineDelete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	book, ok := s.Store.(MachineBook)
	if err != nil || id <= 0 || !ok {
		http.Error(w, "Неверный идентификатор машины", http.StatusBadRequest)
		return
	}
	machine, _, found := s.findMachineByID(r.Context(), id)
	if !found {
		http.NotFound(w, r)
		return
	}
	saved, err := s.mutateBootDrivers(r.Context(), func() error { return book.DeleteMachine(r.Context(), id) })
	result, message := driverMutationResult(saved, err, fmt.Sprintf("Машина %s удалена из списка", machine.MAC))
	_ = s.Store.Audit(r.Context(), requestInfo(r).User.ID, "machine.delete", result, machine.MAC)
	if !saved {
		http.Error(w, "Не удалось удалить машину", http.StatusServiceUnavailable)
		return
	}
	s.bookCache.forget(machine.EffectiveKey())
	http.Redirect(w, r, "/events?message="+url.QueryEscape(message), http.StatusSeeOther)
}

func installReportOSLabel(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "windows":
		return "Windows"
	case "ubuntu":
		return "Ubuntu"
	default:
		return strings.TrimSpace(kind)
	}
}

type machineInstallReportPayload struct {
	ID               int64                    `json:"id"`
	MAC              string                   `json:"mac"`
	OSKind           string                   `json:"os_kind"`
	OSLabel          string                   `json:"os_label"`
	Hostname         string                   `json:"hostname"`
	Serial           string                   `json:"serial"`
	CreatedAtDisplay string                   `json:"created_at_display"`
	DownloadURL      string                   `json:"download_url"`
	HasSetupErr      bool                               `json:"has_setup_err"`
	Hardware         *machineHardwareView               `json:"hardware,omitempty"`
	OSDriverPacks    map[string]machineOSDriverPackLink `json:"os_driver_packs,omitempty"`
	Detail           boot.InstallReportDetail           `json:"detail"`
}

// machineInstallReportByID returns a single saved OS installation report as
// JSON for switching between historical reports inside the machine dialog.
func (s *Server) machineInstallReportByID(w http.ResponseWriter, r *http.Request) {
	machineID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || machineID <= 0 {
		http.Error(w, "Неверный идентификатор машины", http.StatusBadRequest)
		return
	}
	reportID, err := strconv.ParseInt(r.PathValue("report_id"), 10, 64)
	if err != nil || reportID <= 0 {
		http.Error(w, "Неверный идентификатор отчёта", http.StatusBadRequest)
		return
	}
	machine, _, found := s.findMachineByID(r.Context(), machineID)
	if !found {
		http.NotFound(w, r)
		return
	}
	if s.Boot == nil {
		http.Error(w, "Служба Boot недоступна", http.StatusServiceUnavailable)
		return
	}
	rep, err := s.Boot.InstallReportByID(r.Context(), machine.EffectiveKey(), reportID)
	if err != nil {
		http.Error(w, "Не удалось загрузить отчёт об установке", http.StatusServiceUnavailable)
		return
	}
	if rep == nil {
		http.NotFound(w, r)
		return
	}
	lang := langRU
	if rc, ok := r.Context().Value(ctxKey{}).(requestContext); ok {
		lang = normalizeLanguage(rc.User.Language)
	}
	var osDriverPacks map[string]machineOSDriverPackLink
	if ds := s.osDriverStore(); ds != nil {
		if list, err := ds.ListOSDriverPacks(r.Context()); err == nil {
			osDriverPacks = buildOSDriverPackLinkMap(list)
		}
	}
	payload := machineInstallReportPayload{
		ID:               rep.ID,
		MAC:              rep.MAC,
		OSKind:           rep.OSKind,
		OSLabel:          installReportOSLabel(rep.OSKind),
		Hostname:         rep.Hostname,
		Serial:           rep.Serial,
		CreatedAtDisplay: rep.CreatedAt.Local().Format("02.01.2006 15:04:05"),
		DownloadURL:      fmt.Sprintf("/events/machines/%d/install-report.json?id=%d", machineID, rep.ID),
		HasSetupErr:      rep.Detail.HasSignificantSetupErr(),
		Hardware:         buildHardwareView(rep.Detail.Hardware, lang, s.machineAttentionPolicy(r.Context()).EffectiveBatteryWearThresholdPct()),
		OSDriverPacks:    osDriverPacks,
		Detail:           rep.Detail,
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(payload)
}

// machineInstallReportJSON downloads a structured OS installation report
// (latest by default, or specific ?id=N) for a machine as a formatted JSON attachment.
func (s *Server) machineInstallReportJSON(w http.ResponseWriter, r *http.Request) {
	machineID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || machineID <= 0 {
		http.Error(w, "Неверный идентификатор машины", http.StatusBadRequest)
		return
	}
	machine, _, found := s.findMachineByID(r.Context(), machineID)
	if !found {
		http.NotFound(w, r)
		return
	}
	if s.Boot == nil {
		http.Error(w, "Служба Boot недоступна", http.StatusServiceUnavailable)
		return
	}
	var (
		rep      *boot.InstallReportRecord
		reportID int64
	)
	if rawID := strings.TrimSpace(r.URL.Query().Get("id")); rawID != "" {
		reportID, err = strconv.ParseInt(rawID, 10, 64)
		if err != nil || reportID <= 0 {
			http.Error(w, "Неверный идентификатор отчёта", http.StatusBadRequest)
			return
		}
		rep, err = s.Boot.InstallReportByID(r.Context(), machine.EffectiveKey(), reportID)
	} else {
		rep, err = s.Boot.LatestInstallReport(r.Context(), machine.EffectiveKey())
	}
	if err != nil {
		http.Error(w, "Не удалось загрузить отчёт об установке", http.StatusServiceUnavailable)
		return
	}
	if rep == nil {
		http.NotFound(w, r)
		return
	}
	out, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		http.Error(w, "Не удалось сформировать отчёт", http.StatusInternalServerError)
		return
	}
	out = append(out, '\n')
	filename := "omb-install-report-" + strings.ReplaceAll(machine.MAC, ":", "-") + ".json"
	if reportID > 0 {
		filename = fmt.Sprintf("omb-install-report-%s-%d.json", strings.ReplaceAll(machine.MAC, ":", "-"), reportID)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	_, _ = w.Write(out)
}

func filterBootEventsAfter(events []boot.Event, clearedAt time.Time) []boot.Event {
	if clearedAt.IsZero() || len(events) == 0 {
		return events
	}
	kept := make([]boot.Event, 0, len(events))
	for _, e := range events {
		if !e.At.Before(clearedAt) {
			kept = append(kept, e)
		}
	}
	return kept
}

func filterDHCPEventsAfter(events []agent.DHCPEvent, clearedAt time.Time) []agent.DHCPEvent {
	if clearedAt.IsZero() || len(events) == 0 {
		return events
	}
	kept := make([]agent.DHCPEvent, 0, len(events))
	for _, e := range events {
		if !e.At.Before(clearedAt) {
			kept = append(kept, e)
		}
	}
	return kept
}

func filterSMBSessionsAfter(src agent.SMBSessions, clearedAt time.Time) agent.SMBSessions {
	if clearedAt.IsZero() || len(src.Sessions) == 0 {
		return src
	}
	kept := make([]agent.SMBSession, 0, len(src.Sessions))
	for _, sess := range src.Sessions {
		if sess.Ended != nil && !sess.Ended.IsZero() && !sess.Ended.After(clearedAt) {
			continue
		}
		kept = append(kept, sess)
	}
	src.Sessions = kept
	return src
}

// machineHistoryClear removes boot history and/or previous installation reports
// (always keeping the latest report) for one machine. Admin-only with audit.
func (s *Server) machineHistoryClear(w http.ResponseWriter, r *http.Request) {
	info := requestInfo(r)
	machineID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || machineID <= 0 {
		http.Error(w, "Неверный идентификатор машины", http.StatusBadRequest)
		return
	}
	machine, _, found := s.findMachineByID(r.Context(), machineID)
	if !found {
		http.NotFound(w, r)
		return
	}
	clearBoots := strings.TrimSpace(r.FormValue("clear_boots")) == "1"
	clearReports := strings.TrimSpace(r.FormValue("clear_reports")) == "1"
	clearHardware := strings.TrimSpace(r.FormValue("clear_hardware")) == "1"
	if !clearBoots && !clearReports && !clearHardware {
		_ = s.Store.Audit(r.Context(), info.User.ID, "machine.history.clear", "error", fmt.Sprintf("#%d empty selection", machine.ID))
		http.Error(w, "Выберите хотя бы один раздел для очистки", http.StatusBadRequest)
		return
	}
	if status, msg := s.verifyAdminConfirm(r, info, adminConfirmOptions{
		Action:        "machine.history.clear",
		KeycloakToken: "CLEAR",
	}); status != 0 {
		http.Error(w, msg, status)
		return
	}
	if (clearBoots || clearReports) && s.Boot == nil {
		_ = s.Store.Audit(r.Context(), info.User.ID, "machine.history.clear", "error", fmt.Sprintf("#%d boot unavailable", machine.ID))
		http.Error(w, "Служба Boot недоступна", http.StatusServiceUnavailable)
		return
	}

	machineKey := machine.EffectiveKey()
	var (
		bootsDeleted   int64
		reportsDeleted int64
		keptReportID   int64
		auditParts     []string
	)
	if clearBoots {
		legacyMAC := ""
		if boot.IsHardwareMachineKey(machineKey) && machine.SharedMACCount <= 1 && machine.SharedAdapterRule == nil && machine.MAC != "" {
			legacyMAC = machine.MAC
		}
		n, err := s.Boot.ClearMachineEvents(r.Context(), machineKey, legacyMAC)
		if err != nil {
			_ = s.Store.Audit(r.Context(), info.User.ID, "machine.history.clear", "error", fmt.Sprintf("#%d %s boots error", machine.ID, machine.MAC))
			http.Error(w, "Не удалось очистить историю запусков", http.StatusServiceUnavailable)
			return
		}
		bootsDeleted = n
		auditParts = append(auditParts, fmt.Sprintf("запуски: удалено %d соб. Boot, DHCP/SMB скрыты", bootsDeleted))
	}
	if clearReports {
		n, kept, err := s.Boot.PruneInstallReports(r.Context(), machineKey)
		if err != nil {
			_ = s.Store.Audit(r.Context(), info.User.ID, "machine.history.clear", "error", fmt.Sprintf("#%d %s reports error", machine.ID, machine.MAC))
			http.Error(w, "Не удалось очистить предыдущие отчёты", http.StatusServiceUnavailable)
			return
		}
		reportsDeleted = n
		keptReportID = kept
		if keptReportID > 0 {
			auditParts = append(auditParts, fmt.Sprintf("отчёты: удалено %d, оставлен #%d", reportsDeleted, keptReportID))
		} else {
			auditParts = append(auditParts, fmt.Sprintf("отчёты: удалено %d", reportsDeleted))
		}
	}
	if clearHardware {
		auditParts = append(auditParts, "история оборудования очищена")
	}
	if histStore, ok := s.Store.(MachineHistoryStore); ok {
		if _, err := histStore.ClearMachineHistory(r.Context(), machine.ID, clearBoots, clearReports, clearHardware); err != nil {
			_ = s.Store.Audit(r.Context(), info.User.ID, "machine.history.clear", "error", fmt.Sprintf("#%d %s store error", machine.ID, machine.MAC))
			http.Error(w, "Не удалось обновить состояние истории машины", http.StatusInternalServerError)
			return
		}
	}

	label := machine.DisplayLabel()
	target := fmt.Sprintf("#%d %s", machine.ID, label)
	if machine.MAC != "" && label != machine.MAC {
		target = fmt.Sprintf("#%d %s (%s)", machine.ID, label, machine.MAC)
	}
	_ = s.Store.Audit(r.Context(), info.User.ID, "machine.history.clear", "ok", target+" · "+strings.Join(auditParts, " · "))

	msg := "История запусков и предыдущие отчёты очищены"
	redirectURL := fmt.Sprintf("/events/machines/%d?message=", machine.ID)
	switch {
	case clearBoots && !clearReports && !clearHardware:
		msg = "История запусков машины очищена"
	case !clearBoots && clearReports && !clearHardware:
		msg = "Предыдущие отчёты удалены, последний сохранён"
		redirectURL += url.QueryEscape(msg) + "&tab=reports"
		http.Redirect(w, r, redirectURL, http.StatusSeeOther)
		return
	case !clearBoots && !clearReports && clearHardware:
		msg = "История изменений оборудования очищена"
		redirectURL += url.QueryEscape(msg) + "&tab=hardware"
		http.Redirect(w, r, redirectURL, http.StatusSeeOther)
		return
	case clearHardware:
		msg = "Выбранные разделы истории машины очищены"
	}
	http.Redirect(w, r, redirectURL+url.QueryEscape(msg), http.StatusSeeOther)
}
