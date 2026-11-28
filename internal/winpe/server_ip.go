package winpe

import (
	"bytes"
	"fmt"
	"net/netip"
	"regexp"
)

// ShareName is the Samba share name used by WinPE clients to access mounted
// Windows installation media and Strelec service images.
const ShareName = "ombwinpe"

var (
	winpeShareUNC  = regexp.MustCompile(`\\\\[0-9]{1,3}(?:\.[0-9]{1,3}){3}\\(?:ombisos|ombwinpe)\b`)
	legacyShareUNC = regexp.MustCompile(`(\\\\[0-9]{1,3}(?:\.[0-9]{1,3}){3})\\ombisos\b`)
)

// UpdateStartupServerIP rewrites any \\<ipv4>\ombwinpe (or legacy \ombisos)
// UNC host in a WinPE template or prepared startup script to the configured
// PXE server IP and current share name.
func UpdateStartupServerIP(script []byte, serverIP string) ([]byte, bool, error) {
	if serverIP == "" {
		return append([]byte(nil), script...), false, nil
	}
	addr, err := netip.ParseAddr(serverIP)
	if err != nil || !addr.Is4() {
		return nil, false, fmt.Errorf("invalid WinPE server IP %q", serverIP)
	}
	target := []byte(`\\` + addr.String() + `\` + ShareName)
	if !winpeShareUNC.Match(script) {
		return append([]byte(nil), script...), false, nil
	}
	updated := winpeShareUNC.ReplaceAll(script, target)
	return updated, !bytes.Equal(updated, script), nil
}

// MigrateStartupShareName rewrites legacy \\<ipv4>\ombisos UNC paths in a
// WinPE template or startup script to \\<ipv4>\ombwinpe without changing the
// server IP or any other setting.
func MigrateStartupShareName(script []byte) ([]byte, bool) {
	if !legacyShareUNC.Match(script) {
		return append([]byte(nil), script...), false
	}
	updated := legacyShareUNC.ReplaceAll(script, []byte("${1}\\"+ShareName))
	return updated, !bytes.Equal(updated, script)
}
