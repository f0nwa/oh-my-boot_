package boot

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"html"
	"regexp"
	"strings"
)

var (
	reOfflineServicingSelfClose = regexp.MustCompile(`(?is)<settings\b[^>]*\bpass\s*=\s*["']offlineServicing["'][^>]*/>`)
	reOfflineServicingSettings  = regexp.MustCompile(`(?is)(<settings\b[^>]*\bpass\s*=\s*["']offlineServicing["'][^>/]*>)(.*?)(</settings\s*>)`)
	rePnpNonWinPEComponent      = regexp.MustCompile(`(?is)(<component\b[^>]*\bname\s*=\s*["']Microsoft-Windows-PnpCustomizationsNonWinPE["'][^>]*>)(.*?)(</component\s*>)`)
	reDriverPathsClose          = regexp.MustCompile(`(?i)</DriverPaths\s*>`)
	reUnattendClose             = regexp.MustCompile(`(?i)</unattend\s*>`)

	reWindowsPESettings    = regexp.MustCompile(`(?is)(<settings\b[^>]*\bpass\s*=\s*["']windowsPE["'][^>/]*>)(.*?)(</settings\s*>)`)
	reRunSynchronousBlock  = regexp.MustCompile(`(?is)(<RunSynchronous\b[^>]*>)(.*?)(</RunSynchronous\s*>)`)
	reRunSyncCommand       = regexp.MustCompile(`(?is)<RunSynchronousCommand\b[^>]*>.*?</RunSynchronousCommand\s*>`)
	reRunSyncPath          = regexp.MustCompile(`(?is)<Path\b[^>]*>(.*?)</Path\s*>`)
	reRunSyncOrder         = regexp.MustCompile(`(?is)<Order\b[^>]*>.*?</Order\s*>`)
	rePEApplyDirDrive      = regexp.MustCompile(`(?i)/ApplyDir:([A-Za-z]):\\`)
	rePERebootEcho         = regexp.MustCompile(`(?i)echo:wpeutil(?:\.exe)?\s+reboot`)
	rePECmdAppendParenLine = regexp.MustCompile(`(?is)^(cmd\.exe\s+/c\s+>>X:\\pe\.cmd\s+)\((.*)\)$`)
)

// injectWindowsOSDriverPaths inserts or merges <DriverPaths> under
// <settings pass="offlineServicing"> / Microsoft-Windows-PnpCustomizationsNonWinPE.
// When the answer file uses unattend-generator's X:\pe.cmd (which applies install.wim
// via DISM and reboots directly, bypassing setup.exe's offlineServicing pass), it also
// injects X:\omb-drv.cmd calls into X:\pe.cmd right before wpeutil.exe reboot so the
// matched OS driver packs are installed into the offline Windows image via DISM.
// When rawXML is empty, it generates a minimal unattend.xml containing only
// offlineServicing so interactive Windows Setup still installs the matched drivers.
func injectWindowsOSDriverPaths(rawXML []byte, paths []string) []byte {
	return injectWindowsOSDriverPathsWithReport(rawXML, paths, "", "")
}

// injectWindowsOSDriverPathsWithReport inserts <DriverPaths> into offlineServicing
// and, when X:\pe.cmd is present, injects X:\omb-drv.cmd with optional live HTTP
// status reporting back to reportHost (/boot/os-drivers-report).
func injectWindowsOSDriverPathsWithReport(rawXML []byte, paths []string, reportHost, reportMAC string) []byte {
	if len(paths) == 0 {
		return rawXML
	}
	targets := make([]OSDriverTarget, 0, len(paths))
	for _, p := range paths {
		lbl := p
		if idx := strings.LastIndexAny(p, `\/`); idx >= 0 && idx+1 < len(p) {
			lbl = p[idx+1:]
		}
		targets = append(targets, OSDriverTarget{Path: p, Label: lbl, Recurse: true})
	}
	return injectWindowsOSDriverTargetsWithReport(rawXML, targets, reportHost, reportMAC)
}

