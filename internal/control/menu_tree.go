package control

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const menuFolderMarker = "# omb:folders-v1 "
const menuWindowsMarker = "# omb:winiso-v1 "
const menuAnswerMarker = "# omb:winanswers-v1 "
const menuDriverMarker = "# omb:windrivers-v1 "
const menuWIMMarker = "# omb:winwim-v1 "

type menuProfile struct {
	kind               string
	id                 string
	title              string
	hint               string // shown at the right edge of the item
	base               string
	autoinstallID      int64
	autoinstallSHA256  string
	ubuntuSourceID     int64
	ubuntuSourceSHA256 string
	memtestSourceID    int64
	memtestAssetDigest string
	memtestCmdline     string
	linuxSourceID      int64
	linuxSourceSHA256  string
	linuxFamily        string
	linuxInstallID     int64
	linuxAnswerID      int64
	linuxAnswerSHA256  string
	linuxRepoMode      string
	linuxRepoSourceID  int64
	linuxRepoSHA256    string
	linuxMirrorURL     string
	linuxCmdline       string
	linuxHasShim       bool
	windowsISOID       int64
	bootImageID        int64
	bootImageSource    string
	bootImageISOID     int64
	bootImageSHA256    string
	installImageID     int64
	installImageFile   string
	answerID           int64
	answerSHA256       string
	driverConfigID     int64
	driverAnswerID     int64
	driverAnswerSHA256 string
	driverWIMKey       string
	driverWIMSHA256    string
	driverScriptSHA256 string
	osDriversEnabled   bool
}

type menuTreeNode struct {
	name     string
	path     string
	label    string
	parent   *menuTreeNode
	children []*menuTreeNode
	profiles []menuProfile
}

// The look of the boot menu («Пульт»): grey text on near-black, amber
// section lines, the chosen line on amber. iPXE colours are numbered 0 black,
// 1 red, 2 green, 3 yellow, 4 blue, 5 magenta, 6 cyan, 7 white, and colour
// pairs 1 normal, 2 selected, 3 separator.
//
// On UEFI the firmware's text console is 80x25 drawn in a corner of the
// screen, in the firmware's own palette (OVMF shows "yellow" as olive). So
// the menu switches to iPXE's own framebuffer console. "--x 640 --y 480" is
// a minimum, not an exact mode: iPXE takes the smallest mode the machine
// offers that is at least that big, so one setting suits every machine, and
// the screen is filled with large text and exact colours ("colour --rgb").
// The framebuffer console draws bold text by OR-ing 0x555555 into the
// colour, so the chosen line uses dark text on amber there. Where the switch
// fails (no such mode) the firmware console stays, with white on yellow. BIOS
// loaders from ipxe.org are built without the console commands; they keep
// iPXE's own colours, and every line here fails harmlessly.
//
// iPXE splits a command line on whitespace and joins menu text back with
// single spaces, and it has no quoting. It expands ${...} after splitting,
// though, so runs of spaces come from settings: sp1…sp64 hold 1…64 spaces
// as hex bytes and ${spN:string} prints them inside one word.
const menuVersionSetting = "set omb_ver "

var menuTheme = menuLookMarker + menuLook + "\n" +
	"console --x 640 --y 480 && set omb_fb 1 || set omb_fb 0\n" +
	"colour --rgb 0x0E1013 0 || echo -n\n" +
	"colour --rgb 0xF2A93B 3 || echo -n\n" +
	"colour --rgb 0xC3C8CF 7 || echo -n\n" +
	"cpair --foreground 7 --background 0 1 || echo -n\n" +
	"iseq ${omb_fb} 1 && cpair --foreground 0 --background 3 2 || cpair --foreground 7 --background 3 2 || echo -n\n" +
	"cpair --foreground 3 --background 0 3 || echo -n\n" +
	menuPadSettings() +
	"iseq ${platform} efi && set omb_fw UEFI || set omb_fw BIOS\n" +
	menuVersionSetting + "draft\n" +
	menuHello +
	menuGate

// menuHello reports the machine's maker, model, serial and UUID from SMBIOS
// to Boot (relative to the menu's own address, so /boot/hello) and frees the
// empty answer. A failure only skips the report.
const menuHello = "imgfetch --name omb-hello hello?manufacturer=${manufacturer:uristring}&product=${product:uristring}&version=${smbios/1.6.0:uristring}&bios=${smbios/0.5.0:uristring}&serial=${serial:uristring}&uuid=${uuid}&platform=${platform}&mac=${netX/mac} && imgfree omb-hello || echo -n\n"

