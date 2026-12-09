package boot

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSoftwarePolicyManifestFileAndReportSummary(t *testing.T) {
	dir := t.TempDir()
	assetsDir := filepath.Join(dir, "assets")
	swRoot := filepath.Join(dir, "software")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pkgDir := filepath.Join(swRoot, "7zip-x64")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	payload := []byte("fake-7zip-installer")
	if err := os.WriteFile(filepath.Join(pkgDir, "7z.msi"), payload, 0o644); err != nil {
		t.Fatal(err)
	}

	pub, err := NewPublisher(filepath.Join(dir, "menu.ipxe"), []byte("#!ipxe\n"))
	if err != nil {
		t.Fatal(err)
	}
	pub.SetAccess(NewAccessPolicyManager(filepath.Join(dir, "access.json"), "192.0.2.0/24"))
	pub.SetAfterInstall(NewAfterInstallManager(filepath.Join(dir, "after.json")))
	tokStore := NewMemoryInstallReportTokenStore()
	pub.SetInstallReportTokenStore(tokStore)
	pub.SetSoftware(NewSoftwareManager(filepath.Join(dir, "software-policy.json"), swRoot))

	ctrl := ControlHandler(pub, nil, nil)

	// 1. PUT /software/policy
	pol := SoftwarePolicy{
		Packages: map[string]SoftwarePolicyPackage{
			"7zip-x64": {
				Slug:           "7zip-x64",
				Name:           "7-Zip 24.09",
				TargetOS:       "windows",
				ActionMode:     SoftwareActionInstall,
				ExecContext:    SoftwareContextSystem,
				InstallCommand: "msiexec /i 7z.msi /qn",
				Files:          []SoftwarePolicyFile{{Path: "7z.msi", Size: int64(len(payload)), SHA256: "abc"}},
			},
		},
		Installations: map[int64][]string{
			42: {"7zip-x64"},
		},
	}
	polBody, _ := json.Marshal(pol)
	reqPut := httptest.NewRequest(http.MethodPut, "/software/policy", bytes.NewReader(polBody))
	recPut := httptest.NewRecorder()
	ctrl.ServeHTTP(recPut, reqPut)
	if recPut.Code != http.StatusOK {
		t.Fatalf("PUT /software/policy status=%d body=%s", recPut.Code, recPut.Body.String())
	}

	// 2. Issue token for installation 42
	rawTok, tokHash, err := GenerateInstallReportToken()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := tokStore.CreateInstallReportToken(context.Background(), InstallReportToken{
		TokenHash:      tokHash,
		MAC:            "aa:bb:cc:dd:ee:01",
		MachineKey:     "uuid:11111111-2222-3333-4444-555555555555",
		InstallationID: 42,
		OSKind:         InstallReportOSWindows,
		CreatedAt:      now,
		ExpiresAt:      now.Add(8 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	var recorded []Event
	transfers := NewTransfers()
	h, err := NewDynamicHandlerWithTransfers(assetsDir, pub, func(e Event) { recorded = append(recorded, e) }, "", transfers)
	if err != nil {
		t.Fatal(err)
	}

	// 3. Manifest without token -> 401
	reqNoTok := httptest.NewRequest(http.MethodGet, "/boot/software/manifest", nil)
	reqNoTok.RemoteAddr = "192.0.2.50:12345"
	recNoTok := httptest.NewRecorder()
	h.ServeHTTP(recNoTok, reqNoTok)
	if recNoTok.Code != http.StatusUnauthorized {
		t.Fatalf("manifest without token = %d, want 401", recNoTok.Code)
	}

	// 4. Manifest with valid token -> 200 (token NOT consumed)
	reqMan := httptest.NewRequest(http.MethodGet, "/boot/software/manifest?token="+rawTok, nil)
	reqMan.RemoteAddr = "192.0.2.50:12345"
	recMan := httptest.NewRecorder()
	h.ServeHTTP(recMan, reqMan)
	if recMan.Code != http.StatusOK {
		t.Fatalf("manifest status=%d body=%s", recMan.Code, recMan.Body.String())
	}
	var man SoftwareManifest
	if err := json.Unmarshal(recMan.Body.Bytes(), &man); err != nil {
		t.Fatal(err)
	}
	if len(man.Packages) != 1 || man.Packages[0].Slug != "7zip-x64" {
		t.Fatalf("unexpected manifest: %+v", man)
	}

	// 5. File download with token -> 200 and accurate byte/status/machine_key event
	reqFile := httptest.NewRequest(http.MethodGet, "/boot/software/file/7zip-x64/7z.msi?token="+rawTok, nil)
	reqFile.RemoteAddr = "192.0.2.50:12345"
	recFile := httptest.NewRecorder()
	h.ServeHTTP(recFile, reqFile)
	if recFile.Code != http.StatusOK || recFile.Body.String() != string(payload) {
		t.Fatalf("file download status=%d body=%q", recFile.Code, recFile.Body.String())
	}
	if len(recorded) != 1 || recorded[0].Kind != "software" || recorded[0].Status != http.StatusOK ||
		recorded[0].Bytes != int64(len(payload)) || recorded[0].Size != int64(len(payload)) ||
		recorded[0].MachineKey != "uuid:11111111-2222-3333-4444-555555555555" {
		t.Fatalf("unexpected software download event: %+v", recorded)
	}

	// 5b. Live per-package status report does not consume token and records software_run
	reqSwRep := httptest.NewRequest(http.MethodPost, "/boot/software/report?token="+rawTok+"&slug=7zip-x64&context=system&status=installed&code=0", nil)
	reqSwRep.RemoteAddr = "192.0.2.50:12345"
	recSwRep := httptest.NewRecorder()
	h.ServeHTTP(recSwRep, reqSwRep)
	if recSwRep.Code != http.StatusNoContent {
		t.Fatalf("software report status=%d body=%s", recSwRep.Code, recSwRep.Body.String())
	}
	if len(recorded) != 2 || recorded[1].Kind != "software_run" ||
		recorded[1].MachineKey != "uuid:11111111-2222-3333-4444-555555555555" ||
		!strings.Contains(recorded[1].Path, "slug=7zip-x64") ||
		!strings.Contains(recorded[1].Path, "status=installed") ||
		!strings.Contains(recorded[1].Path, "code=0") ||
		!strings.Contains(recorded[1].Path, "installation=42") {
		t.Fatalf("unexpected software_run event: %+v", recorded)
	}

	// 6. POST /boot/install-report with software results consumes token and populates summary
	repBody := `{"token":"` + rawTok + `","hostname":"NB-01","sw":[{"slug":"7zip-x64","name":"7-Zip 24.09","context":"system","status":"failed","exit_code":1603,"duration_ms":1200,"message":"exit 1603"}]}`
	reqRep := httptest.NewRequest(http.MethodPost, "/boot/install-report", strings.NewReader(repBody))
	reqRep.RemoteAddr = "192.0.2.50:12345"
	recRep := httptest.NewRecorder()
	h.ServeHTTP(recRep, reqRep)
	if recRep.Code != http.StatusOK {
		t.Fatalf("install-report status=%d body=%s", recRep.Code, recRep.Body.String())
	}

	// 7. After report, token is consumed -> manifest returns 401
	recMan2 := httptest.NewRecorder()
	h.ServeHTTP(recMan2, reqMan)
	if recMan2.Code != http.StatusUnauthorized {
		t.Fatalf("manifest after consume = %d, want 401", recMan2.Code)
	}

	// 8. Summary includes SoftwareFailedCount = 1
	summaries, err := tokStore.LatestReportSummaries(context.Background())
	if err != nil || len(summaries) != 1 || summaries[0].SoftwareFailedCount != 1 {
		t.Fatalf("summaries = %+v, err=%v", summaries, err)
	}
}