func injectWindowsOSDriverTargets(rawXML []byte, targets []OSDriverTarget) []byte {
	return injectWindowsOSDriverTargetsWithReport(rawXML, targets, "", "")
}

func injectWindowsOSDriverTargetsWithReport(rawXML []byte, targets []OSDriverTarget, reportHost, reportMAC string) []byte {
	if len(targets) == 0 {
		return rawXML
	}
	var recursivePaths []string
	for _, t := range targets {
		if t.Recurse && t.Path != "" {
			recursivePaths = append(recursivePaths, t.Path)
		}
	}
	if len(bytes.TrimSpace(rawXML)) == 0 {
		if len(recursivePaths) == 0 {
			return rawXML
		}
		entriesXML := buildOSDriverPathEntriesXML(recursivePaths)
		return []byte(buildMinimalOSDriversUnattendXML(entriesXML))
	}

	out := rawXML
	if len(recursivePaths) > 0 {
		entriesXML := buildOSDriverPathEntriesXML(recursivePaths)
		out = injectOfflineServicingDriverPaths(out, entriesXML)
	}
	out = injectPECmdOSDrivers(out, targets, reportHost, reportMAC)
	return out
}

func injectOfflineServicingDriverPaths(rawXML []byte, entriesXML string) []byte {
	xmlStr := string(rawXML)

	// Case 0: self-closing <settings pass="offlineServicing" />.
	if loc := reOfflineServicingSelfClose.FindStringIndex(xmlStr); loc != nil {
		settingsXML := buildOSDriverSettingsXML(entriesXML)
		return []byte(xmlStr[:loc[0]] + settingsXML + xmlStr[loc[1]:])
	}

	// Case 1: offlineServicing pass already exists.
	if loc := reOfflineServicingSettings.FindStringSubmatchIndex(xmlStr); loc != nil {
		passBodyStart, passBodyEnd := loc[4], loc[5]
		passBody := xmlStr[passBodyStart:passBodyEnd]

		// Case 1a: PnpCustomizationsNonWinPE component already exists inside offlineServicing.
		if compLoc := rePnpNonWinPEComponent.FindStringSubmatchIndex(passBody); compLoc != nil {
			compBodyStart, compBodyEnd := compLoc[4], compLoc[5]
			compBody := passBody[compBodyStart:compBodyEnd]
			var newCompBody string
			if closeLoc := reDriverPathsClose.FindStringIndex(compBody); closeLoc != nil {
				newCompBody = compBody[:closeLoc[0]] + entriesXML + compBody[closeLoc[0]:]
			} else {
				newCompBody = compBody + "\n      <DriverPaths>\n" + entriesXML + "      </DriverPaths>\n    "
			}
			newPassBody := passBody[:compBodyStart] + newCompBody + passBody[compBodyEnd:]
			return []byte(xmlStr[:passBodyStart] + newPassBody + xmlStr[passBodyEnd:])
		}

		// Case 1b: offlineServicing exists without PnpCustomizationsNonWinPE.
		compXML := buildOSDriverComponentXML(entriesXML)
		return []byte(xmlStr[:passBodyEnd] + "\n" + compXML + "\n  " + xmlStr[passBodyEnd:])
	}

	// Case 2: No offlineServicing pass — insert before </unattend>.
	if closeLoc := reUnattendClose.FindStringIndex(xmlStr); closeLoc != nil {
		settingsXML := buildOSDriverSettingsXML(entriesXML)
		return []byte(xmlStr[:closeLoc[0]] + "\n" + settingsXML + "\n" + xmlStr[closeLoc[0]:])
	}

	// Fallback: unrecognized XML, return unmodified rather than corrupting it.
	return rawXML
}

