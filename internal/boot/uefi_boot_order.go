package boot

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

const maxWindowsAnswerInjectSize = 1 << 20

const ubuntuUEFIBootFirstCmd = `sh -c 'if [ -d /sys/firmware/efi ]; then curtin in-target --target=/target -- sh -c "U=\$(efibootmgr 2>/dev/null | sed -n \"s/^Boot\\([0-9A-Fa-f]\\{4\\}\\)[* ]*ubuntu.*/\\1/Ip\" | head -n1); CUR=\$(efibootmgr 2>/dev/null | sed -n \"s/^BootOrder: *//p\" | head -n1); if [ -n \"\$U\" ]; then REST=\$(echo \"\$CUR\" | tr \",\" \"\\n\" | grep -vx \"\$U\" | paste -sd, -); efibootmgr -o \"\${U}\${REST:+,\$REST}\" || true; fi" || true; fi'`

const windowsUEFIBootFirstPath = `cmd /c bcdedit /set {fwbootmgr} displayorder {bootmgr} /addfirst`

const (
	peBCDEditFailEscaped = `bcdedit.exe /set {fwbootmgr} bootsequence {bootmgr} ^|^| call :fail ^"bcdedit.exe encountered an error.^"`
	peBCDEditWarnEscaped = `bcdedit.exe /set {fwbootmgr} bootsequence {bootmgr} ^|^| echo:Warning: bcdedit skipped.`
	peBCDEditFailPlain   = `bcdedit.exe /set {fwbootmgr} bootsequence {bootmgr} || call :fail "bcdedit.exe encountered an error."`
	peBCDEditWarnPlain   = `bcdedit.exe /set {fwbootmgr} bootsequence {bootmgr} || echo:Warning: bcdedit skipped.`
)

// softenWindowsPEBCDEdit turns the GPT-only bcdedit bootsequence step in
// unattend-generator's X:\pe.cmd from a fatal error into a non-fatal warning.
// When WinPE boots over PXE on a machine with multiple EFI System Partitions
// (for example, a second disk or an attached USB drive), bcdboot.exe /s S:
// succeeds while bcdedit.exe without /store fails with 0xC0000452 (multiple
// indistinguishable devices), aborting an otherwise complete Windows install.
func softenWindowsPEBCDEdit(xmlData []byte) []byte {
	if len(xmlData) == 0 {
		return xmlData
	}
	if !bytes.Contains(xmlData, []byte(peBCDEditFailEscaped)) && !bytes.Contains(xmlData, []byte(peBCDEditFailPlain)) {
		return xmlData
	}
	out := bytes.ReplaceAll(xmlData, []byte(peBCDEditFailEscaped), []byte(peBCDEditWarnEscaped))
	out = bytes.ReplaceAll(out, []byte(peBCDEditFailPlain), []byte(peBCDEditWarnPlain))
	return out
}

// parseUbuntuAutoinstallInstallationID extracts the numeric installation ID
// from an asset name like "ubuntu-autoinstall/7/<sha>/user-data".
func parseUbuntuAutoinstallInstallationID(assetName string) (int64, bool) {
	rest, ok := strings.CutPrefix(assetName, "ubuntu-autoinstall/")
	if !ok {
		return 0, false
	}
	idStr, _, ok := strings.Cut(rest, "/")
	if !ok || idStr == "" {
		return 0, false
	}
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != idStr {
		return 0, false
	}
	return id, true
}