// menuGate checks with Boot whether this machine is marked for local-disk boot.
// Any failure keeps omb_gate=menu so the normal menu is shown.
const menuGate = "set omb_gate menu\n" +
	"chain --autofree gate?mac=${netX/mac}&uuid=${uuid}&serial=${serial:uristring}&platform=${platform} || echo -n\n" +
	"iseq ${omb_gate} local && goto local || echo -n\n"

func menuPadSettings() string {
	var b strings.Builder
	for n := 1; n <= 64; n *= 2 {
		b.WriteString(fmt.Sprintf("set sp%d:hex %s\n", n, strings.TrimSuffix(strings.Repeat("20:", n), ":")))
	}
	return b.String()
}

// menuPad is n spaces as iPXE will print them.
func menuPad(n int) string {
	var b strings.Builder
	for size := 64; size >= 1; size /= 2 {
		for n >= size {
			b.WriteString(fmt.Sprintf("${sp%d:string}", size))
			n -= size
		}
	}
	return b.String()
}

var menuPadToken = regexp.MustCompile(`\$\{sp(1|2|4|8|16|32|64):string\}`)

// expandMenuPad turns menuPad tokens back into spaces.
func expandMenuPad(text string) string {
	return menuPadToken.ReplaceAllStringFunc(text, func(token string) string {
		n, _ := strconv.Atoi(menuPadToken.FindStringSubmatch(token)[1])
		return strings.Repeat(" ", n)
	})
}

// menuTitleSuffix names the menu version and machine in every screen title;
// iPXE fills the variables on the machine itself.
var menuTitleSuffix = menuPad(2) + "|" + menuPad(2) + "${omb_ver}" + menuPad(2) + "|" + menuPad(2) + "${netX/mac}" + menuPad(2) + "|" + menuPad(2) + "${omb_fw}"

// stampMenuVersion updates the omb_ver setting in an iPXE script to the
// active menu version number (e.g. "v42"). Legacy scripts without omb_ver are
// returned unchanged.
func stampMenuVersion(script string, versionID int64) string {
	if versionID <= 0 || !strings.Contains(script, menuVersionSetting) {
		return script
	}
	want := fmt.Sprintf("%sv%d", menuVersionSetting, versionID)
	lines := strings.Split(script, "\n")
	changed := false
	for i, line := range lines {
		if strings.HasPrefix(line, menuVersionSetting) {
			lines[i] = want
			changed = true
		}
	}
	if !changed {
		return script
	}
	return strings.Join(lines, "\n")
}

// menuFooter is the last line of every screen.
var menuFooter = "ip ${netX/ip}" + menuPad(4) + "Enter: boot" + menuPad(4) + "Esc: back"

// menuScreenRows is how many list rows iPXE shows on an 80x25 screen.
const menuScreenRows = 20

// menuItemWidth is how wide a menu line may be on the narrowest screen the
// menu meets. iPXE's framebuffer console draws 9-pixel character cells, so
// 640x480 gives 71 columns, and a menu line holds the width less two columns
// of frame and two of padding on each side: 71 - 2 - 4 = 65. The firmware
// text consoles (80x25 and up) are wider, so the hints there sit a little
// left of the edge rather than past it.
const menuItemWidth = 65

// menuItemText puts a hint at the right edge of a menu line, after at least
// three spaces; a hint that does not fit is left out.
func menuItemText(title, hint string) string {
	hint = menuHint(hint)
	width := utf8.RuneCountInString(title)
	if hint == "" || width+3+len(hint) > menuItemWidth {
		return title
	}
	return title + menuPad(menuItemWidth-width-len(hint)) + hint
}

// splitMenuItemText undoes menuItemText.
func splitMenuItemText(text string) (title, hint string) {
	text = expandMenuPad(text)
	if i := strings.Index(text, "   "); i > 0 {
		return text[:i], strings.TrimSpace(text[i:])
	}
	return text, ""
}

// menuHint keeps the characters a menu line may hold and at most 32 of them.
func menuHint(hint string) string {
	var b strings.Builder
	for _, r := range hint {
		if r < 0x80 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(" .,!:+-_()>", r)) {
			b.WriteRune(r)
		}
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	if len(out) > 32 {
		out = strings.TrimSpace(out[:31]) + "."
	}
	return out
}

func validateMenuFolder(path string) error {
	if path == "" {
		return nil
	}
	if len([]rune(path)) > 240 {
		return fmt.Errorf("menu folder path is too long")
	}
	parts := strings.Split(path, "/")
	if len(parts) > 5 {
		return fmt.Errorf("menu folder nesting exceeds five levels")
	}
	for _, part := range parts {
		if part == "." || part == ".." || !safeMenuText(part, 80) {
			return fmt.Errorf("menu folder contains unsupported characters")
		}
	}
	return nil
}

