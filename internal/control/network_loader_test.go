package control

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestNetworkPageRendersSettingsAndPreview(t *testing.T) {
	form := strings.NewReader("default_driver=snp")
	req := httptest.NewRequest("POST", "/network/preview", form)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	parsed := networkForm(req)
	if parsed.DefaultDriver != "snp" {
		t.Fatalf("form lost iPXE driver setting: %+v", parsed)
	}
	data := samplePageData(langRU)
	data.Network.DefaultDriver = "snp"
	page := httptest.NewRecorder()
	render(page, "network", data)
	body := page.Body.String()
	if strings.Contains(body, `name="uefi_loader"`) || strings.Contains(body, "grub-test") {
		t.Fatalf("page RU should not contain removed GRUB loader selector: %s", body)
	}
	if strings.Contains(body, `name="reuse_firmware_network"`) || strings.Contains(body, "net-cond-box") {
		t.Fatalf("page RU should not contain removed reuse_firmware_network toggle or conditions box: %s", body)
	}
	if !strings.Contains(body, "по IP прошивки (autoexec.ipxe), запасной DHCP") {
		t.Fatalf("page RU scenario card missing autoexec.ipxe description: %s", body)
	}
	for _, sec := range []string{"Сеть и DHCP", "Загрузчик iPXE", "WinPE (Windows Setup)", "Точки выдачи (HTTP и TFTP)"} {
		if !strings.Contains(body, sec) {
			t.Fatalf("page RU missing network section %q: %s", sec, body)
		}
	}
	if !strings.Contains(body, "Proxy DHCP (только PXE, адреса выдаёт внешний DHCP)") ||
		!strings.Contains(body, "Полный DHCP (OMB выдаёт IP-адреса и опции PXE)") {
		t.Fatalf("page RU should display updated DHCP mode labels: %s", body)
	}
	if !strings.Contains(body, `<div class="form-actions"><button class="btn btn-primary" disabled>Сохранить</button></div>`) {
		t.Fatalf("page RU should render Save button inside form-actions: %s", body)
	}
	if strings.Contains(body, "Активный режим:") {
		t.Fatalf("page RU should not contain duplicate active mode status text: %s", body)
	}
	if strings.Contains(body, "Проверить изменения") {
		t.Fatalf("page RU should not contain old button label: %s", body)
	}
	preview := httptest.NewRecorder()
	render(preview, "network_preview", data)
	previewBody := preview.Body.String()
	if strings.Contains(previewBody, `name="uefi_loader"`) || strings.Contains(previewBody, "GRUB") {
		t.Fatalf("preview RU should not contain removed GRUB references: %s", previewBody)
	}
	if strings.Contains(previewBody, `name="reuse_firmware_network"`) || strings.Contains(previewBody, "Использовать сетевые настройки прошивки") {
		t.Fatalf("preview RU should not contain removed reuse_firmware_network row: %s", previewBody)
	}
	if !strings.Contains(previewBody, `<div class="form-actions"><button class="btn btn-primary">Применить</button><a class="btn" href="/network">Отмена</a></div>`) {
		t.Fatalf("preview RU should render Apply and Cancel buttons inside form-actions: %s", previewBody)
	}

	dataEN := samplePageData(langEN)
	dataEN.Network.DefaultDriver = "snp"
	pageEN := httptest.NewRecorder()
	render(pageEN, "network", dataEN)
	if strings.Contains(pageEN.Body.String(), "GRUB") {
		t.Fatalf("page EN should not mention GRUB: %s", pageEN.Body.String())
	}
	if !strings.Contains(pageEN.Body.String(), "firmware IP (autoexec.ipxe), DHCP fallback") {
		t.Fatalf("page EN scenario card missing autoexec.ipxe description: %s", pageEN.Body.String())
	}
	if !strings.Contains(pageEN.Body.String(), "Proxy DHCP (PXE only, external DHCP assigns addresses)") ||
		!strings.Contains(pageEN.Body.String(), "Full DHCP (OMB assigns IP addresses and PXE options)") {
		t.Fatalf("page EN should display updated DHCP mode labels: %s", pageEN.Body.String())
	}
	if !strings.Contains(pageEN.Body.String(), `<div class="form-actions"><button class="btn btn-primary" disabled>Save</button></div>`) {
		t.Fatalf("page EN should render Save button inside form-actions: %s", pageEN.Body.String())
	}
	if strings.Contains(pageEN.Body.String(), "Active mode:") {
		t.Fatalf("page EN should not contain duplicate active mode status text: %s", pageEN.Body.String())
	}
	previewEN := httptest.NewRecorder()
	render(previewEN, "network_preview", dataEN)
	if !strings.Contains(previewEN.Body.String(), `<div class="form-actions"><button class="btn btn-primary">Apply</button><a class="btn" href="/network">Cancel</a></div>`) {
		t.Fatalf("preview EN should render Apply and Cancel buttons inside form-actions: %s", previewEN.Body.String())
	}

	dataObserver := samplePageData(langRU)
	dataObserver.Info.User.Role = "observer"
	pageObs := httptest.NewRecorder()
	render(pageObs, "network", dataObserver)
	if !strings.Contains(pageObs.Body.String(), "Параметры PXE-сети") {
		t.Fatalf("page observer RU should show network settings card: %s", pageObs.Body.String())
	}
	if strings.Contains(pageObs.Body.String(), `id="network-edit-form"`) {
		t.Fatalf("page observer RU should not have edit form: %s", pageObs.Body.String())
	}

	dataObserverEN := samplePageData(langEN)
	dataObserverEN.Info.User.Role = "observer"
	pageObsEN := httptest.NewRecorder()
	render(pageObsEN, "network", dataObserverEN)
	if !strings.Contains(pageObsEN.Body.String(), "PXE network settings") {
		t.Fatalf("page observer EN should show network settings card: %s", pageObsEN.Body.String())
	}
}