// injectUbuntuUEFIBootFirst updates user-data YAML in memory so UEFI systems
// place the installed Ubuntu entry first in BootOrder. On any parse error it
// returns userData untouched.
func injectUbuntuUEFIBootFirst(userData []byte) []byte {
	if len(userData) == 0 {
		return userData
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(userData, &doc); err != nil {
		return userData
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return userData
	}
	root := doc.Content[0]
	aiNode := yamlMappingLookup(root, "autoinstall")
	if aiNode == nil || aiNode.Kind != yaml.MappingNode {
		return userData
	}

	// Only set storage.grub.reorder_uefi: false when storage does not use
	// shorthand layout: (curtin ignores grub settings alongside layout:).
	if storageNode := yamlMappingLookup(aiNode, "storage"); storageNode != nil && storageNode.Kind == yaml.MappingNode {
		if yamlMappingLookup(storageNode, "layout") == nil {
			grubNode := yamlMappingLookup(storageNode, "grub")
			if grubNode == nil {
				grubNode = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
				storageNode.Content = append(storageNode.Content,
					&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "grub"},
					grubNode,
				)
			}
			if grubNode.Kind == yaml.MappingNode && yamlMappingLookup(grubNode, "reorder_uefi") == nil {
				grubNode.Content = append(grubNode.Content,
					&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "reorder_uefi"},
					&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "false"},
				)
			}
		}
	}

	// Ensure autoinstall.late-commands includes our UEFI efibootmgr command last.
	lateNode := yamlMappingLookup(aiNode, "late-commands")
	if lateNode == nil {
		lateNode = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		aiNode.Content = append(aiNode.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "late-commands"},
			lateNode,
		)
	}
	if lateNode.Kind != yaml.SequenceNode {
		return userData
	}
	alreadyPresent := false
	for _, item := range lateNode.Content {
		if item.Kind == yaml.ScalarNode && strings.Contains(item.Value, "efibootmgr -o") {
			alreadyPresent = true
			break
		}
	}
	if !alreadyPresent {
		lateNode.Content = append(lateNode.Content, &yaml.Node{
			Kind:  yaml.ScalarNode,
			Tag:   "!!str",
			Value: ubuntuUEFIBootFirstCmd,
		})
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return userData
	}
	_ = enc.Close()
	out := buf.Bytes()
	if !bytes.HasPrefix(out, []byte("#cloud-config")) {
		out = append([]byte("#cloud-config\n"), out...)
	}
	if len(out) > MaxAutoinstallUserDataSize {
		return userData
	}
	return out
}

var (
	xmlProcArchPattern   = regexp.MustCompile(`processorArchitecture="([^"]+)"`)
	xmlOrderTagPattern   = regexp.MustCompile(`(?i)<Order>\s*([0-9]+)\s*</Order>`)
	xmlSpecializeOpenRe  = regexp.MustCompile(`(?is)<settings\b[^>]*\bpass\s*=\s*["']specialize["'][^>]*>`)
	xmlDeployCompOpenRe  = regexp.MustCompile(`(?is)<component\b[^>]*\bname\s*=\s*["']Microsoft-Windows-Deployment["'][^>]*>`)
	xmlRunSyncOpenRe     = regexp.MustCompile(`(?is)<RunSynchronous\b[^>]*>`)
)

func xmlIsWellFormed(raw []byte) bool {
	body := bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	dec := xml.NewDecoder(bytes.NewReader(body))
	for {
		_, err := dec.Token()
		if err == io.EOF {
			return true
		}
		if err != nil {
			return false
		}
	}
}

func detectWindowsAnswerArch(s string) string {
	if m := xmlProcArchPattern.FindStringSubmatch(s); len(m) == 2 {
		switch strings.ToLower(m[1]) {
		case "amd64", "x86", "arm64":
			return strings.ToLower(m[1])
		}
	}
	return "amd64"
}

func xmlEscapeString(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}

func windowsRunSyncCommandSnippet(order int, description, cmdPath string) string {
	return fmt.Sprintf(
		"\n        <RunSynchronousCommand wcm:action=\"add\">\n"+
			"          <Order>%d</Order>\n"+
			"          <Description>%s</Description>\n"+
			"          <Path>%s</Path>\n"+
			"          <WillReboot>Never</WillReboot>\n"+
			"        </RunSynchronousCommand>",
		order, xmlEscapeString(description), xmlEscapeString(cmdPath),
	)
}