func menuFolderPaths(script string) map[string]string {
	lines := strings.SplitN(script, "\n", 3)
	if len(lines) < 2 || lines[0] != "#!ipxe" || !strings.HasPrefix(lines[1], menuFolderMarker) {
		return map[string]string{}
	}
	encoded := strings.TrimPrefix(lines[1], menuFolderMarker)
	data, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return map[string]string{}
	}
	folders := map[string]string{}
	if err := json.Unmarshal(data, &folders); err != nil {
		return map[string]string{}
	}
	return folders
}

func buildMenuTreeWithProfiles(title, diagnosticLabel, diagnosticMessage string, profiles []menuProfile, folders map[string]string) ([]byte, error) {
	return buildMenuTreeWithProfilesTimed(title, diagnosticLabel, diagnosticMessage, profiles, folders, defaultLocalTimeout, true)
}

func buildMenuTreeWithProfilesTimed(title, diagnosticLabel, diagnosticMessage string, profiles []menuProfile, folders map[string]string, localTimer int, diagnosticsOn bool, defaultIDs ...int64) ([]byte, error) {
	if localTimer < 0 || localTimer > maxLocalTimeout {
		return nil, fmt.Errorf("invalid wait before booting the local disk")
	}
	if !safeMenuText(title, 80) || !safeMenuText(diagnosticLabel, 80) || !safeMenuText(diagnosticMessage, 120) {
		return nil, fmt.Errorf("menu text contains unsupported characters or is too long")
	}
	root := &menuTreeNode{label: "menu_root"}
	nextID := 0
	for _, profile := range profiles {
		node := root
		if folder := folders[profile.id]; folder != "" {
			for _, segment := range strings.Split(folder, "/") {
				var child *menuTreeNode
				for _, candidate := range node.children {
					if candidate.name == segment {
						child = candidate
						break
					}
				}
				if child == nil {
					nextID++
					path := segment
					if node.path != "" {
						path = node.path + " / " + segment
					}
					child = &menuTreeNode{name: segment, path: path, label: fmt.Sprintf("folder_%d", nextID), parent: node}
					node.children = append(node.children, child)
				}
				node = child
			}
		}
		node.profiles = append(node.profiles, profile)
	}
	defaultTarget := "local"
	if localTimer > 0 && len(defaultIDs) > 0 && defaultIDs[0] > 0 {
		target := fmt.Sprintf("install_%d", defaultIDs[0])
		for _, profile := range profiles {
			if profile.id == target {
				defaultTarget = target
				if folders[target] != "" {
					root.profiles = append(root.profiles, profile)
				}
				break
			}
		}
	}
	metadata, err := json.Marshal(folders)
	if err != nil {
		return nil, err
	}
	var out strings.Builder
	out.WriteString("#!ipxe\n" + menuFolderMarker + base64.RawURLEncoding.EncodeToString(metadata) + "\n")
	var selected []int64
	var selectedAnswers []menuWindowsAnswerRef
	seenAnswers := map[[2]int64]bool{}
	var selectedDrivers []menuDriverConfigRef
	var selectedWIMs []menuWindowsWIMRef
	seenWIMs := map[menuWindowsWIMRef]bool{}
	for _, profile := range profiles {
		if profile.bootImageID > 0 || profile.installImageID > 0 {
			ref := menuWindowsWIMRef{
				BootImageID:    profile.bootImageID,
				BootSHA256:     profile.bootImageSHA256,
				InstallImageID: profile.installImageID,
				InstallFile:    profile.installImageFile,
				BareWIM:        profile.kind == BootProfileWindowsWIM,
			}
			if !seenWIMs[ref] {
				seenWIMs[ref] = true
				selectedWIMs = append(selectedWIMs, ref)
			}
		}
		if profile.driverConfigID > 0 {
			var drvBootImageID, drvBootProfileID int64
			if profile.bootImageID > 0 {
				if profile.bootImageSource == WIMSourceKindISO && profile.bootImageISOID > 0 {
					drvBootProfileID = profile.bootImageISOID
				} else {
					drvBootImageID = profile.bootImageID
				}
			}
			selectedDrivers = append(selectedDrivers, menuDriverConfigRef{
				ID:             profile.driverConfigID,
				ProfileID:      profile.windowsISOID,
				BootImageID:    drvBootImageID,
				BootProfileID:  drvBootProfileID,
				InstallImageID: profile.installImageID,
				InstallFile:    profile.installImageFile,
				AnswerID:       profile.driverAnswerID,
				AnswerSHA256:   profile.driverAnswerSHA256,
				WIMKey:         profile.driverWIMKey,
				WIMSHA256:      profile.driverWIMSHA256,
				ScriptSHA256:   profile.driverScriptSHA256,
			})
		} else if profile.answerID > 0 {
			key := [2]int64{profile.answerID, profile.windowsISOID}
			if !seenAnswers[key] {
				seenAnswers[key] = true
				selectedAnswers = append(selectedAnswers, menuWindowsAnswerRef{ID: profile.answerID, ProfileID: profile.windowsISOID, SHA256: profile.answerSHA256})
			}
		} else if profile.windowsISOID > 0 {
			selected = append(selected, profile.windowsISOID)
		}
	}
	if len(selectedAnswers) > 0 {
		encoded, err := json.Marshal(selectedAnswers)
		if err != nil {
			return nil, err
		}
		out.WriteString(menuAnswerMarker + base64.RawURLEncoding.EncodeToString(encoded) + "\n")
	}
	if len(selected) > 0 {
		encoded, err := json.Marshal(selected)
		if err != nil {
			return nil, err
		}
		out.WriteString(menuWindowsMarker + base64.RawURLEncoding.EncodeToString(encoded) + "\n")
	}
	if len(selectedDrivers) > 0 {
		encoded, err := json.Marshal(selectedDrivers)
		if err != nil {
			return nil, err
		}
		out.WriteString(menuDriverMarker + base64.RawURLEncoding.EncodeToString(encoded) + "\n")
	}
	if len(selectedWIMs) > 0 {
		encoded, err := json.Marshal(selectedWIMs)
		if err != nil {
			return nil, err
		}
		out.WriteString(menuWIMMarker + base64.RawURLEncoding.EncodeToString(encoded) + "\n")
	}
	out.WriteString(menuTheme)
	writeMenuNode(&out, root, title, diagnosticLabel, localTimer, diagnosticsOn, defaultTarget)
	if diagnosticsOn {
		out.WriteString(":diagnostics\n" + "echo " + diagnosticMessage + "\n" + "sleep 3\n" + "goto local\n")
	}
	for _, profile := range profiles {
		writeProfileBoot(&out, profile)
	}
	out.WriteString(":local\nset omb_local 1\niseq ${platform} efi && exit 1 || exit\n")
	return []byte(out.String()), nil
}

