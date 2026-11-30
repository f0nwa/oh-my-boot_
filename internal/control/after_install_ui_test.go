package control

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"omb/internal/network"
)

func TestAfterInstallUINetworkPagePreviewAndForm(t *testing.T) {
	oldCfg := network.Config{
		Mode:      "full",
		Interface: "ens19",
		ServerIP:  "10.30.0.10",
		Subnet:    "10.30.0.0/24",
		DHCPStart: "10.30.0.100",
		DHCPEnd:   "10.30.0.120",
		BootURL:   "http://10.30.0.10:8080/boot/menu.ipxe",
		TFTPRoot:  "/srv/omb/tftp",
	}
	newCfg := oldCfg
	newCfg.AfterInstallServerMode = network.AfterInstallServerDisk
	newCfg.AfterInstallPauseSeconds = 7
	newCfg.AfterInstallClientUEFIFirst = true

	// Admin network page renders section G2 with all three server modes, pause, and client toggle.
	adminData := pageData{
		Info:       requestContext{User: User{Username: "admin", Role: "admin"}, CSRF: "tok"},
		HasNetwork: true,
		Network:    newCfg,
		OldNetwork: oldCfg,
	}
	rec := httptest.NewRecorder()
	render(rec, "network", adminData)
	body := rec.Body.String()
	for _, want := range []string{
		"После установки",
		`name="after_install_server_mode"`,
		`value="menu"`,
		`value="pause"`,
		`value="disk"`,
		`name="after_install_pause"`,
		`name="after_install_client_uefi_first"`,
		"Показывать меню",
		"Пауза, затем диск",
		"Сразу диск",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("admin network page missing %q", want)
		}
	}

	// Observer sees read-only values.
	obsData := adminData
	obsData.Info.User.Role = "observer"
	recObs := httptest.NewRecorder()
	render(recObs, "network", obsData)
	if !strings.Contains(recObs.Body.String(), "Сразу диск") || !strings.Contains(recObs.Body.String(), "Клиент: ставить диск первым в порядке загрузки UEFI") {
		t.Fatalf("observer network page missing after-install read-only rows")
	}

	// Preview diff helpers & hidden form fields.
	if !adminData.NetworkChangedAfterInstallServer() || !adminData.NetworkChangedAfterInstallPause() || !adminData.NetworkChangedAfterInstallClient() {
		t.Fatalf("expected after-install diff helpers to report changes")
	}
	recPrev := httptest.NewRecorder()
	render(recPrev, "network_preview", adminData)
	pBody := recPrev.Body.String()
	for _, want := range []string{
		`name="after_install_server_mode" value="disk"`,
		`name="after_install_pause" value="7"`,
		`name="after_install_client_uefi_first" value="true"`,
	} {
		if !strings.Contains(pBody, want) {
			t.Fatalf("network_preview missing %q", want)
		}
	}

	// networkForm parses the new fields.
	form := url.Values{
		"mode":                            {"full"},
		"interface":                       {"ens19"},
		"server_ip":                       {"10.30.0.10"},
		"subnet":                          {"10.30.0.0/24"},
		"dhcp_start":                      {"10.30.0.100"},
		"dhcp_end":                        {"10.30.0.120"},
		"boot_url":                        {"http://10.30.0.10:8080/boot/menu.ipxe"},
		"tftp_root":                       {"/srv/omb/tftp"},
		"after_install_server_mode":       {"disk"},
		"after_install_pause":             {"7"},
		"after_install_client_uefi_first": {"true"},
	}
	req := httptest.NewRequest(http.MethodPost, "/network/preview", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	parsed := networkForm(req)
	if parsed.AfterInstallServerMode != network.AfterInstallServerDisk || parsed.AfterInstallPauseSeconds != 7 || !parsed.AfterInstallClientUEFIFirst {
		t.Fatalf("networkForm parsed unexpected after-install fields: %+v", parsed)
	}
}

