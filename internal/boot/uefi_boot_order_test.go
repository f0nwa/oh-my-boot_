package boot

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestInjectUbuntuUEFIBootFirst(t *testing.T) {
	t.Run("full storage config adds reorder_uefi and late-command", func(t *testing.T) {
		raw := []byte("#cloud-config\nautoinstall:\n  version: 1\n  storage:\n    config:\n      - type: disk\n        id: disk0\n  late-commands:\n    - echo custom\n")
		out := injectUbuntuUEFIBootFirst(raw)
		if !bytes.HasPrefix(out, []byte("#cloud-config\n")) {
			t.Fatalf("missing #cloud-config header:\n%s", out)
		}
		var doc map[string]any
		if err := yaml.Unmarshal(out, &doc); err != nil {
			t.Fatalf("invalid output YAML: %v\n%s", err, out)
		}
		ai := doc["autoinstall"].(map[string]any)
		storage := ai["storage"].(map[string]any)
		grub := storage["grub"].(map[string]any)
		if v, ok := grub["reorder_uefi"].(bool); !ok || v {
			t.Fatalf("expected storage.grub.reorder_uefi=false, got %#v", grub["reorder_uefi"])
		}
		late := ai["late-commands"].([]any)
		if len(late) != 2 || late[0] != "echo custom" {
			t.Fatalf("unexpected late-commands: %#v", late)
		}
		if !strings.Contains(late[1].(string), "efibootmgr") || !strings.Contains(late[1].(string), "/sys/firmware/efi") {
			t.Fatalf("expected efibootmgr command last, got %v", late[1])
		}
		// Idempotent on second call.
		out2 := injectUbuntuUEFIBootFirst(out)
		var doc2 map[string]any
		if err := yaml.Unmarshal(out2, &doc2); err != nil {
			t.Fatalf("second pass invalid YAML: %v", err)
		}
		if len(doc2["autoinstall"].(map[string]any)["late-commands"].([]any)) != 2 {
			t.Fatalf("not idempotent:\n%s", out2)
		}
	})

	t.Run("shorthand storage layout skips reorder_uefi but adds late-command", func(t *testing.T) {
		raw := []byte("#cloud-config\nautoinstall:\n  version: 1\n  storage:\n    layout:\n      name: direct\n")
		out := injectUbuntuUEFIBootFirst(raw)
		var doc map[string]any
		if err := yaml.Unmarshal(out, &doc); err != nil {
			t.Fatalf("invalid output YAML: %v", err)
		}
		ai := doc["autoinstall"].(map[string]any)
		storage := ai["storage"].(map[string]any)
		if _, hasGrub := storage["grub"]; hasGrub {
			t.Fatalf("must not add storage.grub when layout is used:\n%s", out)
		}
		late := ai["late-commands"].([]any)
		if len(late) != 1 || !strings.Contains(late[0].(string), "efibootmgr") {
			t.Fatalf("expected efibootmgr late-command, got %#v", late)
		}
	})

	t.Run("anchors preserved and broken YAML returned untouched", func(t *testing.T) {
		anchored := []byte("#cloud-config\nautoinstall:\n  version: 1\n  identity: &id001\n    hostname: test\n  extra: *id001\n")
		out := injectUbuntuUEFIBootFirst(anchored)
		var doc map[string]any
		if err := yaml.Unmarshal(out, &doc); err != nil {
			t.Fatalf("anchored YAML broken: %v\n%s", err, out)
		}
		broken := []byte("autoinstall:\n  version: [1, 2\n")
		if got := injectUbuntuUEFIBootFirst(broken); !bytes.Equal(got, broken) {
			t.Fatalf("broken YAML was modified")
		}
	})
}

func validateXMLWellFormed(t *testing.T, raw []byte) {
	t.Helper()
	dec := xml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})))
	for {
		_, err := dec.Token()
		if err == io.EOF {
			return
		}
		if err != nil {
			t.Fatalf("invalid XML: %v\n%s", err, raw)
		}
	}
}