func writeMenuNode(out *strings.Builder, node *menuTreeNode, title, diagnosticLabel string, localTimer int, diagnosticsOn bool, defaultTarget string) {
	out.WriteString(":" + node.label + "\n")
	menuTitle := title
	if node.path != "" {
		menuTitle += " / " + node.path
	}
	out.WriteString("menu " + menuTitle + menuTitleSuffix + "\n")
	rows := 0
	item := func(target, text string) {
		out.WriteString("item " + target + " " + text + "\n")
		rows++
	}
	gap := func(text string) {
		if text == "" {
			out.WriteString("item --gap\n")
		} else {
			out.WriteString("item --gap " + text + "\n")
		}
		rows++
	}
	parentLabel := "local"
	if node.parent != nil {
		parentLabel = node.parent.label
		item(parentLabel, ".. Back")
		gap("")
	}
	for _, child := range node.children {
		item(child.label, menuItemText(child.name, ">"))
	}
	for _, profile := range node.profiles {
		item(profile.id, menuItemText(profile.title, profile.hint))
	}
	if node.parent == nil {
		gap("")
		item("local", "Boot local disk")
		if diagnosticsOn {
			item("diagnostics", diagnosticLabel)
		}
	}
	// The key line sits on the last row of an 80x25 screen when the list is
	// short enough, under the list otherwise.
	gap("")
	for rows < menuScreenRows-1 {
		gap("")
	}
	gap(menuFooter)
	if node.parent == nil {
		// Untouched, the machine goes on to its own disk: after Windows
		// Setup reboots it must not wait in the menu.
		if localTimer > 0 {
			out.WriteString("choose --default " + defaultTarget + " --timeout " + strconv.Itoa(localTimer*1000) + " target || goto local\n")
		} else {
			out.WriteString("choose --default local target || goto local\n")
		}
	} else {
		out.WriteString("choose target || goto " + parentLabel + "\n")
	}
	out.WriteString("goto ${target} || goto " + parentLabel + "\n")
	for _, child := range node.children {
		writeMenuNode(out, child, title, diagnosticLabel, localTimer, diagnosticsOn, defaultTarget)
	}
}