// injectPECmdOSDrivers augments unattend-generator's X:\pe.cmd (when present in windowsPE)
// with an X:\omb-drv.cmd helper that runs dism.exe /Add-Driver for each matched OS driver path
// right before wpeutil.exe reboot. Every generated <Path> stays well below Windows Setup's
// 259-character MAX_PATH limit.
func injectPECmdOSDrivers(rawXML []byte, targets []OSDriverTarget, reportHost, reportMAC string) []byte {
	if len(rawXML) == 0 || len(targets) == 0 {
		return rawXML
	}
	xmlStr := string(rawXML)
	if strings.Contains(strings.ToLower(xmlStr), `x:\omb-drv.cmd`) {
		return rawXML
	}

	peLoc := reWindowsPESettings.FindStringSubmatchIndex(xmlStr)
	if peLoc == nil {
		return rawXML
	}
	peBodyStart, peBodyEnd := peLoc[4], peLoc[5]
	peBody := xmlStr[peBodyStart:peBodyEnd]

	rsLoc := reRunSynchronousBlock.FindStringSubmatchIndex(peBody)
	if rsLoc == nil {
		return rawXML
	}
	rsBodyStart, rsBodyEnd := rsLoc[4], rsLoc[5]
	rsBody := peBody[rsBodyStart:rsBodyEnd]
	rsLower := strings.ToLower(rsBody)
	if !strings.Contains(rsLower, `x:\pe.cmd`) || !rePERebootEcho.MatchString(rsBody) {
		return rawXML
	}

	winDrive := "W"
	if dm := rePEApplyDirDrive.FindStringSubmatch(rsBody); len(dm) == 2 {
		winDrive = strings.ToUpper(dm[1])
	}

	cmdMatches := reRunSyncCommand.FindAllString(rsBody, -1)
	if len(cmdMatches) == 0 {
		return rawXML
	}

	indent := "\t\t\t\t"
	if idx := strings.Index(rsBody, "<RunSynchronousCommand"); idx > 0 {
		if nl := strings.LastIndexByte(rsBody[:idx], '\n'); nl >= 0 {
			indent = rsBody[nl+1 : idx]
		}
	}
	lineEnding := "\n"
	if strings.Contains(rsBody, "\r\n") {
		lineEnding = "\r\n"
	}

	var (
		rebuilt         []string
		injectedReboot  bool
		injectedExecDrv bool
	)
	drvSetupCmds := buildPECmdOSDriverSetupCommands(targets, winDrive, reportHost, reportMAC)

	for _, cmdXML := range cmdMatches {
		pathMatch := reRunSyncPath.FindStringSubmatch(cmdXML)
		if len(pathMatch) < 2 {
			rebuilt = append(rebuilt, cmdXML)
			continue
		}
		pathText := strings.TrimSpace(html.UnescapeString(pathMatch[1]))
		pathLower := strings.ToLower(pathText)

		// 1. Insert call X:\omb-drv.cmd immediately before echo:wpeutil.exe reboot in X:\pe.cmd.
		if !injectedReboot && strings.Contains(pathLower, `>>x:\pe.cmd`) && rePERebootEcho.MatchString(pathText) {
			parts := splitPERebootCommand(pathText)
			for _, p := range parts {
				rebuilt = append(rebuilt, formatRunSyncCommand(indent, lineEnding, 0, p))
			}
			injectedReboot = true
			continue
		}

		// 2. Write X:\omb-drv.cmd right before cmd.exe /c "X:\pe.cmd" runs.
		if !injectedExecDrv && strings.Contains(pathLower, `x:\pe.cmd`) && !strings.Contains(pathLower, `>>x:\pe.cmd`) {
			for _, drvPath := range drvSetupCmds {
				rebuilt = append(rebuilt, formatRunSyncCommand(indent, lineEnding, 0, drvPath))
			}
			injectedExecDrv = true
		}

		rebuilt = append(rebuilt, cmdXML)
	}

	if !injectedReboot || !injectedExecDrv {
		return rawXML
	}

	var b strings.Builder
	b.WriteString(lineEnding)
	for i, cmdXML := range rebuilt {
		orderTag := fmt.Sprintf("<Order>%d</Order>", i+1)
		renumbered := reRunSyncOrder.ReplaceAllString(cmdXML, orderTag)
		b.WriteString(indent)
		b.WriteString(strings.TrimLeft(renumbered, " \t"))
		b.WriteString(lineEnding)
	}
	closingIndent := indent
	if len(closingIndent) > 0 && (closingIndent[len(closingIndent)-1] == '\t' || closingIndent[len(closingIndent)-1] == ' ') {
		closingIndent = strings.TrimSuffix(closingIndent, "\t")
	}
	b.WriteString(closingIndent)

	newPEBody := peBody[:rsBodyStart] + b.String() + peBody[rsBodyEnd:]
	return []byte(xmlStr[:peBodyStart] + newPEBody + xmlStr[peBodyEnd:])
}