func TestInjectWindowsUEFIBootFirst(t *testing.T) {
	t.Run("appends RunSynchronousCommand with next Order inside existing specialize RunSynchronous", func(t *testing.T) {
		raw := []byte(`<?xml version="1.0" encoding="utf-8"?>
<unattend xmlns="urn:schemas-microsoft-com:unattend" xmlns:wcm="http://schemas.microsoft.com/WMIConfig/2002/State">
  <settings pass="specialize">
    <component name="Microsoft-Windows-Deployment" processorArchitecture="amd64" publicKeyToken="31bf3856ad364e35" language="neutral" versionScope="nonSxS">
      <RunSynchronous>
        <RunSynchronousCommand wcm:action="add">
          <Order>1</Order>
          <Path>cmd /c echo first</Path>
        </RunSynchronousCommand>
        <RunSynchronousCommand wcm:action="add">
          <Order>2</Order>
          <Path>cmd /c echo second</Path>
        </RunSynchronousCommand>
      </RunSynchronous>
    </component>
  </settings>
</unattend>
`)
		out := injectWindowsUEFIBootFirst(raw)
		validateXMLWellFormed(t, out)
		s := string(out)
		if !strings.Contains(s, "<Order>3</Order>") {
			t.Fatalf("expected Order 3, got:\n%s", s)
		}
		if !strings.Contains(s, "cmd /c bcdedit /set {fwbootmgr} displayorder {bootmgr} /addfirst") {
			t.Fatalf("missing bcdedit command:\n%s", s)
		}
		// Idempotent.
		if out2 := injectWindowsUEFIBootFirst(out); !bytes.Equal(out2, out) {
			t.Fatalf("Windows XML injection not idempotent")
		}
	})

	t.Run("creates specialize section before closing unattend preserving UTF-8 BOM", func(t *testing.T) {
		bom := []byte{0xEF, 0xBB, 0xBF}
		raw := append(bom, []byte(`<?xml version="1.0" encoding="utf-8"?>
<unattend xmlns="urn:schemas-microsoft-com:unattend">
  <settings pass="windowsPE">
    <component name="Microsoft-Windows-Setup" processorArchitecture="amd64" publicKeyToken="31bf3856ad364e35" language="neutral" versionScope="nonSxS"/>
  </settings>
</unattend>
`)...)
		out := injectWindowsUEFIBootFirst(raw)
		if !bytes.HasPrefix(out, bom) {
			t.Fatalf("UTF-8 BOM lost")
		}
		validateXMLWellFormed(t, out)
		s := string(out)
		if !strings.Contains(s, `pass="specialize"`) || !strings.Contains(s, `<Order>1</Order>`) || !strings.Contains(s, "bcdedit /set {fwbootmgr} displayorder {bootmgr} /addfirst") {
			t.Fatalf("missing injected specialize block:\n%s", s)
		}
	})

	t.Run("invalid XML returned untouched", func(t *testing.T) {
		bad := []byte("<unattend><broken></unattend>")
		if got := injectWindowsUEFIBootFirst(bad); !bytes.Equal(got, bad) {
			t.Fatalf("invalid XML was modified")
		}
	})
}