func writeProfileBoot(out *strings.Builder, profile menuProfile) {
	base := profile.base
	choiceReport := ""
	installationID := int64(0)
	if raw, ok := strings.CutPrefix(profile.id, "install_"); ok {
		// A failed telemetry request must never prevent boot file downloads.
		choiceReport = "imgfetch --name omb-choice " + base + "/boot/choice?id=" + raw + "&mac=${netX/mac}&uuid=${uuid}&serial=${serial:uristring} && imgfree omb-choice || echo -n\n"
		if id, err := strconv.ParseInt(raw, 10, 64); err == nil && id > 0 {
			installationID = id
		}
	}
	if profile.kind == BootProfileCustomWinPEISO || profile.kind == BootProfileCustomWinPEWIM {
		wim := base + "/assets/windows-profiles/" + fmt.Sprintf("%d", profile.windowsISOID) + "/boot.wim"
		if profile.kind == BootProfileCustomWinPEWIM {
			wim = base + "/assets/windows-boot-images/" + fmt.Sprintf("%d", profile.bootImageID) + "/boot.wim"
		}
		out.WriteString(":" + profile.id + "\n" + choiceReport +
			"kernel " + base + "/assets/windows/wimboot || goto " + profile.id + "_failed\n" +
			"initrd " + wim + " boot.wim || goto " + profile.id + "_failed\n" +
			"boot || goto " + profile.id + "_failed\n" +
			":" + profile.id + "_failed\necho Custom WinPE boot failed\nsleep 5\ngoto local\n")
		return
	}
	if profile.kind == BootProfileWinPEISO {
		prefix := base + "/assets/windows-profiles/" + fmt.Sprintf("%d", profile.windowsISOID) + "/"
		startup, wim := prefix+"omb-setup.cmd", prefix+"boot.wim"
		if profile.driverConfigID > 0 {
			startup = base + "/assets/windows-driver-configs/" + fmt.Sprintf("%d", profile.driverConfigID) + "/omb-setup.cmd"
			wim = base + "/assets/windows-driver-wims/" + profile.driverWIMKey + "/boot.wim"
		}
		files := []windowsInitrdFile{{name: "pecmdmain.ini", url: prefix + "pecmdmain.ini"}, {name: "network_pxe.cmd", url: startup}}
		for _, name := range []string{"bootmgr", "bootx64.efi", "BCD", "boot.sdi"} {
			files = append(files, windowsInitrdFile{name: name, url: prefix + name})
		}
		out.WriteString(":" + profile.id + "\n" + choiceReport +
			"kernel " + base + "/assets/windows/wimboot || goto " + profile.id + "_failed\n" +
			windowsInjectedFiles(profile.id, files...) +
			"initrd " + wim + " boot.wim || goto " + profile.id + "_failed\n" +
			"boot || goto " + profile.id + "_failed\n" +
			":" + profile.id + "_failed\necho Service WinPE boot failed\nsleep 5\ngoto local\n")
		return
	}
	if profile.driverConfigID > 0 {
		configID := fmt.Sprintf("%d", profile.driverConfigID)
		winpeshlURL := windowsWinpeshlURL(base, profile)
		files := []windowsInitrdFile{
			{name: "winpeshl.ini", url: winpeshlURL},
			{name: "omb-setup.cmd", url: base + "/assets/windows-driver-configs/" + configID + "/omb-setup.cmd"},
		}
		if profile.driverAnswerID > 0 {
			files = append(files, windowsInitrdFile{name: "omb-answer.xml", url: windowsAnswerAssetURL(base, profile.driverAnswerID, profile.driverAnswerSHA256, installationID)})
		}
		out.WriteString(":" + profile.id + "\n" + choiceReport +
			"kernel " + base + "/assets/windows/wimboot || goto " + profile.id + "_failed\n" +
			windowsInjectedFiles(profile.id, files...) +
			"initrd " + base + "/assets/windows-driver-wims/" + profile.driverWIMKey + "/boot.wim boot.wim || goto " + profile.id + "_failed\n" +
			"boot || goto " + profile.id + "_failed\n" +
			":" + profile.id + "_failed\necho Windows boot failed\nsleep 5\ngoto local\n")
		return
	}
	if profile.windowsISOID > 0 || profile.kind == BootProfileWindowsWIM {
		winpeshlURL := windowsWinpeshlURL(base, profile)
		startup := windowsStartupURL(base, profile)
		bootWIM := windowsBootWIMURL(base, profile)
		files := []windowsInitrdFile{
			{name: "winpeshl.ini", url: winpeshlURL},
			{name: "omb-setup.cmd", url: startup},
		}
		if profile.answerID > 0 {
			files = append(files, windowsInitrdFile{name: "omb-answer.xml", url: windowsAnswerAssetURL(base, profile.answerID, profile.answerSHA256, installationID)})
		} else if profile.osDriversEnabled && installationID > 0 {
			files = append(files, windowsInitrdFile{name: "omb-answer.xml", url: base + "/boot/os-drivers-answer.xml?installation=" + strconv.FormatInt(installationID, 10) + "&mac=${netX/mac}"})
		}
		out.WriteString(":" + profile.id + "\n" + choiceReport +
			"kernel " + base + "/assets/windows/wimboot || goto " + profile.id + "_failed\n" +
			windowsInjectedFiles(profile.id, files...) +
			"initrd " + bootWIM + " boot.wim || goto " + profile.id + "_failed\n" +
			"boot || goto " + profile.id + "_failed\n" +
			":" + profile.id + "_failed\necho Windows boot failed\nsleep 5\ngoto local\n")
		return
	}
	if profile.kind == BootProfileMemtestISO {
		prefix := base + "/assets/memtest/" + fmt.Sprintf("%d/%s/", profile.memtestSourceID, profile.memtestAssetDigest)
		args := ""
		if profile.memtestCmdline != "" {
			args = " " + profile.memtestCmdline
		}
		out.WriteString(":" + profile.id + "\n" + choiceReport +
			"iseq ${platform} efi && goto " + profile.id + "_efi || goto " + profile.id + "_bios\n" +
			":" + profile.id + "_efi\n" +
			"kernel " + prefix + "memtest64.efi" + args + " || goto " + profile.id + "_failed\n" +
			"boot || goto " + profile.id + "_failed\n" +
			":" + profile.id + "_bios\n" +
			"kernel " + prefix + "memtest64.bin" + args + " || goto " + profile.id + "_failed\n" +
			"boot || goto " + profile.id + "_failed\n" +
			":" + profile.id + "_failed\necho Memtest86+ boot failed\nsleep 5\ngoto local\n")
		return
	}
	if profile.kind == BootProfileLinuxISO {
		prefix := base + fmt.Sprintf("/assets/linux/%d/%s/", profile.linuxSourceID, profile.linuxSourceSHA256)
		repoURL := base + fmt.Sprintf("/assets/linux-repo/%d/%s/", profile.linuxSourceID, profile.linuxSourceSHA256)
		var args []string
		args = append(args, "initrd=initrd")
		failMsg := "Debian boot failed"
		switch profile.linuxFamily {
		case "live_sysrescue":
			failMsg = "SystemRescue boot failed"
			args = append(args,
				"archisobasedir=sysresccd",
				"archiso_http_srv="+repoURL,
				"checksum",
			)
		case "live_clonezilla":
			failMsg = "Clonezilla Live boot failed"
			args = append(args,
				"boot=live",
				"union=overlay",
				"username=user",
				"config",
				"components",
				"quiet",
				"noswap",
				"edd=on",
				"nomodeset",
				`ocs_live_run="ocs-live-general"`,
				`ocs_live_extra_param=""`,
				`ocs_live_batch="no"`,
				"net.ifnames=0",
				"nosplash",
				"noprompt",
				"fetch="+repoURL+"live/filesystem.squashfs",
			)
		case "live_gparted":
			failMsg = "GParted Live boot failed"
			args = append(args,
				"boot=live",
				"union=overlay",
				"username=user",
				"config",
				"components",
				"quiet",
				"noswap",
				"noeject",
				"vga=788",
				"fetch="+repoURL+"live/filesystem.squashfs",
			)
		case "live_debian":
			failMsg = "Debian Live boot failed"
			args = append(args,
				"boot=live",
				"components",
				"quiet",
				"splash",
				"fetch="+repoURL+"live/filesystem.squashfs",
			)
		case "rhel_anaconda":
			failMsg = "Linux Anaconda boot failed"
			args = append(args, "ip=dhcp")
			if profile.linuxRepoMode == "mirror" && profile.linuxMirrorURL != "" {
				args = append(args, "inst.repo=http://"+profile.linuxMirrorURL)
			} else {
				args = append(args, "inst.repo="+repoURL)
			}
			if profile.linuxAnswerID > 0 && validAnswerHash(profile.linuxAnswerSHA256) {
				args = append(args, fmt.Sprintf("inst.ks=%s/boot/linux/%d/%s/mac/${netX/mac:hexraw}/ks.cfg", base, profile.linuxInstallID, profile.linuxAnswerSHA256))
			}
		case "astra_installer":
			failMsg = "Astra Linux boot failed"
			if profile.linuxAnswerID > 0 && validAnswerHash(profile.linuxAnswerSHA256) {
				args = append(args,
					"auto=true",
					"priority=critical",
					"interface=auto",
					"astra-license/license=true",
					"debian-installer/allow_unauthenticated=true",
					fmt.Sprintf("url=%s/boot/linux/%d/%s/mac/${netX/mac:hexraw}/preseed.cfg", base, profile.linuxInstallID, profile.linuxAnswerSHA256),
				)
			} else {
				args = append(args,
					"mirror/country=manual",
					"mirror/protocol=http",
					"mirror/http/hostname="+menuBaseHostPort(base),
					fmt.Sprintf("mirror/http/directory=/assets/linux-repo/%d/%s", profile.linuxSourceID, profile.linuxSourceSHA256),
					"mirror/http/proxy=",
					"apt-setup/cdrom/set-first=false",
					"debian-installer/allow_unauthenticated=true",
				)
			}
		case "alt_propagator":
			failMsg = "ALT Linux boot failed"
			args = append(args,
				fmt.Sprintf("automatic=method:http,network:dhcp,server:%s,directory:/assets/linux-repo/%d/%s", menuBaseHostPort(base), profile.linuxSourceID, profile.linuxSourceSHA256),
				"stagename=altinst",
				"ramdisk_size=131072",
			)
			if profile.linuxAnswerID > 0 && validAnswerHash(profile.linuxAnswerSHA256) {
				args = append(args,
					"ai",
					fmt.Sprintf("curl=%s/boot/linux/%d/%s/mac/${netX/mac:hexraw}/autoinstall.scm", base, profile.linuxInstallID, profile.linuxAnswerSHA256),
				)
			}
		default: // debian_netboot
			if profile.linuxAnswerID > 0 && validAnswerHash(profile.linuxAnswerSHA256) {
				args = append(args,
					"auto=true",
					"priority=critical",
					"interface=auto",
					fmt.Sprintf("url=%s/boot/linux/%d/%s/mac/${netX/mac:hexraw}/preseed.cfg", base, profile.linuxInstallID, profile.linuxAnswerSHA256),
				)
			} else if profile.linuxRepoMode == "iso" && profile.linuxRepoSourceID > 0 && validAnswerHash(profile.linuxRepoSHA256) {
				args = append(args,
					"mirror/country=manual",
					"mirror/protocol=http",
					"mirror/http/hostname="+menuBaseHostPort(base),
					fmt.Sprintf("mirror/http/directory=/assets/linux-repo/%d/%s", profile.linuxRepoSourceID, profile.linuxRepoSHA256),
					"mirror/http/proxy=",
					"apt-setup/cdrom/set-first=false",
					"debian-installer/allow_unauthenticated=true",
				)
			}
		}
		if profile.linuxCmdline != "" {
			args = append(args, profile.linuxCmdline)
		}
		var body strings.Builder
		body.WriteString(":" + profile.id + "\n" + choiceReport)
		body.WriteString("kernel " + prefix + "vmlinuz " + strings.Join(args, " ") + " --- || goto " + profile.id + "_failed\n")
		body.WriteString("initrd " + prefix + "initrd || goto " + profile.id + "_failed\n")
		if profile.linuxHasShim {
			body.WriteString("iseq ${platform} efi && goto " + profile.id + "_efi || goto " + profile.id + "_boot\n")
			body.WriteString(":" + profile.id + "_efi\n")
			body.WriteString("shim " + prefix + "bootx64.efi || goto " + profile.id + "_failed\n")
			body.WriteString(":" + profile.id + "_boot\n")
		}
		body.WriteString("boot || goto " + profile.id + "_failed\n")
		body.WriteString(":" + profile.id + "_failed\necho " + failMsg + "\nsleep 5\ngoto local\n")
		out.WriteString(body.String())
		return
	}
	if profile.kind == BootProfileUbuntuBuiltin || profile.kind == BootProfileUbuntuISO {
		seed := ""
		if profile.autoinstallID > 0 {
			seed = base + ubuntuAutoinstallSeedPath(profile.id, profile.autoinstallSHA256)
		}
		script := ubuntuBootScript(base, profile.id, seed)
		if profile.kind == BootProfileUbuntuISO {
			sourcePath := fmt.Sprintf("%d/%s", profile.ubuntuSourceID, profile.ubuntuSourceSHA256)
			script = ubuntuBootScriptAt(profile.id, seed, base+"/assets/ubuntu/"+sourcePath, base+"/images/ubuntu/"+sourcePath+".iso")
		}
		out.WriteString(strings.Replace(script, ":"+profile.id+"\n", ":"+profile.id+"\n"+choiceReport, 1))
	}
}