func TestAfterInstallUIInstallationFormLabelsAndStates(t *testing.T) {
	data := pageData{
		Info:             requestContext{User: User{Username: "admin", Role: "admin"}, CSRF: "tok"},
		SelectedBootKind: BootProfileWindowsISO,
		Network: network.Config{
			AfterInstallServerMode:      network.AfterInstallServerPause,
			AfterInstallPauseSeconds:    3,
			AfterInstallClientUEFIFirst: false,
		},
		Form: url.Values{
			"boot_profile_id":      {"1"},
			"answer_id":            {"0"},
			"after_install_server": {"inherit"},
			"after_install_client": {"inherit"},
		},
	}
	rec := httptest.NewRecorder()
	render(rec, "installation_new", data)
	body := rec.Body.String()
	for _, want := range []string{
		"После установки",
		"Как для всех машин",
		`name="after_install_server"`,
		`name="after_install_client"`,
		"для всех машин сейчас:",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("installation_new missing %q", want)
		}
	}
	if strings.Contains(body, ">По общей<") {
		t.Fatalf("installation_new must not use old label 'По общей'")
	}

	// EN translation check on key strings.
	enData := data
	enData.Lang = langEN
	enData.Info.User.Language = langEN
	recEN := httptest.NewRecorder()
	render(recEN, "installation_new", enData)
	enBody := recEN.Body.String()
	for _, want := range []string{"After installation", "Same as all machines"} {
		if !strings.Contains(enBody, want) {
			t.Fatalf("EN installation_new missing %q", want)
		}
	}

	// Ensure installation_form.js hides after-install-step only for winpe_iso, not all Windows installs.
	js := string(installationFormJS)
	if !strings.Contains(js, `var isServiceWinPE = kind === "winpe_iso";`) || strings.Contains(js, "aiStep.hidden = !!winpe") {
		t.Fatalf("installation_form.js must hide after-install-step only for winpe_iso")
	}
}

func TestAfterInstallStepClearsFloatedLegendAndKeepsSegmentedLayout(t *testing.T) {
	cssBytes, err := templateFS.ReadFile("templates/style.css")
	if err != nil {
		t.Fatalf("read style.css: %v", err)
	}
	css := string(cssBytes)
	for _, want := range []string{
		`.step>:not(legend):not(.step-link){clear:both}`,
		`.new-install .step legend{padding-right:136px}`,
		`.ai-rows{clear:both;display:flex;flex-direction:column}`,
		`.ai-row-meta{display:flex;flex-direction:column;gap:2px;flex:1 1 220px;min-width:0}`,
		`.ai-row-ctrl{display:flex;align-items:center;gap:8px;flex-wrap:wrap;flex:0 1 auto}`,
		`#after-install-step .seg-control{flex-wrap:nowrap;flex:none}`,
		`.ai-hints{margin-top:8px;padding-top:8px;border-top:1px solid var(--line)}`,
		`@media(max-width:520px){`,
	} {
		if !strings.Contains(css, want) {
			t.Fatalf("style.css missing after-install layout fix rule %q", want)
		}
	}

	data := pageData{
		Info:             requestContext{User: User{Username: "admin", Role: "admin"}, CSRF: "tok"},
		SelectedBootKind: BootProfileWindowsISO,
		Network: network.Config{
			AfterInstallServerMode:   network.AfterInstallServerMenu,
			AfterInstallPauseSeconds: 3,
		},
		Form: url.Values{
			"boot_profile_id":      {"1"},
			"answer_id":            {"0"},
			"after_install_server": {"inherit"},
			"after_install_client": {"inherit"},
		},
	}
	rec := httptest.NewRecorder()
	render(rec, "installation_new", data)
	body := rec.Body.String()
	for _, want := range []string{
		`id="after-install-step"`,
		`class="ai-rows"`,
		`class="ai-hints"`,
		`id="after-install-win-no-answer-hint"`,
		`data-ai-override-badge="server"`,
		`data-ai-override-badge="client"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("installation_new missing %q", want)
		}
	}
	if strings.Contains(body, "<details") || strings.Contains(body, "<summary") {
		t.Fatalf("installation_new must not contain <details> or <summary>")
	}
}