func TestHTTPServesInjectedBootOrderWhenEnabled(t *testing.T) {
	dir := t.TempDir()
	assetsDir := filepath.Join(dir, "assets")
	// Ubuntu user-data for installation 7 (client=on) and 8 (client=off)
	userData := []byte("#cloud-config\nautoinstall:\n  version: 1\n  storage:\n    layout:\n      name: direct\n")
	uSum := sha256.Sum256(userData)
	uSHA := hex.EncodeToString(uSum[:])
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	aiAssets, err := NewAutoinstallAssets(assetsDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := aiAssets.Stage(7, uSHA, userData); err != nil {
		t.Fatal(err)
	}
	if _, err := aiAssets.Stage(8, uSHA, userData); err != nil {
		t.Fatal(err)
	}

	// Windows answer 3
	winXML := []byte(`<?xml version="1.0" encoding="utf-8"?><unattend xmlns="urn:schemas-microsoft-com:unattend"><settings pass="oobeSystem"></settings></unattend>`)
	wSum := sha256.Sum256(winXML)
	wSHA := hex.EncodeToString(wSum[:])
	wDir := filepath.Join(assetsDir, "windows-answers", "3", wSHA)
	if err := os.MkdirAll(wDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wDir, "omb-answer.xml"), winXML, 0o644); err != nil {
		t.Fatal(err)
	}

	pub, err := NewPublisher(filepath.Join(dir, "menu.ipxe"), []byte("#!ipxe\nexit\n"))
	if err != nil {
		t.Fatal(err)
	}
	pub.SetAccess(NewAccessPolicyManager("", "*"))
	aiMgr := NewAfterInstallManager("")
	_ = aiMgr.Update(AfterInstallPolicy{
		ServerMode:      AfterInstallServerPause,
		PauseSeconds:    3,
		ClientUEFIFirst: false,
		Installations: map[int64]AfterInstallInstallationPolicy{
			7: {ID: 7, Title: "Ubuntu 24.04", Client: AfterInstallOn},
			8: {ID: 8, Title: "Win11 Off", Client: AfterInstallOff},
		},
	})
	pub.SetAfterInstall(aiMgr)

	h, err := NewDynamicHandler(assetsDir, pub, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Ubuntu installation 7 has client=on -> both reporting and efibootmgr injected.
	req := httptest.NewRequest(http.MethodGet, "http://10.30.0.10:8080/assets/ubuntu-autoinstall/7/"+uSHA+"/user-data", nil)
	req.RemoteAddr = "10.30.0.50:12345"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("ubuntu status = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "/boot/ubuntu-report") || !strings.Contains(rec.Body.String(), "efibootmgr") {
		t.Fatalf("expected reporting + efibootmgr in ubuntu user-data:\n%s", rec.Body.String())
	}

	// Ubuntu installation 8 has client=off -> only reporting, no efibootmgr.
	req = httptest.NewRequest(http.MethodGet, "http://10.30.0.10:8080/assets/ubuntu-autoinstall/8/"+uSHA+"/user-data", nil)
	req.RemoteAddr = "10.30.0.50:12345"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("ubuntu 8 status = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "/boot/ubuntu-report") || strings.Contains(rec.Body.String(), "efibootmgr") {
		t.Fatalf("expected only reporting without efibootmgr for installation 8:\n%s", rec.Body.String())
	}

	// Windows answer with ?installation=7 (client=on) -> bcdedit injected.
	req = httptest.NewRequest(http.MethodGet, "http://10.30.0.10:8080/assets/windows-answers/3/"+wSHA+"/omb-answer.xml?installation=7", nil)
	req.RemoteAddr = "10.30.0.50:12345"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("win status = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "bcdedit /set {fwbootmgr} displayorder {bootmgr} /addfirst") {
		t.Fatalf("expected bcdedit injection:\n%s", rec.Body.String())
	}

	// Windows answer with ?installation=8 (client=off) or without query -> untouched.
	for _, urlPath := range []string{
		"http://10.30.0.10:8080/assets/windows-answers/3/" + wSHA + "/omb-answer.xml?installation=8",
		"http://10.30.0.10:8080/assets/windows-answers/3/" + wSHA + "/omb-answer.xml",
	} {
		req = httptest.NewRequest(http.MethodGet, urlPath, nil)
		req.RemoteAddr = "10.30.0.50:12345"
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("win untouched status = %d", rec.Code)
		}
		if strings.Contains(rec.Body.String(), "bcdedit") {
			t.Fatalf("unexpected bcdedit in %s:\n%s", urlPath, rec.Body.String())
		}
	}
}

func TestInjectWindowsUEFIBootFirstHandlesTurkishCapitalIUTF8(t *testing.T) {
	// U+0130 (İ) lowercases to 3 bytes in UTF-8 vs 2 bytes originally, which shifts
	// byte offsets if strings.ToLower indices are used against the original string.
	xmlIn := []byte(`<?xml version="1.0" encoding="utf-8"?>
<unattend xmlns="urn:schemas-microsoft-com:unattend">
  <settings pass="specialize">
    <!-- İstanbul İstanbul İstanbul -->
  </settings>
</unattend>`)
	out := injectWindowsUEFIBootFirst(xmlIn)
	if !strings.Contains(string(out), "bcdedit /set {fwbootmgr} displayorder {bootmgr} /addfirst") {
		t.Fatalf("expected bcdedit injection for XML with U+0130, got:\n%s", string(out))
	}
	if !xmlIsWellFormed(out) {
		t.Fatalf("resulting XML is not well-formed:\n%s", string(out))
	}
}