func windowsWinpeshlURL(base string, profile menuProfile) string {
	if profile.windowsISOID > 0 {
		return base + "/assets/windows-profiles/" + fmt.Sprintf("%d", profile.windowsISOID) + "/winpeshl.ini"
	}
	if profile.bootImageSource == WIMSourceKindISO && profile.bootImageISOID > 0 {
		return base + "/assets/windows-profiles/" + fmt.Sprintf("%d", profile.bootImageISOID) + "/winpeshl.ini"
	}
	if profile.bootImageID > 0 {
		return base + "/assets/windows-boot-images/" + fmt.Sprintf("%d", profile.bootImageID) + "/winpeshl.ini"
	}
	return base + "/assets/windows/winpeshl.ini"
}

func windowsStartupURL(base string, profile menuProfile) string {
	useAnswerScript := profile.answerID > 0 || profile.osDriversEnabled
	scriptName := "omb-setup.cmd"
	if useAnswerScript {
		scriptName = "omb-answer-setup.cmd"
	}
	if profile.windowsISOID > 0 && profile.installImageID == 0 {
		return base + "/assets/windows-profiles/" + fmt.Sprintf("%d", profile.windowsISOID) + "/" + scriptName
	}
	if profile.windowsISOID > 0 && profile.installImageID > 0 {
		isoSuffix := fmt.Sprintf("-iso-%d.cmd", profile.windowsISOID)
		if useAnswerScript {
			scriptName = "omb-answer-setup" + isoSuffix
		} else {
			scriptName = "omb-setup" + isoSuffix
		}
		return base + "/assets/windows-install-images/" + fmt.Sprintf("%d", profile.installImageID) + "/" + scriptName
	}
	if profile.installImageID > 0 {
		return base + "/assets/windows-install-images/" + fmt.Sprintf("%d", profile.installImageID) + "/" + scriptName
	}
	return base + "/assets/windows-profiles/" + fmt.Sprintf("%d", profile.windowsISOID) + "/" + scriptName
}

