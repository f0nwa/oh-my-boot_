package boot

import "testing"

func TestComputeMachineKey(t *testing.T) {
	tests := []struct {
		name   string
		uuid   string
		serial string
		mac    string
		want   string
	}{
		{
			name:   "valid uuid wins over serial and mac",
			uuid:   "4C4C4544-0058-4B10-8032-B7C04F4A5133",
			serial: "7XK2JQ3",
			mac:    "00:E0:4C:68:01:2A",
			want:   "uuid:4c4c4544-0058-4b10-8032-b7c04f4a5133",
		},
		{
			name:   "zero uuid falls back to serial",
			uuid:   "00000000-0000-0000-0000-000000000000",
			serial: "7XK2JQ3",
			mac:    "00:e0:4c:68:01:2a",
			want:   "serial:7xk2jq3",
		},
		{
			name:   "all-f uuid falls back to serial",
			uuid:   "FFFFFFFF-FFFF-FFFF-FFFF-FFFFFFFFFFFF",
			serial: "PF4A91K2",
			mac:    "00:e0:4c:68:01:2a",
			want:   "serial:pf4a91k2",
		},
		{
			name:   "ami placeholder uuid falls back to serial",
			uuid:   "03000200-0400-0500-0006-000700080009",
			serial: "CZJ91204AB",
			mac:    "bc:24:11:52:02:37",
			want:   "serial:czj91204ab",
		},
		{
			name:   "repeated char uuid falls back to mac when serial is oem placeholder",
			uuid:   "11111111-1111-1111-1111-111111111111",
			serial: "To be filled by O.E.M.",
			mac:    "bc:24:11:52:02:37",
			want:   "mac:bc:24:11:52:02:37",
		},
		{
			name:   "not settable uuid and default string serial fall back to mac",
			uuid:   "Not Settable",
			serial: "Default string",
			mac:    "BC-24-11-52-02-37",
			want:   "mac:bc:24:11:52:02:37",
		},
		{
			name:   "placeholder serial 123456789 falls back to mac",
			uuid:   "",
			serial: "123456789",
			mac:    "00:e0:4c:68:01:2a",
			want:   "mac:00:e0:4c:68:01:2a",
		},
		{
			name:   "serial with spaces is normalized",
			uuid:   "",
			serial: " 7XK2 JQ3 ",
			mac:    "00:e0:4c:68:01:2a",
			want:   "serial:7xk2-jq3",
		},
		{
			name:   "single char serial falls back to mac",
			uuid:   "",
			serial: "1",
			mac:    "00:e0:4c:68:01:2a",
			want:   "mac:00:e0:4c:68:01:2a",
		},
		{
			name:   "all empty returns empty",
			uuid:   "",
			serial: "",
			mac:    "",
			want:   "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ComputeMachineKey(tc.uuid, tc.serial, tc.mac); got != tc.want {
				t.Fatalf("ComputeMachineKey(%q, %q, %q) = %q, want %q", tc.uuid, tc.serial, tc.mac, got, tc.want)
			}
		})
	}
}

func TestNormalizeMachineKey(t *testing.T) {
	valid := map[string]string{
		"uuid:4C4C4544-0058-4B10-8032-B7C04F4A5133": "uuid:4c4c4544-0058-4b10-8032-b7c04f4a5133",
		"serial:7XK2 JQ3":                           "serial:7xk2-jq3",
		"mac:BC-24-11-52-02-37":                     "mac:bc:24:11:52:02:37",
		"bc:24:11:52:02:37":                         "mac:bc:24:11:52:02:37",
	}
	for in, want := range valid {
		got, ok := NormalizeMachineKey(in)
		if !ok || got != want {
			t.Fatalf("NormalizeMachineKey(%q) = (%q, %v), want (%q, true)", in, got, ok, want)
		}
	}

	invalid := []string{
		"",
		"uuid:00000000-0000-0000-0000-000000000000",
		"uuid:03000200-0400-0500-0006-000700080009",
		"serial:To be filled by O.E.M.",
		"mac:not-a-mac",
		"other:1234",
	}
	for _, in := range invalid {
		if got, ok := NormalizeMachineKey(in); ok {
			t.Fatalf("NormalizeMachineKey(%q) = (%q, true), want false", in, got)
		}
	}

	if !IsHardwareMachineKey("uuid:4c4c4544-0058-4b10-8032-b7c04f4a5133") {
		t.Fatal("expected uuid key to be hardware key")
	}
	if !IsHardwareMachineKey("serial:7xk2jq3") {
		t.Fatal("expected serial key to be hardware key")
	}
	if IsHardwareMachineKey("mac:bc:24:11:52:02:37") {
		t.Fatal("expected mac key not to be hardware key")
	}
}

func TestLocalBootAndInstallReportsIsolatedByMachineKey(t *testing.T) {
	const sharedMAC = "00:e0:4c:68:01:2a"
	const keyA = "uuid:4c4c4544-0000-0000-0000-000000000001"
	const keyB = "uuid:4c4c4544-0000-0000-0000-000000000002"

	lb := NewMemoryLocalBootStore()
	if err := lb.SetLocalBootChoice(t.Context(), LocalBootMark{
		MachineKey:     keyA,
		MAC:            sharedMAC,
		InstallationID: 10,
	}); err != nil {
		t.Fatal(err)
	}
	if _, found, err := lb.GetLocalBootMark(t.Context(), keyA); err != nil || !found {
		t.Fatalf("expected mark for keyA, found=%v err=%v", found, err)
	}
	if _, found, err := lb.GetLocalBootMark(t.Context(), keyB); err != nil || found {
		t.Fatalf("keyB must not see keyA mark on shared MAC, found=%v err=%v", found, err)
	}

	rs := NewMemoryInstallReportTokenStore()
	if err := rs.SaveInstallReport(t.Context(), InstallReportRecord{
		MachineKey: keyA,
		MAC:        sharedMAC,
		OSKind:     InstallReportOSWindows,
		Hostname:   "NB-DEV-042",
		Serial:     "7XK2JQ3",
		Detail:     InstallReportDetail{Hardware: &InstallReportHardware{CPU: &InstallReportCPU{Model: "Intel i7"}}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := rs.SaveInstallReport(t.Context(), InstallReportRecord{
		MachineKey: keyB,
		MAC:        sharedMAC,
		OSKind:     InstallReportOSWindows,
		Hostname:   "NB-BUH-11",
		Serial:     "PF4A91K2",
		Detail:     InstallReportDetail{Hardware: &InstallReportHardware{CPU: &InstallReportCPU{Model: "AMD Ryzen 7"}}},
	}); err != nil {
		t.Fatal(err)
	}
	recA, foundA, err := rs.LatestInstallReport(t.Context(), keyA)
	if err != nil || !foundA || recA.Hostname != "NB-DEV-042" {
		t.Fatalf("keyA report = (%+v, %v, %v)", recA, foundA, err)
	}
	recB, foundB, err := rs.LatestInstallReport(t.Context(), keyB)
	if err != nil || !foundB || recB.Hostname != "NB-BUH-11" {
		t.Fatalf("keyB report = (%+v, %v, %v)", recB, foundB, err)
	}
	sums, err := rs.LatestReportSummaries(t.Context())
	if err != nil || len(sums) != 2 {
		t.Fatalf("LatestReportSummaries = %d (err=%v), want 2 distinct machines", len(sums), err)
	}
}
