package boot

import (
	"regexp"
	"strings"
)

var (
	smbiosUUIDRe     = regexp.MustCompile(`^[0-9a-f-]{8,64}$`)
	serialKeyCleanRe = regexp.MustCompile(`[^a-z0-9._:-]+`)
)

// CleanSMBIOSValue trims an SMBIOS string and discards well-known OEM
// placeholders that are not real machine identifiers.
func CleanSMBIOSValue(v string) string {
	v = strings.TrimSpace(v)
	switch strings.ToLower(v) {
	case "",
		"to be filled by o.e.m.",
		"default string",
		"system serial number",
		"system product name",
		"system manufacturer",
		"system version",
		"not specified",
		"not settable",
		"not present",
		"none",
		"n/a",
		"unknown",
		"0",
		"00000000",
		"000000000000",
		"123456789",
		"1234567890",
		"0123456789",
		"00000000-0000-0000-0000-000000000000",
		"ffffffff-ffff-ffff-ffff-ffffffffffff",
		"03000200-0400-0500-0006-000700080009":
		return ""
	}
	return v
}

// NormalizeSMBIOSUUID returns a lowercased, validated SMBIOS UUID suitable for
// identifying a physical machine, or "" if the value is empty or a placeholder.
func NormalizeSMBIOSUUID(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	if v == "" || CleanSMBIOSValue(v) == "" {
		return ""
	}
	if !smbiosUUIDRe.MatchString(v) {
		return ""
	}
	hexOnly := strings.ReplaceAll(v, "-", "")
	if len(hexOnly) < 8 {
		return ""
	}
	// Reject all-same-character UUIDs like 0000..., ffff..., 1111...
	first := hexOnly[0]
	allSame := true
	for i := 1; i < len(hexOnly); i++ {
		if hexOnly[i] != first {
			allSame = false
			break
		}
	}
	if allSame {
		return ""
	}
	return v
}

// normalizeSerialKey converts a validated SMBIOS serial into a compact,
// URL-safe key fragment (2..80 chars) or returns "".
func normalizeSerialKey(raw string) string {
	v := CleanSMBIOSValue(raw)
	if v == "" {
		return ""
	}
	v = strings.ToLower(v)
	v = serialKeyCleanRe.ReplaceAllString(v, "-")
	v = strings.Trim(v, "-")
	if len(v) < 2 {
		return ""
	}
	if len(v) > 80 {
		v = v[:80]
	}
	// Reject repeated single-character serials like "0000000" or "-------".
	first := v[0]
	allSame := true
	for i := 1; i < len(v); i++ {
		if v[i] != first {
			allSame = false
			break
		}
	}
	if allSame {
		return ""
	}
	return v
}

// ComputeMachineKey computes the canonical cross-service machine key using the
// precedence: SMBIOS UUID -> SMBIOS serial -> MAC address.
func ComputeMachineKey(uuid, serial, mac string) string {
	if u := NormalizeSMBIOSUUID(uuid); u != "" {
		return "uuid:" + u
	}
	if s := normalizeSerialKey(serial); s != "" {
		return "serial:" + s
	}
	if m, ok := NormalizeMAC(mac); ok {
		return "mac:" + m
	}
	return ""
}

// NormalizeMachineKey validates and normalizes a machine_key ("uuid:...",
// "serial:...", "mac:..."). A bare MAC address is accepted and normalized to
// "mac:<mac>".
func NormalizeMachineKey(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	lower := strings.ToLower(raw)
	switch {
	case strings.HasPrefix(lower, "uuid:"):
		if u := NormalizeSMBIOSUUID(raw[5:]); u != "" {
			return "uuid:" + u, true
		}
		return "", false
	case strings.HasPrefix(lower, "serial:"):
		if s := normalizeSerialKey(raw[7:]); s != "" {
			return "serial:" + s, true
		}
		return "", false
	case strings.HasPrefix(lower, "mac:"):
		if m, ok := NormalizeMAC(raw[4:]); ok {
			return "mac:" + m, true
		}
		return "", false
	default:
		if m, ok := NormalizeMAC(raw); ok {
			return "mac:" + m, true
		}
		return "", false
	}
}

// IsHardwareMachineKey reports whether key identifies a machine by hardware
// SMBIOS (UUID or serial) rather than by MAC fallback.
func IsHardwareMachineKey(key string) bool {
	return strings.HasPrefix(key, "uuid:") || strings.HasPrefix(key, "serial:")
}