func windowsBootWIMURL(base string, profile menuProfile) string {
	if profile.bootImageID > 0 {
		if profile.bootImageSource == WIMSourceKindISO && profile.bootImageISOID > 0 {
			return base + "/assets/windows-profiles/" + fmt.Sprintf("%d", profile.bootImageISOID) + "/boot.wim"
		}
		return base + "/assets/windows-boot-images/" + fmt.Sprintf("%d", profile.bootImageID) + "/boot.wim"
	}
	return base + "/assets/windows-profiles/" + fmt.Sprintf("%d", profile.windowsISOID) + "/boot.wim"
}

func windowsAnswerAssetURL(base string, id int64, sha string, installationID ...int64) string {
	var u string
	if sha != "" {
		u = base + "/assets/windows-answers/" + fmt.Sprintf("%d", id) + "/" + sha + "/omb-answer.xml"
	} else {
		u = base + "/assets/windows-answers/" + fmt.Sprintf("%d", id) + "/omb-answer.xml"
	}
	if len(installationID) > 0 && installationID[0] > 0 {
		u += "?installation=" + strconv.FormatInt(installationID[0], 10) + "&mac=${netX/mac}"
	}
	return u
}

func ubuntuAutoinstallSeedPath(installationKey, digest string) string {
	return "/assets/ubuntu-autoinstall/" + strings.TrimPrefix(installationKey, "install_") + "/" + digest + "/"
}

var menuLocalChoose = regexp.MustCompile(`(?m)^choose --default local(?: --timeout ([0-9]+))? target `)

// menuLocalTimer reads the wait before the main screen boots the local disk
// from a menu script, in seconds; 0 means it waits for a choice. A script
// without the main screen's choose line gets the default.
func menuLocalTimer(script string) int {
	m := menuLocalChoose.FindStringSubmatch(script)
	if m == nil {
		return defaultLocalTimeout
	}
	if m[1] == "" {
		return 0
	}
	ms, err := strconv.Atoi(m[1])
	if err != nil || ms < 1000 {
		return defaultLocalTimeout
	}
	return ms / 1000
}

// localDiskHint is the countdown the preview shows next to "Boot local disk".
func localDiskHint(script string) string {
	if seconds := menuLocalTimer(script); seconds > 0 {
		return "(" + strconv.Itoa(seconds) + ")"
	}
	return ""
}