func TestNetworkPageTabbedSectionsLayout(t *testing.T) {
	for _, tc := range []struct {
		lang       string
		tabs       []string
		dirtyLabel string
		groups     []string
	}{
		{
			lang:       langRU,
			tabs:       []string{"Сеть и DHCP", "Доступ и точки выдачи", "Загрузчик и WinPE", "После установки"},
			dirtyLabel: "Изменено параметров:",
			groups:     []string{"Загрузчик", "Сеть и доступ", "После установки"},
		},
		{
			lang:       langEN,
			tabs:       []string{"Network &amp; DHCP", "Access &amp; endpoints", "Bootloader &amp; WinPE", "After installation"},
			dirtyLabel: "Modified settings:",
			groups:     []string{"Boot loader", "Network &amp; access", "After installation"},
		},
	} {
		data := samplePageData(tc.lang)
		data.HasNetwork = true
		rec := httptest.NewRecorder()
		render(rec, "network", data)
		body := rec.Body.String()

		for _, key := range []string{"dhcp", "access", "boot", "after"} {
			if !strings.Contains(body, `data-net-tab="`+key+`"`) {
				t.Fatalf("%s: missing tab button %q", tc.lang, key)
			}
			if !strings.Contains(body, `data-net-pane="`+key+`"`) {
				t.Fatalf("%s: missing tab pane %q", tc.lang, key)
			}
			if !strings.Contains(body, `data-net-dirty="`+key+`"`) {
				t.Fatalf("%s: missing dirty dot %q", tc.lang, key)
			}
		}
		for _, label := range tc.tabs {
			if !strings.Contains(body, label) {
				t.Fatalf("%s: missing tab label %q", tc.lang, label)
			}
		}
		if !strings.Contains(body, `id="net-dirty-status"`) || !strings.Contains(body, tc.dirtyLabel) {
			t.Fatalf("%s: missing dirty status footer with %q", tc.lang, tc.dirtyLabel)
		}
		for _, grp := range tc.groups {
			if !strings.Contains(body, `<div class="net-kv-group">`+grp+`</div>`) {
				t.Fatalf("%s: missing scenario group %q", tc.lang, grp)
			}
		}

		data.Info.User.Role = "observer"
		obs := httptest.NewRecorder()
		render(obs, "network", data)
		obsBody := obs.Body.String()
		if !strings.Contains(obsBody, `class="net-ro-grid"`) {
			t.Fatalf("%s: observer view should render grouped net-ro-grid", tc.lang)
		}
	}
}