func splitPERebootCommand(pathText string) []string {
	callLine := `cmd.exe /c >>X:\pe.cmd echo:call X:\omb-drv.cmd`
	if m := rePECmdAppendParenLine.FindStringSubmatch(pathText); len(m) == 3 {
		prefix, inner := m[1], m[2]
		loc := rePERebootEcho.FindStringIndex(inner)
		if loc != nil {
			before := strings.TrimRight(strings.TrimSuffix(strings.TrimSpace(inner[:loc[0]]), "&"), " ")
			after := strings.TrimSpace(inner[loc[0]:])
			var out []string
			if before != "" {
				out = append(out, prefix+"("+before+")")
			}
			out = append(out, callLine)
			if after != "" {
				out = append(out, prefix+"("+after+")")
			}
			return out
		}
	}
	return []string{callLine, pathText}
}

func buildPECmdOSDriverSetupCommands(targets []OSDriverTarget, winDrive, reportHost, reportMAC string) []string {
	logPath := winDrive + `:\Windows\Panther\omb-drivers.log`
	pantherDir := winDrive + `:\Windows\Panther`
	host := sanitizeReportEndpointHost(reportHost)
	normMAC, _ := NormalizeMAC(reportMAC)
	lines := []string{
		"@echo off",
		`chcp 65001 >nul 2>&1`,
		`if not exist "` + pantherDir + `" mkdir "` + pantherDir + `"`,
	}
	if host != "" {
		reportURL := "http://" + host + "/boot/os-drivers-report"
		if normMAC != "" {
			reportURL += "?mac=" + normMAC
		} else {
			reportURL += "?mac=unknown"
		}
		lines = append(lines, `set "OMB_URL=`+reportURL+`"`)
	}
	hasFlat := false
	const osDriversPrefix = `Y:\os-drivers\`
	lines = append(lines, `set "OMB_R=Y:\os-drivers"`)
	for _, t := range targets {
		rel := strings.TrimPrefix(t.Path, osDriversPrefix)
		if t.Recurse {
			lines = append(lines, `call :add "`+rel+`"`)
		} else {
			hasFlat = true
			lines = append(lines, `call :add_flat "`+rel+`"`)
		}
	}
	lines = append(lines,
		"goto :eof",
		":add",
		`set "OMB_REC=/Recurse"`,
		`goto :check`,
	)
	if hasFlat {
		lines = append(lines,
			":add_flat",
			`set "OMB_REC="`,
		)
	}
	lines = append(lines,
		":check",
		`set "OMB_P=%OMB_R%\%~1"`,
		`set "OMB_L=%~1"`,
		`set "OMB_L=%OMB_L:\=/%"`,
		`if exist "%OMB_P%" goto :run`,
		`echo [OMB] Missing folder: %OMB_P% >>`+logPath,
		`if defined OMB_URL cscript.exe //nologo //b X:\omb-ping.vbs "%OMB_URL%&pack=%OMB_L%&status=missing&code=2" >nul 2>&1`,
		"goto :eof",
		":run",
		`echo [OMB] Adding drivers: %OMB_P%`,
		`echo [OMB] Adding drivers: %OMB_P% >>`+logPath,
		`dism.exe /Add-Driver /Image:`+winDrive+`:\ /Driver:"%OMB_P%" %OMB_REC% >>`+logPath+` 2>&1`,
		`set "OMB_RC=%errorlevel%"`,
		`echo [OMB] Exit code: %OMB_RC% >>`+logPath,
		`set "OMB_ST=ok"`,
		`if not "%OMB_RC%"=="0" set "OMB_ST=error"`,
		`if defined OMB_URL cscript.exe //nologo //b X:\omb-ping.vbs "%OMB_URL%&pack=%OMB_L%&status=%OMB_ST%&code=%OMB_RC%" >nul 2>&1`,
		"goto :eof",
	)

	cmds := make([]string, 0, len(lines)+6)
	if host != "" {
		vbsLines := []string{
			"On Error Resume Next",
			`Set h=CreateObject("WinHttp.WinHttpRequest.5.1")`,
			`If Not IsObject(h) Then Set h=CreateObject("MSXML2.ServerXMLHTTP")`,
			"h.SetTimeouts 3000,3000,3000,5000",
			`h.Open "GET",WScript.Arguments(0),False`,
			"h.Send",
		}
		for i, line := range vbsLines {
			redir := ">>"
			if i == 0 {
				redir = ">"
			}
			cmds = append(cmds, `cmd.exe /c `+redir+`X:\omb-ping.vbs echo:`+escapeCmdEchoLine(line))
		}
	}
	for i, line := range lines {
		redir := ">>"
		if i == 0 {
			redir = ">"
		}
		cmds = append(cmds, `cmd.exe /c `+redir+`X:\omb-drv.cmd echo:`+escapeCmdEchoLine(line))
	}
	return cmds
}

