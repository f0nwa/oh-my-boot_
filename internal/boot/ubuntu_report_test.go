package boot

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestUbuntuRegistryRecordsBootEventsForAssetsAndISO(t *testing.T) {
	assetDir := t.TempDir()
	regRoot := t.TempDir()
	isoPath, fixture := sourceFixture(t)
	isoData, err := os.ReadFile(isoPath)
	if err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(isoData))
	dest := filepath.Join(assetDir, "ubuntu-sources", "3", digest)
	if err := os.MkdirAll(dest, 0755); err != nil {
		t.Fatal(err)
	}
	fileSizes := map[string]int64{}
	for _, name := range []string{"manifest.json", "vmlinuz", "initrd", "bootx64.efi", "install-sources.yaml"} {
		content, err := os.ReadFile(filepath.Join(fixture, "ubuntu", name))
		if err != nil {
			t.Fatal(err)
		}
		fileSizes[name] = int64(len(content))
		if err := os.WriteFile(filepath.Join(dest, name), content, 0644); err != nil {
			t.Fatal(err)
		}
	}
	config, err := json.Marshal(map[string]any{"id": 3, "sha256": digest, "iso_path": isoPath})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(regRoot, "3.json"), config, 0600); err != nil {
		t.Fatal(err)
	}

	var events []Event
	reg := NewUbuntuRegistry(regRoot, assetDir)
	pub, err := NewPublisher(filepath.Join(assetDir, "menu.ipxe"), []byte("#!ipxe\n"))
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewDynamicHandlerWithTransfers(assetDir, pub, func(e Event) {
		events = append(events, e)
	}, "", NewTransfers(), reg)
	if err != nil {
		t.Fatal(err)
	}

	// GET vmlinuz, initrd, bootx64.efi, and ISO
	paths := []struct {
		method   string
		path     string
		wantKind string
		wantSize int64
	}{
		{http.MethodGet, "/assets/ubuntu/3/" + digest + "/vmlinuz", "asset", fileSizes["vmlinuz"]},
		{http.MethodGet, "/assets/ubuntu/3/" + digest + "/initrd", "asset", fileSizes["initrd"]},
		{http.MethodGet, "/assets/ubuntu/3/" + digest + "/bootx64.efi", "asset", fileSizes["bootx64.efi"]},
		{http.MethodHead, "/images/ubuntu/3/" + digest + ".iso", "iso", 0},
		{http.MethodGet, "/images/ubuntu/3/" + digest + ".iso", "iso", int64(len(isoData))},
	}

	for _, tc := range paths {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.RemoteAddr = "10.30.0.44:50000"
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != http.StatusOK {
			t.Fatalf("%s %s: status %d", tc.method, tc.path, res.Code)
		}
	}

	if len(events) != len(paths) {
		t.Fatalf("recorded %d events, want %d: %+v", len(events), len(paths), events)
	}
	for i, tc := range paths {
		ev := events[i]
		if ev.Kind != tc.wantKind || ev.Path != tc.path || ev.Status != http.StatusOK || ev.Size != tc.wantSize {
			t.Errorf("event[%d] = %+v, want kind=%s path=%s status=200 size=%d", i, ev, tc.wantKind, tc.path, tc.wantSize)
		}
		if tc.method == http.MethodGet && ev.Bytes != tc.wantSize {
			t.Errorf("event[%d].Bytes = %d, want %d", i, ev.Bytes, tc.wantSize)
		}
	}

	// Missing Ubuntu ISO should record 404 event.
	events = nil
	req := httptest.NewRequest(http.MethodGet, "/images/ubuntu/999/"+digest+".iso", nil)
	req.RemoteAddr = "10.30.0.44:50001"
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusNotFound {
		t.Fatalf("missing ISO status = %d, want 404", res.Code)
	}
	if len(events) != 1 || events[0].Kind != "iso" || events[0].Status != http.StatusNotFound {
		t.Fatalf("missing ISO event = %+v", events)
	}
}

