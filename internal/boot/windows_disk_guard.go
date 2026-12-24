package boot

import (
	"fmt"
	"html"
	"regexp"
	"strings"
)

const (
	ombDiskGuardVBS = `X:\omb-disk.vbs`
	ombDiskGuardCMD = `X:\omb-disk.cmd`
	ombDiskGuardOut = `X:\omb-disk.out`
)

var (
	rePEDiskpartCreateStart = regexp.MustCompile(`(?i)echo:\^>X:\\(?:GPT|MBR|diskpart)\.txt\s*\(`)
	rePESelectDiskZero      = regexp.MustCompile(`(?i)echo:echo:SELECT\s+DISK(?:\s*=\s*|\s+)0\b`)
	reDirectSelectDiskZero  = regexp.MustCompile(`(?i)SELECT\s+DISK(?:\s*=\s*|\s+)0\b`)
	reDiskpartExecCmd       = regexp.MustCompile(`(?i)\bdiskpart(?:\.exe)?"?\s+/s\b`)
	rePEHasTargetDiskScript = regexp.MustCompile(`(?i)(?:x:\\target\.vbs|set\s+\^?"target_disk=)`)
)

// guardWindowsPEDiskZero protects attached USB/removable drives from being wiped
// by legacy or fixed-index Windows answer files that hardcode SELECT DISK=0.
//
// Two formats are supported:
//  1. unattend-generator's X:\pe.cmd with hardcoded SELECT DISK=0 (and no custom
//     target disk script): rewrites SELECT DISK=0 to SELECT DISK=%TARGET_DISK%
//     and invokes X:\omb-disk.cmd (backed by X:\omb-disk.vbs) right before
//     generating the diskpart script, so Windows installs onto the single
//     internal non-USB disk even when a flash drive is enumerated as Disk 0.
//  2. Legacy windowsPE RunSynchronous scripts with X:\diskpart.txt (SELECT DISK=0)
//     and static <InstallTo><DiskID>0</DiskID>: inserts a pre-flight check of
//     Disk 0 right before diskpart.exe /s so a USB/removable Disk 0 is never
//     wiped and the operator gets a clear message to unplug the flash drive.
func guardWindowsPEDiskZero(rawXML []byte) []byte {
	if len(rawXML) == 0 {
		return rawXML
	}
	xmlStr := string(rawXML)
	if strings.Contains(strings.ToLower(xmlStr), strings.ToLower(ombDiskGuardVBS)) {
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

	var out []byte
	switch {
	case strings.Contains(rsLower, `x:\pe.cmd`):
		out = guardPECmdDiskZero(xmlStr, peBody, peBodyStart, peBodyEnd, rsBody, rsBodyStart, rsBodyEnd)
	case reDirectSelectDiskZero.MatchString(rsBody) && reDiskpartExecCmd.MatchString(rsBody):
		out = guardLegacyDiskpartZero(xmlStr, peBody, peBodyStart, peBodyEnd, rsBody, rsBodyStart, rsBodyEnd)
	default:
		return rawXML
	}
	if len(out) == 0 || !xmlIsWellFormed(out) {
		return rawXML
	}
	return out
}

func guardPECmdDiskZero(xmlStr, peBody string, peBodyStart, peBodyEnd int, rsBody string, rsBodyStart, rsBodyEnd int) []byte {
	if rePEHasTargetDiskScript.MatchString(rsBody) || !rePESelectDiskZero.MatchString(rsBody) {
		return nil
	}
	cmdMatches := reRunSyncCommand.FindAllString(rsBody, -1)
	if len(cmdMatches) == 0 {
		return nil
	}
	indent, lineEnding := detectRunSyncFormatting(rsBody)
	setupCmds := buildWindowsDiskGuardSetupCommands(true)

	var (
		rebuilt         []string
		insertedCall    bool
		replacedSelect0 bool
		insertedSetup   bool
	)

	for _, cmdXML := range cmdMatches {
		pathMatch := reRunSyncPath.FindStringSubmatch(cmdXML)
		if len(pathMatch) < 2 {
			rebuilt = append(rebuilt, cmdXML)
			continue
		}
		pathText := strings.TrimSpace(html.UnescapeString(pathMatch[1]))
		pathLower := strings.ToLower(pathText)

		// 1. Write X:\omb-disk.vbs and X:\omb-disk.cmd right before cmd.exe /c "X:\pe.cmd".
		if !insertedSetup && strings.Contains(pathLower, `x:\pe.cmd`) && !strings.Contains(pathLower, `>>x:\pe.cmd`) {
			for _, p := range setupCmds {
				rebuilt = append(rebuilt, formatRunSyncCommand(indent, lineEnding, 0, p))
			}
			insertedSetup = true
			rebuilt = append(rebuilt, cmdXML)
			continue
		}

		if strings.Contains(pathLower, `>>x:\pe.cmd`) {
			updated := pathText
			if rePESelectDiskZero.MatchString(updated) {
				updated = rePESelectDiskZero.ReplaceAllString(updated, `echo:echo:SELECT DISK=^%TARGET_DISK^%`)
				replacedSelect0 = true
			}
			if !insertedCall && rePEDiskpartCreateStart.MatchString(updated) {
				parts := splitPEDiskpartCreateCommand(updated)
				for _, p := range parts {
					for _, chunk := range splitLongPEAppendCommand(p) {
						rebuilt = append(rebuilt, formatRunSyncCommand(indent, lineEnding, 0, chunk))
					}
				}
				insertedCall = true
				continue
			}
			if updated != pathText {
				for _, chunk := range splitLongPEAppendCommand(updated) {
					rebuilt = append(rebuilt, formatRunSyncCommand(indent, lineEnding, 0, chunk))
				}
				continue
			}
		}

		rebuilt = append(rebuilt, cmdXML)
	}

	if !insertedCall || !replacedSelect0 || !insertedSetup {
		return nil
	}
	return rebuildRunSyncXML(xmlStr, peBody, peBodyStart, peBodyEnd, rsBodyStart, rsBodyEnd, indent, lineEnding, rebuilt)
}

func guardLegacyDiskpartZero(xmlStr, peBody string, peBodyStart, peBodyEnd int, rsBody string, rsBodyStart, rsBodyEnd int) []byte {
	cmdMatches := reRunSyncCommand.FindAllString(rsBody, -1)
	if len(cmdMatches) == 0 {
		return nil
	}
	indent, lineEnding := detectRunSyncFormatting(rsBody)
	setupCmds := buildWindowsDiskGuardSetupCommands(false)
	checkCmd := `cmd.exe /c "cscript.exe //E:vbscript ` + ombDiskGuardVBS + ` //Nologo check0 || ( pause & exit /b 1 )"`

	var (
		rebuilt       []string
		insertedCheck bool
	)

	for _, cmdXML := range cmdMatches {
		pathMatch := reRunSyncPath.FindStringSubmatch(cmdXML)
		if len(pathMatch) >= 2 && !insertedCheck {
			pathText := strings.TrimSpace(html.UnescapeString(pathMatch[1]))
			if reDiskpartExecCmd.MatchString(pathText) {
				for _, p := range setupCmds {
					rebuilt = append(rebuilt, formatRunSyncCommand(indent, lineEnding, 0, p))
				}
				rebuilt = append(rebuilt, formatRunSyncCommand(indent, lineEnding, 0, checkCmd))
				insertedCheck = true
			}
		}
		rebuilt = append(rebuilt, cmdXML)
	}

	if !insertedCheck {
		return nil
	}
	return rebuildRunSyncXML(xmlStr, peBody, peBodyStart, peBodyEnd, rsBodyStart, rsBodyEnd, indent, lineEnding, rebuilt)
}

func splitPEDiskpartCreateCommand(pathText string) []string {
	callLine := `cmd.exe /c >>X:\pe.cmd echo:call ` + ombDiskGuardCMD + ` ^|^| call :fail ^"Could not determine safe target disk.^"`
	if m := rePECmdAppendParenLine.FindStringSubmatch(pathText); len(m) == 3 {
		prefix, inner := m[1], m[2]
		if loc := rePEDiskpartCreateStart.FindStringIndex(inner); loc != nil {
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

const maxWindowsPERunSyncPathLen = 250

// splitLongPEAppendCommand splits a "cmd.exe /c >>X:\pe.cmd (...)" command at
// an "&echo:" boundary when rewriting SELECT DISK=0 to SELECT DISK=^%TARGET_DISK^%
// would push the line near Windows Setup's 259-character <Path> limit.
func splitLongPEAppendCommand(pathText string) []string {
	if len(pathText) <= maxWindowsPERunSyncPathLen {
		return []string{pathText}
	}
	m := rePECmdAppendParenLine.FindStringSubmatch(pathText)
	if len(m) != 3 {
		return []string{pathText}
	}
	prefix, inner := m[1], m[2]
	mid := len(inner) / 2
	const sep = "&echo:"
	bestIdx := -1
	bestDist := len(inner)
	for offset := 0; offset < len(inner); {
		idx := strings.Index(inner[offset:], sep)
		if idx < 0 {
			break
		}
		pos := offset + idx
		dist := pos - mid
		if dist < 0 {
			dist = -dist
		}
		if pos > 0 && dist < bestDist {
			bestDist = dist
			bestIdx = pos
		}
		offset = pos + len(sep)
	}
	if bestIdx <= 0 {
		return []string{pathText}
	}
	left := prefix + "(" + inner[:bestIdx] + ")"
	right := prefix + "(" + inner[bestIdx+1:] + ")"
	var out []string
	out = append(out, splitLongPEAppendCommand(left)...)
	out = append(out, splitLongPEAppendCommand(right)...)
	return out
}

func detectRunSyncFormatting(rsBody string) (indent, lineEnding string) {
	indent = "\t\t\t\t"
	if idx := strings.Index(rsBody, "<RunSynchronousCommand"); idx > 0 {
		if nl := strings.LastIndexByte(rsBody[:idx], '\n'); nl >= 0 {
			indent = rsBody[nl+1 : idx]
		}
	}
	lineEnding = "\n"
	if strings.Contains(rsBody, "\r\n") {
		lineEnding = "\r\n"
	}
	return indent, lineEnding
}

func rebuildRunSyncXML(xmlStr, peBody string, peBodyStart, peBodyEnd, rsBodyStart, rsBodyEnd int, indent, lineEnding string, rebuilt []string) []byte {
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

func buildWindowsDiskGuardSetupCommands(includeCMD bool) []string {
	vbsLines := []string{
		"On Error Resume Next",
		`Set w=GetObject("winmgmts:\\.\root\cimv2")`,
		`Set ds=w.InstancesOf("Win32_DiskDrive")`,
		`If Err.Number<>0 Then WScript.Echo "WMI error: " & Err.Description : WScript.Quit 1`,
		`m=""`,
		`If WScript.Arguments.Count>0 Then m=LCase(WScript.Arguments(0))`,
		`Set a=CreateObject("Scripting.Dictionary")`,
		`s=""`,
		`For Each d In ds`,
		`it="" : If Not IsNull(d.InterfaceType) Then it=CStr(d.InterfaceType)`,
		`mt="" : If Not IsNull(d.MediaType) Then mt=CStr(d.MediaType)`,
		`md="" : If Not IsNull(d.Model) Then md=CStr(d.Model)`,
		`ok=(it="IDE" Or it="SCSI") And mt="Fixed hard disk media"`,
		`If IsNull(d.Size) Then ok=False Else If CDbl(d.Size)<=0 Then ok=False`,
		`info="Disk " & d.Index & ": " & it & " / " & mt & " / " & md`,
		`s=s & info & vbCrLf`,
		`If m="check0" And d.Index=0 Then`,
		`If ok Then WScript.Quit 0`,
		`WScript.Echo "Disk 0 is USB/removable (" & info & "). Unplug USB drive and reboot."`,
		`WScript.Quit 1`,
		`End If`,
		`If ok Then a.Add d.Index,""`,
		`Next`,
		`If m="check0" Then WScript.Echo "Disk 0 not found." & vbCrLf & s : WScript.Quit 1`,
		`If a.Count=1 Then WScript.Echo Join(a.Keys) : WScript.Quit 0`,
		`If a.Count=0 Then WScript.Echo "No fixed internal disk found (USB skipped)." & vbCrLf & s : WScript.Quit 1`,
		`WScript.Echo "Several internal disks found (" & Join(a.Keys,", ") & ")." & vbCrLf & s : WScript.Quit 1`,
	}

	cmds := make([]string, 0, len(vbsLines)+10)
	for i, line := range vbsLines {
		redir := ">>"
		if i == 0 {
			redir = ">"
		}
		cmds = append(cmds, `cmd.exe /c `+redir+ombDiskGuardVBS+` echo:`+escapeCmdEchoLine(line))
	}

	if includeCMD {
		cmdLines := []string{
			"@echo off",
			`cscript.exe //E:vbscript "` + ombDiskGuardVBS + `" //Nologo >` + ombDiskGuardOut,
			`if errorlevel 1 (`,
			`type ` + ombDiskGuardOut,
			`exit /b 1`,
			`)`,
			`for /f %%t in (` + ombDiskGuardOut + `) do set "TARGET_DISK=%%t"`,
			`if not defined TARGET_DISK exit /b 1`,
			`echo [OMB] Selected internal disk: %TARGET_DISK%`,
			`exit /b 0`,
		}
		for i, line := range cmdLines {
			redir := ">>"
			if i == 0 {
				redir = ">"
			}
			cmds = append(cmds, `cmd.exe /c `+redir+ombDiskGuardCMD+` echo:`+escapeCmdEchoLine(line))
		}
	}

	return cmds
}
