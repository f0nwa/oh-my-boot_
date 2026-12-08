package control

import (
	"testing"
	"time"
)

func TestNormalizeSoftwarePackageAndSuccessCodes(t *testing.T) {
	p, err := normalizeSoftwarePackage(SoftwarePackage{
		Slug:           "7Zip-X64",
		Name:           "7-Zip 24.09",
		TargetOS:       "windows",
		ActionMode:     "install",
		ExecContext:    "system",
		InstallCommand: "msiexec /i 7z.msi /qn",
	})
	if err != nil {
		t.Fatalf("normalizeSoftwarePackage: %v", err)
	}
	if p.Slug != "7zip-x64" || p.SuccessCodes != "0,3010" || p.TimeoutSeconds != 600 {
		t.Fatalf("unexpected normalized package: %+v", p)
	}
	codes := parseSuccessCodes("0, 3010, 1641, 0")
	if len(codes) != 3 || codes[0] != 0 || codes[1] != 3010 || codes[2] != 1641 {
		t.Fatalf("unexpected success codes: %+v", codes)
	}

	if _, err := normalizeSoftwarePackage(SoftwarePackage{
		Slug:       "../evil",
		ActionMode: "copy",
	}); err == nil {
		t.Fatalf("expected error for unsafe slug")
	}

	if _, err := normalizeSoftwarePackage(SoftwarePackage{
		Slug:       "no-cmd",
		ActionMode: "install",
	}); err == nil {
		t.Fatalf("expected error for missing install command")
	}
}

func TestEvaluateMachineAttentionSoftwareErrors(t *testing.T) {
	now := time.Now().UTC()
	m := MachineInfo{
		MAC:                             "aa:bb:cc:dd:ee:10",
		LastReportID:                    7,
		LastReportAt:                    &now,
		LastReportSoftwareFailedCount:   2,
		LastReportSoftwareFailedPreview: "VPN (exit 1603)",
	}
	p := DefaultMachineAttentionPolicy()
	st := EvaluateMachineAttention(m, p, langRU)
	if !st.Active || !st.HasSoftwareErrors || st.Severity != "error" {
		t.Fatalf("expected active error attention for software failures, got %+v", st)
	}

	p.CheckSoftwareErrors = false
	stOff := EvaluateMachineAttention(m, p, langRU)
	if stOff.Active || stOff.HasSoftwareErrors {
		t.Fatalf("expected no attention when CheckSoftwareErrors=false, got %+v", stOff)
	}
}