func escapeCmdEchoLine(line string) string {
	var b strings.Builder
	b.Grow(len(line) + 16)
	for _, r := range line {
		if strings.ContainsRune(`^&<>|%)"`, r) {
			b.WriteByte('^')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func formatRunSyncCommand(indent, lineEnding string, order int, pathText string) string {
	var esc bytes.Buffer
	_ = xml.EscapeText(&esc, []byte(pathText))
	innerIndent := indent + "\t"
	return "<RunSynchronousCommand wcm:action=\"add\">" + lineEnding +
		innerIndent + fmt.Sprintf("<Order>%d</Order>", order) + lineEnding +
		innerIndent + "<Path>" + esc.String() + "</Path>" + lineEnding +
		indent + "</RunSynchronousCommand>"
}

func buildOSDriverPathEntriesXML(paths []string) string {
	var b strings.Builder
	for i, p := range paths {
		var esc bytes.Buffer
		_ = xml.EscapeText(&esc, []byte(p))
		fmt.Fprintf(&b, "        <PathAndCredentials wcm:action=\"add\" wcm:keyValue=\"omb-%d\">\n", i+1)
		fmt.Fprintf(&b, "          <Path>%s</Path>\n", esc.String())
		b.WriteString("        </PathAndCredentials>\n")
	}
	return b.String()
}

func buildOSDriverComponentXML(entriesXML string) string {
	return "    <component name=\"Microsoft-Windows-PnpCustomizationsNonWinPE\" processorArchitecture=\"amd64\" publicKeyToken=\"31bf3856ad364e35\" language=\"neutral\" versionScope=\"nonSxS\" xmlns:wcm=\"http://schemas.microsoft.com/WMIConfig/2002/State\">\n" +
		"      <DriverPaths>\n" +
		entriesXML +
		"      </DriverPaths>\n" +
		"    </component>"
}

func buildOSDriverSettingsXML(entriesXML string) string {
	return "  <settings pass=\"offlineServicing\">\n" +
		buildOSDriverComponentXML(entriesXML) + "\n" +
		"  </settings>"
}

func buildMinimalOSDriversUnattendXML(entriesXML string) string {
	return "<?xml version=\"1.0\" encoding=\"utf-8\"?>\n" +
		"<unattend xmlns=\"urn:schemas-microsoft-com:unattend\" xmlns:wcm=\"http://schemas.microsoft.com/WMIConfig/2002/State\">\n" +
		buildOSDriverSettingsXML(entriesXML) + "\n" +
		"</unattend>\n"
}