func TestInjectUbuntuReporting(t *testing.T) {
	baseYAML := []byte("#cloud-config\nautoinstall:\n  version: 1\n  identity:\n    hostname: lab\n")
	out := injectUbuntuReporting(baseYAML, "10.30.0.1:8080")
	if !strings.HasPrefix(string(out), "#cloud-config\n") {
		t.Fatalf("missing #cloud-config header:\n%s", out)
	}
	var parsed map[string]any
	if err := yaml.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("invalid yaml: %v\n%s", err, out)
	}
	ai := parsed["autoinstall"].(map[string]any)
	rep := ai["reporting"].(map[string]any)
	omb := rep["omb"].(map[string]any)
	if omb["type"] != "webhook" || omb["endpoint"] != "http://10.30.0.1:8080/boot/ubuntu-report" || omb["level"] != "INFO" {
		t.Fatalf("unexpected reporting.omb: %#v", omb)
	}

	// Preserves existing reporting entries without clobbering them.
	withExisting := []byte("#cloud-config\nautoinstall:\n  version: 1\n  reporting:\n    syslog:\n      type: syslog\n      level: DEBUG\n")
	out2 := injectUbuntuReporting(withExisting, "192.168.10.135:8080")
	var parsed2 map[string]any
	if err := yaml.Unmarshal(out2, &parsed2); err != nil {
		t.Fatalf("invalid yaml with existing reporting: %v", err)
	}
	rep2 := parsed2["autoinstall"].(map[string]any)["reporting"].(map[string]any)
	if _, ok := rep2["syslog"]; !ok {
		t.Fatalf("existing syslog reporting lost: %#v", rep2)
	}
	if _, ok := rep2["omb"]; !ok {
		t.Fatalf("omb reporting not added: %#v", rep2)
	}

	// Respects existing reporting.omb if user explicitly defined one.
	withOMB := []byte("#cloud-config\nautoinstall:\n  version: 1\n  reporting:\n    omb:\n      type: webhook\n      endpoint: http://custom/hook\n")
	out3 := injectUbuntuReporting(withOMB, "10.30.0.1:8080")
	if !bytes.Equal(out3, withOMB) {
		t.Fatalf("existing reporting.omb should not be overwritten:\n%s", out3)
	}

	// Invalid host falls back safely without modifying YAML.
	if outBad := injectUbuntuReporting(baseYAML, "10.30.0.1:8080\nevil: true"); !bytes.Equal(outBad, baseYAML) {
		t.Fatalf("malicious host was not rejected:\n%s", outBad)
	}
}

func TestAutoinstallUserDataServeInjectsReportingWebhook(t *testing.T) {
	root := t.TempDir()
	assets, err := NewAutoinstallAssets(root)
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte("#cloud-config\nautoinstall:\n  version: 1\n  identity:\n    hostname: testbox\n")
	digest := autoinstallDigest(raw)
	if _, err := assets.Stage(11, digest, raw); err != nil {
		t.Fatal(err)
	}

	var events []Event
	h, err := NewHandler(root, []byte("#!ipxe\n"), func(e Event) { events = append(events, e) })
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/assets/ubuntu-autoinstall/11/"+digest+"/user-data", nil)
	req.Host = "10.30.0.1:8080"
	req.RemoteAddr = "10.30.0.55:44321"
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.Code)
	}
	if !strings.Contains(res.Body.String(), "http://10.30.0.1:8080/boot/ubuntu-report") {
		t.Fatalf("reporting endpoint missing from served user-data:\n%s", res.Body.String())
	}
	if len(events) != 1 || events[0].Bytes != int64(res.Body.Len()) || events[0].Size != int64(res.Body.Len()) {
		t.Fatalf("event size mismatch: event=%+v bodyLen=%d", events, res.Body.Len())
	}
}