func TestSoftenWindowsPEBCDEdit(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "unattend", "testdata", "golden", "pe-gpt-disk0.xml"))
	if err != nil {
		t.Fatalf("read golden xml: %v", err)
	}
	out := softenWindowsPEBCDEdit(raw)
	if !xmlIsWellFormed(out) {
		t.Fatalf("softened XML is not well-formed")
	}
	s := string(out)
	if strings.Contains(s, peBCDEditFailEscaped) || strings.Contains(s, peBCDEditFailPlain) {
		t.Fatalf("fatal bcdedit fail handler still present in softened XML")
	}
	if !strings.Contains(s, peBCDEditWarnEscaped) || !strings.Contains(s, peBCDEditWarnPlain) {
		t.Fatalf("expected non-fatal bcdedit warning handler in softened XML")
	}
	if !strings.Contains(s, `bcdboot.exe W:\Windows /s S: ^|^| call :fail ^"bcdboot.exe encountered an error.^"`) {
		t.Fatalf("bcdboot.exe fatal check must remain intact")
	}
	if out2 := softenWindowsPEBCDEdit(out); !bytes.Equal(out2, out) {
		t.Fatalf("softenWindowsPEBCDEdit is not idempotent")
	}

	// Verify all <Path> values remain below Windows Setup's 259-char MAX_PATH limit.
	dec := xml.NewDecoder(bytes.NewReader(out))
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("xml decode: %v", err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "Path" {
			continue
		}
		var pathVal string
		if err := dec.DecodeElement(&pathVal, &se); err != nil {
			t.Fatalf("decode Path: %v", err)
		}
		if len(pathVal) >= 259 {
			t.Fatalf("RunSynchronousCommand Path length = %d (must be < 259): %s", len(pathVal), pathVal)
		}
	}
}

func TestDynamicHandlerSoftensWindowsPEBCDEditWithoutUEFIOrReport(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "unattend", "testdata", "golden", "pe-gpt-disk0.xml"))
	if err != nil {
		t.Fatalf("read golden xml: %v", err)
	}
	wSum := sha256.Sum256(raw)
	wSHA := hex.EncodeToString(wSum[:])

	dir := t.TempDir()
	assetsRoot := filepath.Join(dir, "assets")
	winDir := filepath.Join(assetsRoot, "windows-answers", "5", wSHA)
	if err := os.MkdirAll(winDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(winDir, "omb-answer.xml"), raw, 0o644); err != nil {
		t.Fatal(err)
	}

	pub, err := NewPublisher(filepath.Join(dir, "menu.ipxe"), []byte("#!ipxe\nexit\n"))
	if err != nil {
		t.Fatal(err)
	}
	pub.SetAccess(NewAccessPolicyManager("", "*"))
	aiMgr := NewAfterInstallManager("")
	_ = aiMgr.Update(AfterInstallPolicy{
		ServerMode:      AfterInstallServerPause,
		PauseSeconds:    3,
		ClientUEFIFirst: false,
		ReportDisabled:  true,
	})
	pub.SetAfterInstall(aiMgr)

	h, err := NewDynamicHandler(assetsRoot, pub, nil)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "http://10.30.0.10:8080/assets/windows-answers/5/"+wSHA+"/omb-answer.xml", nil)
	req.RemoteAddr = "10.30.0.50:12345"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, `call :fail ^"bcdedit.exe encountered an error.^"`) {
		t.Fatalf("expected bcdedit fail handler to be softened even without UEFI/report flags")
	}
	if !strings.Contains(body, peBCDEditWarnEscaped) {
		t.Fatalf("expected non-fatal bcdedit warning in served XML")
	}
}