func TestNetworkPageBrowser(t *testing.T) {
	if os.Getenv("OMB_UI_TEST") != "1" {
		t.Skip("set OMB_UI_TEST=1 and NODE_PATH to run browser check")
	}
	dir := t.TempDir()
	assets := regexp.MustCompile(`(?:src|href)="(/assets/[^"?]+)"`)
	s := &Server{}
	for _, lang := range []string{langRU, langEN} {
		data := samplePageData(lang)
		data.HasNetwork = true
		rec := httptest.NewRecorder()
		render(rec, "network", data)
		body := rec.Body.String()
		if err := os.WriteFile(filepath.Join(dir, "network-"+lang+".html"), rec.Body.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		for _, match := range assets.FindAllStringSubmatch(body, -1) {
			res := httptest.NewRecorder()
			s.Handler().ServeHTTP(res, httptest.NewRequest(http.MethodGet, match[1], nil))
			path := filepath.Join(dir, match[1])
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, res.Body.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "../../scripts/test-network-ui.cjs", dir)
	cmd.Env = os.Environ()
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("browser check: %v, output: %s", err, string(out))
	}
}

func TestNetworkScriptAvoidsDynamicInnerHTML(t *testing.T) {
	s := &Server{}
	res := httptest.NewRecorder()
	s.Handler().ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/assets/network.js", nil))
	if res.Code != http.StatusOK {
		t.Fatalf("GET /assets/network.js status=%d", res.Code)
	}
	body := res.Body.String()
	if strings.Contains(body, "dynNAT.innerHTML") {
		t.Fatal("network.js must not assign dynNAT.innerHTML with dynamic interface names")
	}
}

func TestNetworkTabsAvoidScrollContainerAndResetTopMargin(t *testing.T) {
	cssBytes, err := templateFS.ReadFile("templates/style.css")
	if err != nil {
		t.Fatalf("read style.css: %v", err)
	}
	css := string(cssBytes)
	wantTabs := ".net-tabs{display:flex;flex-wrap:wrap;gap:4px;margin:0 0 16px;border-bottom:1px solid var(--line)}"
	if !strings.Contains(css, wantTabs) {
		t.Fatalf("style.css missing %q (overflow-x:auto on .net-tabs creates a vertical scroll container with margin-bottom:-1px)", wantTabs)
	}
	wantTab := ".net-tab{position:relative;padding:9px 14px;border:0;border-bottom:2px solid transparent;margin:0 0 -1px;"
	if !strings.Contains(css, wantTab) {
		t.Fatalf("style.css missing %q (global button margin-top:12px must be reset on .net-tab)", wantTab)
	}
}

func TestNetworkScriptIgnoresForeignFormInputsInDirtyCount(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	res := httptest.NewRecorder()
	(&Server{}).Handler().ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/assets/network.js", nil))
	if res.Code != http.StatusOK {
		t.Fatalf("GET /assets/network.js status=%d", res.Code)
	}
	script := fmt.Sprintf(`
const assert = require('assert');
const vm = require('vm');
const code = %q;

const formListeners = {};
const saveBtn = { disabled: false };
const dirtyStatus = {
  className: '',
  textContent: '',
  dataset: { txtChanged: 'Изменено параметров:', txtDefault: 'Изменений нет' },
  replaceChildren(...nodes) { this.textContent = nodes.map(n => n.textContent || '').join(''); },
};
const selMode = { name: 'mode', value: 'full', form: null };
const selDriver = { name: 'default_driver', value: 'ipxe', form: null };
const inpServerIP = { name: 'server_ip', value: '10.30.0.10', form: null };
const otherForm = { id: 'network-attention-form' };
const foreignCheckbox = { name: 'check_hw_diff', type: 'checkbox', checked: true, form: otherForm };
const foreignNumber = { name: 'battery_wear_threshold_pct', type: 'number', value: '80', form: otherForm };

const form = {
  querySelector(sel) {
    if (sel === 'select[name="mode"]') return selMode;
    if (sel === 'select[name="default_driver"]') return selDriver;
    if (sel === 'input[name="server_ip"]') return inpServerIP;
    if (sel === '.form-actions button') return saveBtn;
    return null;
  },
  querySelectorAll(sel) {
    if (sel === 'input:not([type="hidden"]), select, textarea') {
      return [selMode, selDriver, inpServerIP, foreignCheckbox, foreignNumber];
    }
    return [];
  },
  addEventListener(type, fn) { formListeners[type] = fn; },
};
selMode.form = form;
selDriver.form = form;
inpServerIP.form = form;

const card = { dataset: { txtSnpFile: 'snponly.efi', txtIpxeFile: 'ipxe.efi', txtSnpDriver: 'snp', txtIpxeDriver: 'ipxe' } };
const dynFile = { textContent: '' };
const dynDriver = { textContent: '' };

const document = {
  getElementById(id) {
    if (id === 'network-edit-form') return form;
    if (id === 'network-scenario-card') return card;
    if (id === 'net-dirty-status') return dirtyStatus;
    if (id === 'dyn-file') return dynFile;
    if (id === 'dyn-driver') return dynDriver;
    return null;
  },
  querySelectorAll() { return []; },
  createElement() { return { className: '', textContent: '' }; },
  createTextNode(t) { return { textContent: t }; },
};

vm.runInNewContext(code, { document, window: {} });

assert.strictEqual(saveBtn.disabled, true, 'saveBtn must be disabled initially even with foreign form inputs inside DOM');
assert.strictEqual(dirtyStatus.textContent, 'Изменений нет', 'dirtyStatus must not count foreign form inputs');

inpServerIP.value = '10.30.0.11';
formListeners['input']();
assert.strictEqual(saveBtn.disabled, false, 'saveBtn must enable when an owned field changes');
assert.strictEqual(dirtyStatus.textContent, 'Изменено параметров: 1', 'dirtyStatus must count only owned field change');

console.log('NETWORK_DIRTY_OK');
`, res.Body.String())

	out, err := exec.Command("node", "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("node check failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "NETWORK_DIRTY_OK") {
		t.Fatalf("missing marker: %s", string(out))
	}
}