func TestUbuntuReportWebhookEndpoint(t *testing.T) {
	root := t.TempDir()
	var events []Event
	h, err := NewHandler(root, []byte("#!ipxe\n"), func(e Event) { events = append(events, e) })
	if err != nil {
		t.Fatal(err)
	}

	// Non-POST rejected with 405.
	req := httptest.NewRequest(http.MethodGet, "/boot/ubuntu-report", nil)
	req.RemoteAddr = "10.30.0.55:40000"
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /boot/ubuntu-report status = %d, want 405", res.Code)
	}

	// Outside PXE subnet rejected with 404.
	req = httptest.NewRequest(http.MethodPost, "/boot/ubuntu-report", strings.NewReader(`{"name":"subiquity/Install/install","event_type":"start","level":"INFO"}`))
	req.RemoteAddr = "192.168.10.55:40000"
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusNotFound {
		t.Fatalf("outside subnet status = %d, want 404", res.Code)
	}

	// Sequence of Subiquity / Curtin webhook payloads.
	payloads := []string{
		`{"name":"subiquity/Network/_send_update","description":"CHANGE eth0","event_type":"finish","level":"DEBUG","result":"SUCCESS"}`,
		`{"name":"subiquity/Install/install","description":"installing system","event_type":"start","level":"INFO"}`,
		`{"name":"curtin/block-meta","description":"configuring storage","event_type":"start","level":"INFO"}`,
		`{"name":"curtin/block-meta/simple","description":"duplicate storage step","event_type":"start","level":"INFO"}`,
		`{"name":"subiquity/Install/install/curtin_install","description":"extracting image","event_type":"start","level":"INFO"}`,
		`{"name":"subiquity/Install/install/postinstall","description":"installing packages","event_type":"start","level":"INFO"}`,
		`{"name":"subiquity/Late/run","description":"running late-commands","event_type":"start","level":"INFO"}`,
		`{"name":"subiquity/Install/install","description":"installation complete","event_type":"finish","level":"INFO","result":"SUCCESS"}`,
		`{"name":"subiquity/Error/crash","description":"E: Package curl has no installation candidate","event_type":"error","level":"ERROR","result":"FAILURE"}`,
	}
	for _, body := range payloads {
		req := httptest.NewRequest(http.MethodPost, "/boot/ubuntu-report", strings.NewReader(body))
		req.RemoteAddr = "10.30.0.55:40001"
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != http.StatusNoContent {
			t.Fatalf("POST %s: status = %d, want 204", body, res.Code)
		}
	}

	wantStages := []string{"start", "storage", "install", "packages", "late", "done", "error"}
	if len(events) != len(wantStages) {
		t.Fatalf("recorded %d events, want %d: %+v", len(events), len(wantStages), events)
	}
	for i, wantStage := range wantStages {
		ev := events[i]
		if ev.Kind != "ubuntu_install" {
			t.Errorf("event[%d].Kind = %q, want ubuntu_install", i, ev.Kind)
		}
		u, err := url.Parse(ev.Path)
		if err != nil {
			t.Fatalf("event[%d].Path parse error: %v", i, err)
		}
		if got := u.Query().Get("stage"); got != wantStage {
			t.Errorf("event[%d] stage = %q, want %q (path=%s)", i, got, wantStage, ev.Path)
		}
		if wantStage == "error" && ev.Status != http.StatusInternalServerError {
			t.Errorf("error event status = %d, want 500", ev.Status)
		}
		if wantStage == "error" && !strings.Contains(u.Query().Get("desc"), "curl") {
			t.Errorf("error event desc missing: %q", u.Query().Get("desc"))
		}
	}
}

func TestValidReportHostIPv6Brackets(t *testing.T) {
	if validReportHost("2001:db8::1") {
		t.Error("bare IPv6 without brackets must be rejected")
	}
	if validReportHost("[[2001:db8::1]]") {
		t.Error("double-bracketed IPv6 must be rejected")
	}
	if !validReportHost("[2001:db8::1]") {
		t.Error("bracketed IPv6 without port should be accepted")
	}
	if !validReportHost("[2001:db8::1]:8080") {
		t.Error("bracketed IPv6 with port should be accepted")
	}
}
