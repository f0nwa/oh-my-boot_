package boot

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"regexp"
	"strings"
)

var (
	reOfflineServicingSettings = regexp.MustCompile(`(?is)(<settings\b[^>]*\bpass\s*=\s*["']offlineServicing["'][^>]*>)(.*?)(</settings\s*>)`)
	rePnpNonWinPEComponent     = regexp.MustCompile(`(?is)(<component\b[^>]*\bname\s*=\s*["']Microsoft-Windows-PnpCustomizationsNonWinPE["'][^>]*>)(.*?)(</component\s*>)`)
	reDriverPathsClose         = regexp.MustCompile(`(?i)</DriverPaths\s*>`)
	reUnattendClose            = regexp.MustCompile(`(?i)</unattend\s*>`)
)

// injectWindowsOSDriverPaths inserts or merges <DriverPaths> under
// <settings pass="offlineServicing"> / Microsoft-Windows-PnpCustomizationsNonWinPE.
// When rawXML is empty, it generates a minimal unattend.xml containing only
// offlineServicing so interactive Windows Setup still installs the matched drivers.
func injectWindowsOSDriverPaths(rawXML []byte, paths []string) []byte {
	if len(paths) == 0 {
		return rawXML
	}
	entriesXML := buildOSDriverPathEntriesXML(paths)
	if len(bytes.TrimSpace(rawXML)) == 0 {
		return []byte(buildMinimalOSDriversUnattendXML(entriesXML))
	}

	xmlStr := string(rawXML)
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