func windowsDeploymentComponentSnippet(arch string, needWCMNS bool, description, cmdPath string) string {
	ns := ""
	if needWCMNS {
		ns = ` xmlns:wcm="http://schemas.microsoft.com/WMIConfig/2002/State"`
	}
	return fmt.Sprintf(
		"\n    <component name=\"Microsoft-Windows-Deployment\" processorArchitecture=\"%s\" publicKeyToken=\"31bf3856ad364e35\" language=\"neutral\" versionScope=\"nonSxS\"%s>\n"+
			"      <RunSynchronous>%s\n      </RunSynchronous>\n"+
			"    </component>",
		arch, ns, windowsRunSyncCommandSnippet(1, description, cmdPath),
	)
}

var (
	xmlSettingsCloseRe  = regexp.MustCompile(`(?i)</settings>`)
	xmlComponentCloseRe = regexp.MustCompile(`(?i)</component>`)
	xmlRunSyncCloseRe   = regexp.MustCompile(`(?i)</runsynchronous>`)
	xmlUnattendCloseRe  = regexp.MustCompile(`(?i)</unattend>`)
)

// injectWindowsUEFIBootFirst inserts a specialize RunSynchronousCommand that
// moves {bootmgr} first in {fwbootmgr} displayorder. Returns xmlData untouched
// if invalid or already containing a fwbootmgr displayorder command.
func injectWindowsUEFIBootFirst(xmlData []byte) []byte {
	if len(xmlData) == 0 || !xmlIsWellFormed(xmlData) {
		return xmlData
	}
	lower := strings.ToLower(string(bytes.TrimPrefix(xmlData, []byte{0xEF, 0xBB, 0xBF})))
	if strings.Contains(lower, "{fwbootmgr}") && strings.Contains(lower, "displayorder") {
		return xmlData
	}
	return injectWindowsSpecializeRunSync(xmlData, "OMB UEFI boot order", windowsUEFIBootFirstPath)
}

// injectWindowsSpecializeRunSync inserts a specialize RunSynchronousCommand
// into a Windows unattend XML document, returning xmlData untouched on error.
func injectWindowsSpecializeRunSync(xmlData []byte, description, cmdPath string) []byte {
	if len(xmlData) == 0 || !xmlIsWellFormed(xmlData) {
		return xmlData
	}
	bom := []byte{0xEF, 0xBB, 0xBF}
	hasBOM := bytes.HasPrefix(xmlData, bom)
	text := string(bytes.TrimPrefix(xmlData, bom))

	arch := detectWindowsAnswerArch(text)
	hasWCMNS := strings.Contains(text, "xmlns:wcm=")

	var result string
	if specLoc := xmlSpecializeOpenRe.FindStringIndex(text); specLoc != nil {
		// Handle self-closing <settings pass="specialize" />
		specOpen := text[specLoc[0]:specLoc[1]]
		if strings.HasSuffix(strings.TrimSpace(specOpen), "/>") {
			expanded := strings.TrimSuffix(strings.TrimSpace(specOpen), "/>") + ">" +
				windowsDeploymentComponentSnippet(arch, !hasWCMNS, description, cmdPath) + "\n  </settings>"
			result = text[:specLoc[0]] + expanded + text[specLoc[1]:]
		} else {
			specEndLoc := xmlSettingsCloseRe.FindStringIndex(text[specLoc[1]:])
			if specEndLoc == nil {
				return xmlData
			}
			specBodyStart := specLoc[1]
			specBodyEnd := specBodyStart + specEndLoc[0]
			specBody := text[specBodyStart:specBodyEnd]

			if compLoc := xmlDeployCompOpenRe.FindStringIndex(specBody); compLoc != nil {
				compOpen := specBody[compLoc[0]:compLoc[1]]
				if strings.HasSuffix(strings.TrimSpace(compOpen), "/>") {
					ns := ""
					if !hasWCMNS && !strings.Contains(compOpen, "xmlns:wcm=") {
						ns = ` xmlns:wcm="http://schemas.microsoft.com/WMIConfig/2002/State"`
					}
					expanded := strings.TrimSuffix(strings.TrimSpace(compOpen), "/>") + ns +
						">\n      <RunSynchronous>" + windowsRunSyncCommandSnippet(1, description, cmdPath) + "\n      </RunSynchronous>\n    </component>"
					result = text[:specBodyStart+compLoc[0]] + expanded + text[specBodyStart+compLoc[1]:]
				} else {
					compEndLoc := xmlComponentCloseRe.FindStringIndex(specBody[compLoc[1]:])
					if compEndLoc == nil {
						return xmlData
					}
					compBodyStart := specBodyStart + compLoc[1]
					compBodyEnd := compBodyStart + compEndLoc[0]
					compBody := text[compBodyStart:compBodyEnd]

					// Ensure xmlns:wcm is visible on the component if absent from document.
					prefix := text[:compBodyStart]
					if !hasWCMNS && !strings.Contains(compOpen, "xmlns:wcm=") {
						insertAt := specBodyStart + compLoc[1] - 1
						prefix = text[:insertAt] + ` xmlns:wcm="http://schemas.microsoft.com/WMIConfig/2002/State">`
					}

					if rsLoc := xmlRunSyncOpenRe.FindStringIndex(compBody); rsLoc != nil {
						rsOpen := compBody[rsLoc[0]:rsLoc[1]]
						if strings.HasSuffix(strings.TrimSpace(rsOpen), "/>") {
							expanded := "<RunSynchronous>" + windowsRunSyncCommandSnippet(1, description, cmdPath) + "\n      </RunSynchronous>"
							result = prefix + compBody[:rsLoc[0]] + expanded + compBody[rsLoc[1]:] + text[compBodyEnd:]
						} else {
							rsEndLoc := xmlRunSyncCloseRe.FindStringIndex(compBody[rsLoc[1]:])
							if rsEndLoc == nil {
								return xmlData
							}
							rsInner := compBody[rsLoc[1] : rsLoc[1]+rsEndLoc[0]]
							maxOrder := 0
							for _, m := range xmlOrderTagPattern.FindAllStringSubmatch(rsInner, -1) {
								if n, err := strconv.Atoi(m[1]); err == nil && n > maxOrder {
									maxOrder = n
								}
							}
							insertPos := rsLoc[1] + rsEndLoc[0]
							result = prefix + compBody[:insertPos] + windowsRunSyncCommandSnippet(maxOrder+1, description, cmdPath) + "\n      " + compBody[insertPos:] + text[compBodyEnd:]
						}
					} else {
						result = prefix + compBody + "\n      <RunSynchronous>" + windowsRunSyncCommandSnippet(1, description, cmdPath) + "\n      </RunSynchronous>\n    " + text[compBodyEnd:]
					}
				}
			} else {
				result = text[:specBodyEnd] + windowsDeploymentComponentSnippet(arch, !hasWCMNS, description, cmdPath) + "\n  " + text[specBodyEnd:]
			}
		}
	} else {
		allCloses := xmlUnattendCloseRe.FindAllStringIndex(text, -1)
		if len(allCloses) == 0 {
			return xmlData
		}
		closeIdx := allCloses[len(allCloses)-1][0]
		block := fmt.Sprintf("  <settings pass=\"specialize\">%s\n  </settings>\n", windowsDeploymentComponentSnippet(arch, !hasWCMNS, description, cmdPath))
		result = text[:closeIdx] + block + text[closeIdx:]
	}

	out := []byte(result)
	if hasBOM {
		out = append(append([]byte(nil), bom...), out...)
	}
	if !xmlIsWellFormed(out) {
		return xmlData
	}
	return out
}
