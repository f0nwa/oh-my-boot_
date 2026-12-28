package control

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"omb/internal/agent"
)

func TestWindowsManualInstallWithOSDriversUsesMinimalAnswerXML(t *testing.T) {
	var out strings.Builder
	writeProfileBoot(&out, menuProfile{
		kind:             BootProfileWindowsISO,
		id:               "install_42",
		title:            "Windows 11 Manual",
		base:             "http://10.30.0.10:8080",
		windowsISOID:     17,
		osDriversEnabled: true,
	})
	menu := out.String()
	for _, want := range []string{
		"/assets/windows-profiles/17/omb-answer-setup.cmd",
		"initrd -n omb-answer.xml http://10.30.0.10:8080/boot/os-drivers-answer.xml?installation=42&mac=${netX/mac}",
	} {
		if !strings.Contains(menu, want) {
			t.Fatalf("menu missing %q:\n%s", want, menu)
		}
	}
}

func TestSFTPSanitizePathVirtualOSDrivers(t *testing.T) {
	isoDir := t.TempDir()
	drvDir := t.TempDir()
	srv := NewLocalSFTPServer(isoDir, filepath.Join(t.TempDir(), "host_key"), SFTPHooks{})
	srv.SetOSDriversRoot(drvDir)

	rel, abs, st := srv.sanitizePath("/os-drivers/_common/net.inf")
	if st != sftpStatusOK {
		t.Fatalf("expected sftpStatusOK, got %d", st)
	}
	if rel != "os-drivers/_common/net.inf" {
		t.Fatalf("unexpected rel: %q", rel)
	}
	wantAbs := filepath.Join(srv.osDriversRoot, "_common", "net.inf")
	if abs != wantAbs {
		t.Fatalf("abs = %q, want %q", abs, wantAbs)
	}

	// Traversal out of virtual /os-drivers must be rejected.
	if _, _, st := srv.sanitizePath("/os-drivers/../../etc/passwd"); st == sftpStatusOK {
		t.Fatal("expected traversal out of /os-drivers to be rejected")
	}

	// Symlink inside /os-drivers must be rejected.
	linkPath := filepath.Join(drvDir, "evil")
	if err := os.Symlink("/etc", linkPath); err == nil {
		if _, _, st := srv.sanitizePath("/os-drivers/evil/passwd"); st == sftpStatusOK {
			t.Fatal("expected symlink inside /os-drivers to be rejected")
		}
	}
}

func TestOSDriversTabRendersLibTableWithSourceAndAuthorColumns(t *testing.T) {
	createdAt := time.Date(2026, 12, 7, 11, 10, 0, 0, time.UTC)
	editedAt := time.Date(2026, 12, 8, 8, 20, 0, 0, time.UTC)
	packs := []OSDriverPack{
		{
			ID:         1,
			Slug:       "_common",
			Title:      "Общие драйверы (_common)",
			SourceKind: "fs",
			IsCommon:   true,
			Enabled:    true,
			INFCount:   1,
			Author:     "admin",
			CreatedAt:  createdAt,
		},
		{
			ID:            2,
			Slug:          "Dell_Latitude_5440",
			Title:         "Dell Latitude 5440",
			Description:   "Чипсет и сеть",
			SourceKind:    "web",
			Enabled:       true,
			ModelPatterns: []string{"Latitude 5440", "0B8A*"},
			INFCount:      34,
			FileCount:     742,
			SizeBytes:     1500000000,
			Author:        "operator",
			CreatedAt:     createdAt,
		},
		{
			ID:         3,
			Slug:       "HP_Unused",
			Title:      "HP Unused",
			SourceKind: "web",
			Enabled:    true,
			INFCount:   1,
			Author:     "admin",
			CreatedAt:  createdAt,
		},
	}
	edited := map[int64]ResourceEdit{
		2: {Actor: "ivanov", At: editedAt},
	}
	usage := buildOSDriverPackUsage(packs, []Installation{
		{ID: 10, Title: "Win11 Auto", OSDriversMode: OSDriversModeAuto},
		{ID: 11, Title: "Win11 Auto 2", OSDriversMode: OSDriversModeAuto},
		{ID: 12, Title: "Win11 Dell Manual", OSDriversMode: OSDriversModeManual, OSDriverPackIDs: []int64{2}},
		{ID: 13, Title: "Win11 Off", OSDriversMode: OSDriversModeOff},
	})

	for _, tc := range []struct {
		lang string
		want []string
	}{
		{
			lang: "ru",
			want: []string{
				`data-os-driver-table`,
				`class="lib-table os-drivers-table"`,
				`<th><a href="/drivers?dir=asc&amp;sort=package&amp;tab=os">Пакет</a></th>`,
				`<th><a href="/drivers?dir=asc&amp;sort=models&amp;tab=os">Модели SMBIOS</a></th>`,
				`<th class="col-mid"><a href="/drivers?dir=desc&amp;sort=size&amp;tab=os">Состав</a></th>`,
				`<th><a href="/drivers?dir=desc&amp;sort=uses&amp;tab=os">Где используется</a></th>`,
				`<th class="col-mid"><a href="/drivers?dir=asc&amp;sort=source&amp;tab=os">Источник</a></th>`,
				`<th class="col-mid"><a href="/drivers?dir=desc&amp;sort=created&amp;tab=os">Создан</a></th>`,
				`<th class="col-mid"><a href="/drivers?dir=desc&amp;sort=updated&amp;tab=os">Изменён</a></th>`,
				`data-os-driver-row`,
				`Y:\os-drivers\_common`,
				`Y:\os-drivers\Dell_Latitude_5440`,
				`href="/installations/10/edit">Win11 Auto</a>`,
				`href="/installations/11/edit">Win11 Auto 2</a>`,
				`href="/installations/12/edit">Win11 Dell Manual</a>`,
				`<small class="driver-meta">вручную</small>`,
				`<small class="driver-meta">авто</small>`,
				`Не используется`,
				`<span class="chip">SMB / SFTP</span>`,
				`<span class="chip">Веб</span>`,
				`<span class="answer-who">operator</span>`,
				`<span class="answer-who">ivanov</span>`,
				createdAt.Local().Format("02.01.2006 15:04"),
				editedAt.Local().Format("02.01.2006 15:04"),
				`title="Не редактировался">—</span>`,
				`href="/drivers/os/export"`,
				`action="/drivers/os/export"`,
				`data-bulk-select-all="os-driver-packs"`,
				`href="/drivers/os/2/export"`,
				`href="/drivers/os/2"`,
				`popovertarget="os-driver-menu-2"`,
				`id="os-driver-delete-dialog-2"`,
			},
		},
		{
			lang: "en",
			want: []string{
				`<th><a href="/drivers?dir=asc&amp;sort=package&amp;tab=os">Package</a></th>`,
				`<th><a href="/drivers?dir=asc&amp;sort=models&amp;tab=os">SMBIOS models</a></th>`,
				`<th class="col-mid"><a href="/drivers?dir=desc&amp;sort=size&amp;tab=os">Contents</a></th>`,
				`<th><a href="/drivers?dir=desc&amp;sort=uses&amp;tab=os">Used in</a></th>`,
				`<th class="col-mid"><a href="/drivers?dir=asc&amp;sort=source&amp;tab=os">Source</a></th>`,
				`<th class="col-mid"><a href="/drivers?dir=desc&amp;sort=created&amp;tab=os">Created</a></th>`,
				`<th class="col-mid"><a href="/drivers?dir=desc&amp;sort=updated&amp;tab=os">Changed</a></th>`,
				`href="/installations/10/edit">Win11 Auto</a>`,
				`<small class="driver-meta">manual</small>`,
				`<small class="driver-meta">auto</small>`,
				`<span class="chip">SMB / SFTP</span>`,
				`<span class="chip">Web</span>`,
				`<span class="answer-who">ivanov</span>`,
				`Open pack`,
			},
		},
	} {
		rec := httptest.NewRecorder()
		render(rec, "drivers", pageData{
			Info: requestContext{
				User: User{ID: 1, Username: "admin", Role: "admin", Language: tc.lang},
				CSRF: "tok",
				Path: "/drivers",
			},
			ActiveTab:         "os",
			OSDriverPacks:     packs,
			OSDriverUsage:     usage,
			OSDriverEdited:    edited,
			OSDriversHasFiles: true,
		})
		body := rec.Body.String()
		for _, want := range tc.want {
			if !strings.Contains(body, want) {
				t.Errorf("lang=%s: missing %q in drivers?tab=os HTML", tc.lang, want)
			}
		}
		if strings.Contains(body, "os-pack-card") {
			t.Errorf("lang=%s: unexpected legacy os-pack-card markup", tc.lang)
		}
		if strings.Contains(body, "os-access-bar") {
			t.Errorf("lang=%s: unexpected legacy os-access-bar hint markup", tc.lang)
		}
	}
}

func TestOSDriverPackPageRendersUnifiedPropsAndContents(t *testing.T) {
	createdAt := time.Date(2026, 12, 7, 11, 10, 0, 0, time.UTC)
	editedAt := time.Date(2026, 12, 8, 8, 20, 0, 0, time.UTC)
	pack := OSDriverPack{
		ID:            7,
		Slug:          "Lenovo_E14_intel",
		Title:         "Lenovo E14 intel",
		Description:   "Чипсет и Wi-Fi",
		SourceKind:    "fs",
		Enabled:       true,
		ModelPatterns: []string{"*Lenovo E14 intel*"},
		INFCount:      88,
		FileCount:     1918,
		SizeBytes:     3600000000,
		Author:        "admin",
		CreatedAt:     createdAt,
	}
	edited := map[int64]ResourceEdit{
		7: {Actor: "ivanov", At: editedAt},
	}
	models := []KnownMachineModel{
		{Manufacturer: "LENOVO", Product: "21HD0012RT", Count: 4},
		{Manufacturer: "LENOVO", Product: "21HD0045US", Count: 3},
	}

	for _, tc := range []struct {
		lang string
		role string
		want []string
		deny []string
	}{
		{
			lang: "ru",
			role: "admin",
			want: []string{
				`href="/drivers?tab=os"`,
				`class="ed-save-meta"`,
				`Создан: <strong>admin</strong>`,
				createdAt.Local().Format("02.01.2006 15:04"),
				`Изменён: <strong>ivanov</strong>`,
				editedAt.Local().Format("02.01.2006 15:04"),
				`Модели и свойства`,
				`Состав`,
				`class="os-pack-layout"`,
				`class="os-pack-sidebar"`,
				`id="os-pack-contents-root"`,
				`id="os-pack-download-btn"`,
				`href="/drivers/os/7/export"`,
				`data-can-export="1"`,
				`data-can-delete="1"`,
				`id="os-model-smart-suggest"`,
				`id="os-model-picker-dialog"`,
				`id="os-driver-add-dialog"`,
				`id="os-driver-delete-pack-dialog"`,
			},
		},
		{
			lang: "en",
			role: "observer",
			want: []string{
				`OS Drivers (by model)`,
				`Created: <strong>admin</strong>`,
				`Changed: <strong>ivanov</strong>`,
				`Models &amp; properties`,
				`Contents`,
				`Usage`,
				`data-can-delete="0"`,
				`data-can-export="0"`,
				`data-readonly="1"`,
				`data-entity-history-open`,
			},
			deny: []string{
				`id="os-pack-header-menu"`,
				`id="os-pack-download-btn"`,
				`id="os-driver-add-dialog"`,
				`id="os-driver-delete-pack-dialog"`,
			},
		},
	} {
		rec := httptest.NewRecorder()
		render(rec, "os_driver_pack", pageData{
			Info:                   requestContext{User: User{ID: 1, Username: "admin", Role: tc.role, Language: tc.lang}, CSRF: "tok", Path: "/drivers/os/7"},
			OSDriverPack:           pack,
			OSDriverEdited:         edited,
			KnownMachineModels:     models,
			KnownMachineModelsJSON: marshalKnownMachineModels(models),
		})
		body := rec.Body.String()
		for _, want := range tc.want {
			if !strings.Contains(body, want) {
				t.Errorf("lang=%s role=%s: missing %q", tc.lang, tc.role, want)
			}
		}
		for _, deny := range tc.deny {
			if strings.Contains(body, deny) {
				t.Errorf("lang=%s role=%s: unexpected %q", tc.lang, tc.role, deny)
			}
		}
	}
}

func TestResourceAuthorsTracksOSDriverPackEdits(t *testing.T) {
	t1 := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 8, 9, 30, 0, 0, time.UTC)
	t3 := time.Date(2026, 12, 8, 11, 45, 0, 0, time.UTC)

	var a ResourceAuthors
	applyResourceAuthorEvent(&a, "os_drivers.create", "id=5 slug=Dell_5440", "admin", t1)
	if _, ok := a.OSDriverPackEdited[5]; ok {
		t.Fatal("create event must not populate OSDriverPackEdited")
	}
	applyResourceAuthorEvent(&a, "os_drivers.update", "id=5 slug=Dell_5440 common=false patterns=2", "operator", t2)
	if got := a.OSDriverPackEdited[5]; got.Actor != "operator" || !got.At.Equal(t2) {
		t.Fatalf("after update: got %+v, want operator @ %v", got, t2)
	}
	applyResourceAuthorEvent(&a, "os_drivers.add_items", "id=5 slug=Dell_5440 subdir=WLAN inf=4 files=12 size=1024", "ivanov", t3)
	if got := a.OSDriverPackEdited[5]; got.Actor != "ivanov" || !got.At.Equal(t3) {
		t.Fatalf("after add_items: got %+v, want ivanov @ %v", got, t3)
	}
	cloned := a.clone()
	if got := cloned.OSDriverPackEdited[5]; got.Actor != "ivanov" || !got.At.Equal(t3) {
		t.Fatalf("clone did not preserve OSDriverPackEdited: got %+v", got)
	}
	t4 := t3.Add(time.Minute)
	applyResourceAuthorEvent(&a, "os_drivers.delete_infs", "id=5 slug=Dell_5440 deleted=WLAN/net inf=3 files=9 size=512", "admin", t4)
	if got := a.OSDriverPackEdited[5]; got.Actor != "admin" || !got.At.Equal(t4) {
		t.Fatalf("after delete_infs: got %+v, want admin @ %v", got, t4)
	}
	t5 := t4.Add(time.Minute)
	applyResourceAuthorEvent(&a, "os_drivers.move_infs", "id=5 slug=Dell_5440 target=NET moved=WLAN/net", "petrov", t5)
	if got := a.OSDriverPackEdited[5]; got.Actor != "petrov" || !got.At.Equal(t5) {
		t.Fatalf("after move_infs: got %+v, want petrov @ %v", got, t5)
	}
	t6 := t5.Add(time.Minute)
	applyResourceAuthorEvent(&a, "os_drivers.create_folder", "id=5 slug=Dell_5440 folder=NET", "sidorov", t6)
	if got := a.OSDriverPackEdited[5]; got.Actor != "sidorov" || !got.At.Equal(t6) {
		t.Fatalf("after create_folder: got %+v, want sidorov @ %v", got, t6)
	}
	t7 := t6.Add(time.Minute)
	applyResourceAuthorEvent(&a, "os_drivers.toggle_batch", "ids=5,8 slugs=Dell_5440,HP_840 enabled=false count=2", "volkov", t7)
	for _, id := range []int64{5, 8} {
		if got := a.OSDriverPackEdited[id]; got.Actor != "volkov" || !got.At.Equal(t7) {
			t.Fatalf("after toggle_batch id=%d: got %+v, want volkov @ %v", id, got, t7)
		}
	}
}

func TestOSDriverUploadSubmitInitialDisabledState(t *testing.T) {
	recWithPacks := httptest.NewRecorder()
	render(recWithPacks, "drivers", pageData{
		Info:          requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: "ru"}, CSRF: "tok", Path: "/drivers"},
		ActiveTab:     "os",
		OSDriverPacks: []OSDriverPack{{ID: 1, Slug: "qemu", Title: "qemu", Enabled: true}},
	})
	if !strings.Contains(recWithPacks.Body.String(), `id="os-driver-upload-submit" disabled>Загрузить в пакет</button>`) {
		t.Fatalf("expected #os-driver-upload-submit to be disabled when existing pack tab is active")
	}

	recEmpty := httptest.NewRecorder()
	render(recEmpty, "drivers", pageData{
		Info:      requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: "ru"}, CSRF: "tok", Path: "/drivers"},
		ActiveTab: "os",
	})
	if !strings.Contains(recEmpty.Body.String(), `id="os-driver-upload-submit" disabled>Создать пакет</button>`) {
		t.Fatalf("expected #os-driver-upload-submit to be disabled when new pack slug is empty")
	}

	recPack := httptest.NewRecorder()
	render(recPack, "os_driver_pack", pageData{
		Info:         requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: "ru"}, CSRF: "tok", Path: "/drivers/os/1"},
		OSDriverPack: OSDriverPack{ID: 1, Slug: "qemu", Title: "qemu", Enabled: true},
	})
	if !strings.Contains(recPack.Body.String(), `id="os-add-submit" disabled>Загрузить в пакет</button>`) {
		t.Fatalf("expected #os-add-submit to be disabled initially")
	}
}

func TestOSDriversScriptEnablesUploadSubmitOnlyAfterFileSelected(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}
	script := `
const fs = require('fs');
const vm = require('vm');
const assert = require('assert');

function makeEl(id, extra) {
  const listeners = Object.create(null);
  const el = Object.assign({
    id,
    hidden: false,
    disabled: false,
    checked: false,
    value: '',
    textContent: '',
    innerHTML: '',
    files: [],
    dataset: {},
    style: {},
    parentNode: null,
    classList: { toggle() {}, add() {}, remove() {} },
    setAttribute() {},
    appendChild() {},
    moveBefore(node) { node.parentNode = this; },
    insertBefore(node) { node.parentNode = this; },
    showModal() { this.open = true; },
    close() { this.open = false; },
    addEventListener(type, fn) { (listeners[type] ||= []).push(fn); },
    dispatch(type, ev) { (listeners[type] || []).forEach(fn => fn(ev || { target: this, preventDefault() {} })); },
  }, extra || {});
  return el;
}

const byId = Object.create(null);
function reg(id, extra) { const e = makeEl(id, extra); byId[id] = e; return e; }

// Upload dialog elements (/drivers?tab=os)
const uploadDialog = reg('os-driver-upload-dialog');
const openUploadBtn = reg('os-driver-open-upload');
const uploadForm = reg('os-driver-upload-form', {
  dataset: {
    defaultTab: 'existing',
    txtSubmitExisting: 'Загрузить в пакет',
    txtSubmitNew: 'Создать пакет',
    txtSubmitNewFiles: 'Создать и загрузить',
  }
});
const tabExisting = makeEl('tab-existing', { dataset: { osUploadTab: 'existing' } });
const tabNew = makeEl('tab-new', { dataset: { osUploadTab: 'new' } });
reg('os-upload-pane-existing');
reg('os-upload-pane-new', { hidden: true });
const existingSourceSlot = reg('os-existing-source-slot');
const newSourceSlot = reg('os-new-source-slot');
const uploadSourceBox = reg('os-upload-source-box', { parentNode: existingSourceSlot });
const newFilesHint = reg('os-new-files-hint', { hidden: true });
reg('os-existing-pack', { value: '1' });
reg('os-existing-subdir-wrap');
const existingSubdirInput = reg('os-existing-subdir');
const newTitleInput = reg('os-driver-title');
const newSlugInput = reg('os-driver-slug');
const newCommonCheck = reg('os-driver-common');
reg('os-driver-patterns-wrap');
const zipRadio = reg('os-driver-kind-zip', { checked: true });
const folderRadio = reg('os-driver-kind-folder', { checked: false });
reg('os-driver-zip-wrap');
reg('os-driver-folder-wrap', { hidden: true });
const zipInput = reg('os-driver-zip-file');
const folderInput = reg('os-driver-folder-files');
reg('os-driver-zip-preview', { hidden: true });
reg('os-driver-upload-progress', { hidden: true });
reg('os-driver-upload-error', { hidden: true });
const uploadSubmit = reg('os-driver-upload-submit', { disabled: true });

// Add dialog elements (/drivers/os/{id})
reg('os-pack-contents-root', { dataset: { packId: '1', packSlug: 'qemu' } });
const addDialog = reg('os-driver-add-dialog');
const openAddBtn = reg('os-pack-open-add');
reg('os-driver-add-form', { dataset: { packId: '1' } });
const addZipRadio = reg('os-add-kind-zip', { checked: true });
const addFolderRadio = reg('os-add-kind-folder', { checked: false });
reg('os-add-zip-wrap');
reg('os-add-folder-wrap', { hidden: true });
const addZipInput = reg('os-add-zip-file');
const addFolderInput = reg('os-add-folder-files');
reg('os-add-zip-preview', { hidden: true });
reg('os-add-subdir-wrap');
reg('os-add-subdir');
reg('os-add-progress', { hidden: true });
reg('os-add-error', { hidden: true });
const addSubmit = reg('os-add-submit', { disabled: true });

const sandbox = {
  document: {
    documentElement: { lang: 'ru' },
    getElementById: (id) => byId[id] || null,
    querySelector: () => null,
    querySelectorAll: (sel) => sel === '[data-os-upload-tab]' ? [tabExisting, tabNew] : [],
    createElement: () => makeEl('el'),
    createTextNode: (t) => ({ textContent: t }),
    addEventListener() {},
  },
  window: { location: { href: '' } },
  fetch: () => new Promise(() => {}),
  URLSearchParams,
  Event: function (t) { this.type = t; },
};

vm.runInNewContext(fs.readFileSync('os_drivers.js', 'utf8'), sandbox);

// 1. Upload dialog: existing tab starts disabled, even after opening.
openUploadBtn.dispatch('click');
assert.strictEqual(uploadSubmit.disabled, true, 'existing tab must stay disabled without files');
assert.strictEqual(uploadSourceBox.parentNode, existingSourceSlot);
assert.strictEqual(newFilesHint.hidden, true);

// Selecting a ZIP on existing tab enables button and fills subdir + preserves file when switching to new tab.
zipInput.files = [{ name: 'virtio.zip' }];
zipInput.dispatch('change');
assert.strictEqual(uploadSubmit.disabled, false, 'selecting ZIP must enable submit');
assert.strictEqual(existingSubdirInput.value, 'virtio');

// Operator realizes they wanted "New pack" and switches tab: chosen ZIP and auto-filled slug stay intact.
tabNew.dispatch('click');
assert.strictEqual(uploadSourceBox.parentNode, newSourceSlot, 'source box must move to new tab slot');
assert.strictEqual(newFilesHint.hidden, false);
assert.strictEqual(zipInput.files.length, 1, 'selected ZIP must be preserved across tabs');
assert.strictEqual(newSlugInput.value, 'virtio', 'slug must be auto-filled from preserved ZIP');
assert.strictEqual(uploadSubmit.textContent, 'Создать и загрузить');
assert.strictEqual(uploadSubmit.disabled, false, 'new tab submit must stay enabled with preserved ZIP');

// Switching to folder mode (no folder selected) keeps new tab enabled if slug is filled, switches label.
zipRadio.checked = false;
folderRadio.checked = true;
folderRadio.dispatch('change');
assert.strictEqual(uploadSubmit.textContent, 'Создать пакет');
assert.strictEqual(uploadSubmit.disabled, false);

// Clearing slug disables new tab submit; typing title re-enables it.
newSlugInput.value = '   ';
newSlugInput.dispatch('input');
assert.strictEqual(uploadSubmit.disabled, true, 'blank slug must disable submit');
newTitleInput.value = 'Dell Latitude 5440';
newTitleInput.dispatch('input');
assert.strictEqual(newSlugInput.value, 'Dell_Latitude_5440');
assert.strictEqual(uploadSubmit.disabled, false, 'auto-filled slug from title must enable submit');

// Checking _common auto-fills _common slug and enables submit.
newSlugInput.value = '';
newSlugInput.dispatch('input');
newCommonCheck.checked = true;
newCommonCheck.dispatch('change');
assert.strictEqual(newSlugInput.value, '_common');
assert.strictEqual(uploadSubmit.disabled, false, '_common checkbox must enable submit');

// Selecting folder on new tab and switching back to existing tab preserves folder & enables submit.
existingSubdirInput.value = '';
folderInput.files = [{ name: 'net.inf', webkitRelativePath: 'WLAN/net.inf' }];
folderInput.dispatch('change');
tabExisting.dispatch('click');
assert.strictEqual(uploadSourceBox.parentNode, existingSourceSlot, 'source box must move back to existing slot');
assert.strictEqual(newFilesHint.hidden, true);
assert.strictEqual(folderInput.files.length, 1, 'selected folder must be preserved back to existing tab');
assert.strictEqual(existingSubdirInput.value, 'WLAN', 'subdir must be auto-filled from preserved folder');
assert.strictEqual(uploadSubmit.textContent, 'Загрузить в пакет');
assert.strictEqual(uploadSubmit.disabled, false, 'existing tab must be enabled with preserved folder');

// Clearing folder disables existing tab submit.
folderInput.files = [];
folderInput.dispatch('change');
assert.strictEqual(uploadSubmit.disabled, true, 'clearing folder must disable submit');

// 2. Add dialog on pack page: starts disabled, enables after file selected, resets on reopen.
openAddBtn.dispatch('click');
assert.strictEqual(addSubmit.disabled, true, 'add dialog must be disabled on open');

addZipInput.files = [{ name: 'gpu.zip' }];
addZipInput.dispatch('change');
assert.strictEqual(addSubmit.disabled, false, 'selecting ZIP in add dialog must enable submit');

addZipRadio.checked = false;
addFolderRadio.checked = true;
addFolderRadio.dispatch('change');
assert.strictEqual(addSubmit.disabled, true, 'switching to empty folder in add dialog must disable submit');

addFolderInput.files = [{ name: 'a.inf', webkitRelativePath: 'GPU/a.inf' }];
addFolderInput.dispatch('change');
assert.strictEqual(addSubmit.disabled, false, 'selecting folder in add dialog must enable submit');

// Reopening add dialog clears inputs and disables submit.
addZipInput.files = [];
addFolderInput.files = [];
openAddBtn.dispatch('click');
assert.strictEqual(addSubmit.disabled, true, 'reopening add dialog must disable submit');
`
	cmd := exec.Command(node, "-e", script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("node verification failed: %v\n%s", err, string(out))
	}
}

func TestOSDriverDisabledEntriesHelpers(t *testing.T) {
	got := toggleDisabledEntry(nil, "WiFi", false)
	if !isOSDriverEntryDisabled(got, "wifi") {
		t.Fatalf("expected wifi to be disabled, got %v", got)
	}
	got = toggleDisabledEntry(got, "Video", false)
	if len(got) != 2 {
		t.Fatalf("expected 2 disabled entries, got %v", got)
	}
	renamed, changed := renameDisabledEntry(got, "wifi", "WLAN")
	if !changed || !isOSDriverEntryDisabled(renamed, "WLAN") || isOSDriverEntryDisabled(renamed, "WiFi") {
		t.Fatalf("unexpected rename result: %v (changed=%v)", renamed, changed)
	}
	pruned, pChanged := pruneDisabledEntries(renamed, []string{"Chipset", "WLAN"})
	if !pChanged || len(pruned) != 1 || pruned[0] != "WLAN" {
		t.Fatalf("unexpected prune result: %v (changed=%v)", pruned, pChanged)
	}
	enabledBack := toggleDisabledEntry(pruned, "wlan", true)
	if len(enabledBack) != 0 {
		t.Fatalf("expected empty disabled entries after re-enable, got %v", enabledBack)
	}
}

func TestDecorateOSDriverContentsAndToggleUI(t *testing.T) {
	pack := OSDriverPack{
		ID:              9,
		Slug:            "t14",
		Title:           "ThinkPad T14",
		SourceKind:      "web",
		Enabled:         false,
		DisabledEntries: []string{"video"},
		INFCount:        6,
		FileCount:       20,
		SizeBytes:       1024 * 1024,
	}
	raw := agent.OSDriverPackContents{
		Slug:      "t14",
		INFCount:  6,
		FileCount: 20,
		SizeBytes: 1024 * 1024,
		Entries: []agent.OSDriverPackEntry{
			{Name: "chipset", Kind: "dir", INFCount: 2, FileCount: 8},
			{Name: "video", Kind: "dir", INFCount: 3, FileCount: 10},
			{Name: "root.inf", Kind: "file", INFCount: 1, FileCount: 1},
		},
	}
	dec := decorateOSDriverContents(pack, raw)
	if dec.PackEnabled || dec.TotalDirs != 2 || dec.ActiveDirs != 1 {
		t.Fatalf("unexpected decorated summary: %+v", dec)
	}
	if dec.Entries[0].Disabled || !dec.Entries[1].Disabled || dec.Entries[2].Disabled {
		t.Fatalf("unexpected entry disabled flags: %+v", dec.Entries)
	}

	// Table view (Variant 1A): disabled row, chip, toggle item in menu, bulk Enable/Disable buttons.
	recTable := httptest.NewRecorder()
	render(recTable, "drivers", pageData{
		Info:          requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: "ru"}, CSRF: "tok", Path: "/drivers"},
		ActiveTab:     "os",
		OSDriverPacks: []OSDriverPack{pack},
		OSDriverUsage: buildOSDriverPackUsage([]OSDriverPack{pack}, []Installation{{ID: 1, Title: "Win11", OSDriversMode: OSDriversModeAuto}}),
	})
	tableHTML := recTable.Body.String()
	for _, want := range []string{
		`class="is-disabled-row"`,
		`Отключён`,
		`1 откл.`,
		`action="/drivers/os/9/toggle"`,
		`Включить пакет`,
		`id="os-driver-packs-enable-form"`,
		`id="os-driver-packs-disable-form"`,
	} {
		if !strings.Contains(tableHTML, want) {
			t.Fatalf("drivers table missing %q", want)
		}
	}

	// Pack page (Variant 2A): header switch + disabled banner for operator, hidden switch for observer.
	recPack := httptest.NewRecorder()
	render(recPack, "os_driver_pack", pageData{
		Info:         requestContext{User: User{ID: 2, Username: "op", Role: "operator", Language: "ru"}, CSRF: "tok", Path: "/drivers/os/9"},
		OSDriverPack: pack,
	})
	packHTML := recPack.Body.String()
	for _, want := range []string{
		`id="os-pack-toggle-input"`,
		`id="os-pack-disabled-banner"`,
		`id="os-pack-reenable-btn"`,
		`data-can-toggle="1"`,
		`id="os-contents-active-badge"`,
	} {
		if !strings.Contains(packHTML, want) {
			t.Fatalf("os_driver_pack page missing %q", want)
		}
	}

	recObs := httptest.NewRecorder()
	render(recObs, "os_driver_pack", pageData{
		Info:         requestContext{User: User{ID: 3, Username: "obs", Role: "observer", Language: "ru"}, CSRF: "tok", Path: "/drivers/os/9"},
		OSDriverPack: pack,
	})
	obsHTML := recObs.Body.String()
	if strings.Contains(obsHTML, `id="os-pack-toggle-input"`) || !strings.Contains(obsHTML, `data-can-toggle="0"`) {
		t.Fatalf("observer must not get interactive toggle controls on os_driver_pack")
	}
}

func TestOSDriversUsageOverflowPopoverAndPackPage(t *testing.T) {
	pack := OSDriverPack{
		ID:            14,
		Slug:          "Dell_5440",
		Title:         "Dell Latitude 5440",
		SourceKind:    "web",
		Enabled:       true,
		INFCount:      4,
		ModelPatterns: []string{"Latitude 5440*"},
	}
	installs := []Installation{
		{ID: 1, Title: "Win11_A", OSDriversMode: OSDriversModeAuto},
		{ID: 2, Title: "Win11_B", OSDriversMode: OSDriversModeAuto},
		{ID: 3, Title: "Win11_C", OSDriversMode: OSDriversModeAuto},
		{ID: 4, Title: "Win11_D", OSDriversMode: OSDriversModeAuto},
		{ID: 5, Title: "Win11_E", OSDriversMode: OSDriversModeAuto},
		{ID: 6, Title: "Win11_Manual", OSDriversMode: OSDriversModeManual, OSDriverPackIDs: []int64{14}},
	}
	usage := buildOSDriverPackUsage([]OSDriverPack{pack}, installs)

	// Table view: 3 preview auto links + "+ ещё 2" popover with all 5 auto links.
	recTable := httptest.NewRecorder()
	render(recTable, "drivers", pageData{
		Info:          requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: "ru"}, CSRF: "tok", Path: "/drivers"},
		ActiveTab:     "os",
		OSDriverPacks: []OSDriverPack{pack},
		OSDriverUsage: usage,
	})
	tableHTML := recTable.Body.String()
	for _, want := range []string{
		`href="/installations/6/edit">Win11_Manual</a>`,
		`href="/installations/1/edit">Win11_A</a>`,
		`href="/installations/3/edit">Win11_C</a>`,
		`Ещё 2`,
		`popovertarget="os-use-pop-auto-14"`,
		`id="os-use-pop-auto-14"`,
		`href="/installations/5/edit">Win11_E</a>`,
	} {
		if !strings.Contains(tableHTML, want) {
			t.Fatalf("drivers table missing %q", want)
		}
	}

	// Pack detail page: full list of manual + auto links without truncation.
	recPack := httptest.NewRecorder()
	render(recPack, "os_driver_pack", pageData{
		Info:          requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: "ru"}, CSRF: "tok", Path: "/drivers/os/14"},
		OSDriverPack:  pack,
		OSDriverUsage: usage,
	})
	packHTML := recPack.Body.String()
	for _, want := range []string{
		`class="card os-pack-side-card os-pack-usage-card"`,
		`Использование`,
		`Загрузки`,
		`href="/installations/6/edit">Win11_Manual</a>`,
		`href="/installations/1/edit">Win11_A</a>`,
		`href="/installations/5/edit">Win11_E</a>`,
	} {
		if !strings.Contains(packHTML, want) {
			t.Fatalf("os_driver_pack missing %q", want)
		}
	}
	toggleIdx := strings.Index(packHTML, `id="os-pack-toggle-wrap"`)
	addIdx := strings.Index(packHTML, `id="os-pack-open-add"`)
	menuBtnIdx := strings.Index(packHTML, `popovertarget="os-pack-header-menu"`)
	menuIdx := strings.Index(packHTML, `id="os-pack-header-menu"`)
	historyIdx := strings.Index(packHTML, `data-entity-history-open`)
	downloadIdx := strings.Index(packHTML, `id="os-pack-download-btn"`)
	deleteIdx := strings.Index(packHTML, `data-dialog-open="os-driver-delete-pack-dialog"`)
	if toggleIdx < 0 || addIdx < 0 || menuBtnIdx < 0 || menuIdx < 0 || historyIdx < 0 || downloadIdx < 0 || deleteIdx < 0 {
		t.Fatalf("missing header controls in os_driver_pack (toggle=%d add=%d menuBtn=%d menu=%d history=%d download=%d delete=%d)", toggleIdx, addIdx, menuBtnIdx, menuIdx, historyIdx, downloadIdx, deleteIdx)
	}
	if !(toggleIdx < addIdx && addIdx < menuBtnIdx && menuBtnIdx < menuIdx && menuIdx < historyIdx && historyIdx < downloadIdx && downloadIdx < deleteIdx) {
		t.Fatalf("expected toggle, add button, sandwich trigger and History/Download/Delete inside os-pack-header-menu (toggle=%d add=%d menuBtn=%d menu=%d history=%d download=%d delete=%d)", toggleIdx, addIdx, menuBtnIdx, menuIdx, historyIdx, downloadIdx, deleteIdx)
	}
	// Observer sees History button directly without sandwich menu.
	recObs := httptest.NewRecorder()
	render(recObs, "os_driver_pack", pageData{
		Info:          requestContext{User: User{ID: 2, Username: "viewer", Role: "observer", Language: "ru"}, CSRF: "tok", Path: "/drivers/os/14"},
		OSDriverPack:  pack,
		OSDriverUsage: usage,
	})
	obsHTML := recObs.Body.String()
	if !strings.Contains(obsHTML, `data-entity-history-open`) || strings.Contains(obsHTML, `id="os-pack-header-menu"`) || strings.Contains(obsHTML, `id="os-pack-open-add"`) {
		t.Fatalf("observer should see History button directly without os-pack-header-menu or add button")
	}

	// Disabled pack on detail page shows the disabled note.
	disabledPack := pack
	disabledPack.Enabled = false
	recOff := httptest.NewRecorder()
	render(recOff, "os_driver_pack", pageData{
		Info:          requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: "ru"}, CSRF: "tok", Path: "/drivers/os/14"},
		OSDriverPack:  disabledPack,
		OSDriverUsage: usage,
	})
	if !strings.Contains(recOff.Body.String(), "пакет отключён, привязки не применяются") {
		t.Fatalf("disabled os_driver_pack missing disabled usage note")
	}
}

func TestOSDriversStatsTableAndPackPage(t *testing.T) {
	now := time.Date(2026, 12, 16, 14, 20, 0, 0, time.UTC)
	pack := OSDriverPack{
		ID:         11,
		Slug:       "Lenovo_E14_intel",
		Title:      "Lenovo E14 intel",
		SourceKind: "smb",
		Enabled:    true,
		INFCount:   88,
		FileCount:  1918,
		SizeBytes:  3600 * 1024 * 1024,
	}
	stat := OSDriverPackStatView{
		AppliedCount:  18,
		OKCount:       16,
		ErrorCount:    2,
		LastAppliedAt: &now,
		Recent: []OSDriverPackRecentMachineView{
			{MachineID: 42, Label: "NB-LENOVO-041", Model: "21M7001FRT", Status: "ok", At: now},
			{MachineID: 43, Label: "NB-LENOVO-039", Model: "21M8000ART", Status: "error", Code: 2, At: now.Add(-time.Hour)},
		},
	}

	// Table (Variant 1B): Applications column with total, ok/error dots, and tooltip.
	recTable := httptest.NewRecorder()
	render(recTable, "drivers", pageData{
		Info:          requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: langRU}, CSRF: "tok", Path: "/drivers"},
		ActiveTab:     "os",
		OSDriverPacks: []OSDriverPack{pack},
		OSDriverStats: map[string]OSDriverPackStatView{pack.Slug: stat},
	})
	tableHTML := recTable.Body.String()
	for _, want := range []string{
		`Применения`,
		`os-stat-total">18</div>`,
		`os-stat-ok mono"><span class="dot dot-ok" aria-hidden="true"></span>16</span>`,
		`os-stat-bad mono"><span class="dot dot-error" aria-hidden="true"></span>2</span>`,
		`Последнее применение:`,
	} {
		if !strings.Contains(tableHTML, want) {
			t.Fatalf("drivers table stats missing %q", want)
		}
	}

	// Pack page (Variant 1): compact summary row + button opening recent applications dialog.
	recPack := httptest.NewRecorder()
	render(recPack, "os_driver_pack", pageData{
		Info:             requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: langRU}, CSRF: "tok", Path: "/drivers/os/11"},
		OSDriverPack:     pack,
		OSDriverPackStat: stat,
	})
	packHTML := recPack.Body.String()
	for _, want := range []string{
		`class="os-pack-stats-body"`,
		`Применения`,
		`<strong class="mono">18</strong>`,
		`16</span> успешно`,
		`2</span> с ошибкой`,
		`data-dialog-open="os-pack-recent-dialog"`,
		`Последние машины`,
		`id="os-pack-recent-dialog"`,
		`href="/events/machines/42">NB-LENOVO-041</a>`,
		`21M7001FRT`,
		`href="/events/machines/43">NB-LENOVO-039</a>`,
	} {
		if !strings.Contains(packHTML, want) {
			t.Fatalf("pack page stats missing %q", want)
		}
	}
	if strings.Contains(packHTML, `os-pack-recent-list`) {
		t.Fatal("pack page must not render inline wrapped os-pack-recent-list")
	}
	if got := cleanOSDriverMachineModel("Standard+PC+(i440FX+++PIIX,+1996)"); got != "Standard PC (i440FX + PIIX, 1996)" {
		t.Fatalf("cleanOSDriverMachineModel(+ encoded) = %q", got)
	}
	if got := cleanOSDriverMachineModel("Standard PC (i440FX + PIIX, 1996)"); got != "Standard PC (i440FX + PIIX, 1996)" {
		t.Fatalf("cleanOSDriverMachineModel(plain) = %q", got)
	}
}

func TestOSDriversContentsSearchFiltersINFs(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}
	script := `
const fs = require('fs');
const vm = require('vm');
const assert = require('assert');

function makeEl(tag, id, extra) {
  const listeners = Object.create(null);
  const children = [];
  const el = Object.assign({
    tagName: (tag || 'div').toUpperCase(),
    id: id || '',
    hidden: false,
    disabled: false,
    value: '',
    textContent: '',
    _innerHTML: '',
    dataset: {},
    style: {},
    children,
    classList: { toggle() {}, add() {}, remove() {} },
    setAttribute() {},
    appendChild(child) { children.push(child); return child; },
    addEventListener(type, fn) { (listeners[type] ||= []).push(fn); },
    dispatch(type, ev) { (listeners[type] || []).forEach(fn => fn(ev || { target: this, preventDefault() {} })); },
  }, extra || {});
  Object.defineProperty(el, 'innerHTML', {
    get() { return this._innerHTML; },
    set(v) { this._innerHTML = v; if (v === '') children.length = 0; }
  });
  return el;
}

function collectText(node) {
  if (!node) return '';
  let out = node.textContent || '';
  if (Array.isArray(node.children)) {
    for (const c of node.children) out += ' ' + collectText(c);
  }
  return out;
}

const byId = Object.create(null);
function reg(id, extra) { const e = makeEl('div', id, extra); byId[id] = e; return e; }

const contentsRoot = reg('os-pack-contents-root', {
  dataset: { packId: '1', packSlug: 'qemu-vm', txtFiles: 'файлов', txtFolders: 'папок', txtNoInf: 'NO_INF' },
  querySelector() { return null; }
});
reg('os-contents-status');
reg('os-contents-split', { hidden: true });
const listEl = reg('os-contents-list');
const detailEl = reg('os-contents-detail');
reg('os-contents-inf-badge');
reg('os-contents-summary');
const filterInput = reg('os-contents-q');

const sample = {
  slug: 'qemu-vm',
  inf_count: 4,
  file_count: 10,
  size_bytes: 2048,
  entries: [
    {
      name: 'qemu-vm-qemu-vm-virtio',
      kind: 'dir',
      inf_count: 2,
      file_count: 5,
      size_bytes: 1024,
      content_sha256: 'deadbeef12345678',
      infs: [
        {
          path: 'qemu-vm-qemu-vm-virtio/Balloon/balloon.inf',
          size_bytes: 512,
          sha256: 'b06919cf00000000',
          class: 'System',
          provider: 'Red Hat, Inc.',
          driver_date: '2026-07-22',
          driver_version: '100.103.104.30200',
          hardware_ids: ['PCI\\VEN_1AF4&DEV_1002', 'PCI\\VEN_1AF4&DEV_1002&SUBSYS_11001AF4']
        },
        {
          path: 'qemu-vm-qemu-vm-virtio/viostor/viostor.inf',
          size_bytes: 512,
          sha256: 'dcf8444f00000000',
          class: 'SCSIAdapter',
          provider: 'Red Hat, Inc.',
          driver_date: '2026-07-22',
          driver_version: '100.103.104.30200',
          hardware_ids: ['PCI\\VEN_1AF4&DEV_1001']
        }
      ]
    },
    {
      name: 'qemu-vm-virtio',
      kind: 'dir',
      inf_count: 2,
      file_count: 5,
      size_bytes: 1024,
      content_sha256: 'deadbeef12345678',
      infs: [
        {
          path: 'qemu-vm-virtio/Balloon/balloon.inf',
          size_bytes: 512,
          sha256: 'b06919cf00000000',
          class: 'System',
          provider: 'Red Hat, Inc.',
          driver_date: '2026-07-22',
          driver_version: '100.103.104.30200',
          hardware_ids: ['PCI\\VEN_1AF4&DEV_1002', 'PCI\\VEN_1AF4&DEV_1002&SUBSYS_11001AF4']
        },
        {
          path: 'qemu-vm-virtio/viostor/viostor.inf',
          size_bytes: 512,
          sha256: 'dcf8444f00000000',
          class: 'SCSIAdapter',
          provider: 'Red Hat, Inc.',
          driver_date: '2026-07-22',
          driver_version: '100.103.104.30200',
          hardware_ids: ['PCI\\VEN_1AF4&DEV_1001']
        }
      ]
    }
  ]
};

const sandbox = {
  document: {
    documentElement: { lang: 'ru' },
    getElementById: (id) => byId[id] || null,
    querySelector: () => null,
    querySelectorAll: () => [],
    createElement: (tag) => makeEl(tag),
    createTextNode: (t) => ({ textContent: t }),
    addEventListener() {},
  },
  window: { location: { href: '' }, addEventListener() {} },
  fetch: () => Promise.resolve({ ok: true, json: () => Promise.resolve(sample) }),
  URLSearchParams,
  Event: function (t) { this.type = t; },
};

vm.runInNewContext(fs.readFileSync('os_drivers.js', 'utf8'), sandbox);

setImmediate(() => {
  // Initial render shows both INFs
  let detailTxt = collectText(detailEl);
  assert(detailTxt.includes('balloon.inf'), 'initial render must include balloon.inf');
  assert(detailTxt.includes('viostor.inf'), 'initial render must include viostor.inf');

  // Filter by Hardware ID matching only balloon.inf
  filterInput.value = 'PCI\\VEN_1AF4&DEV_1002';
  filterInput.dispatch('input');
  detailTxt = collectText(detailEl);
  assert(detailTxt.includes('balloon.inf'), 'filtered render must include balloon.inf');
  assert(!detailTxt.includes('viostor.inf'), 'filtered render must exclude non-matching viostor.inf');
  assert(collectText(listEl).includes('1 / 2 INF'), 'left folder list must show matched INF count');
  assert(detailTxt.includes('1 / 2 INF'), 'right header must show matched INF count');

  // Filter by secondary Hardware ID displays that matched ID in subtitle
  filterInput.value = 'SUBSYS_11001AF4';
  filterInput.dispatch('input');
  detailTxt = collectText(detailEl);
  assert(detailTxt.includes('balloon.inf'), 'secondary HWID search must include balloon.inf');
  assert(!detailTxt.includes('viostor.inf'), 'secondary HWID search must exclude viostor.inf');
  assert(detailTxt.includes('SUBSYS_11001AF4'), 'secondary HWID search must show matched Hardware ID in subtitle');

  // Filter by folder content SHA keeps folder and shows all its INFs
  filterInput.value = 'deadbeef';
  filterInput.dispatch('input');
  detailTxt = collectText(detailEl);
  assert(detailTxt.includes('balloon.inf') && detailTxt.includes('viostor.inf'), 'folder SHA match must display all INFs in folder');

  // Clearing via search event restores everything
  filterInput.value = '';
  filterInput.dispatch('search');
  detailTxt = collectText(detailEl);
  assert(detailTxt.includes('balloon.inf') && detailTxt.includes('viostor.inf'), 'clearing search must restore all INFs');
});
`
	cmd := exec.Command(node, "-e", script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("node verification failed: %v\n%s", err, string(out))
	}
}

func TestOSDriverINFDeleteUIAndScript(t *testing.T) {
	pack := OSDriverPack{ID: 5, Slug: "qemu", Title: "QEMU", Enabled: true}
	for _, tc := range []struct {
		role string
		want bool
	}{
		{role: "admin", want: true},
		{role: "operator", want: false},
		{role: "observer", want: false},
	} {
		rec := httptest.NewRecorder()
		render(rec, "os_driver_pack", pageData{
			Info:         requestContext{User: User{ID: 1, Username: "u", Role: tc.role, Language: langRU}, CSRF: "tok", Path: "/drivers/os/5"},
			OSDriverPack: pack,
		})
		hasDlg := strings.Contains(rec.Body.String(), `id="os-driver-inf-delete-dialog"`)
		if hasDlg != tc.want {
			t.Fatalf("role=%s: has #os-driver-inf-delete-dialog = %v, want %v", tc.role, hasDlg, tc.want)
		}
		hasMoveDlg := strings.Contains(rec.Body.String(), `id="os-driver-inf-move-dialog"`)
		wantMoveDlg := tc.role != "observer"
		if hasMoveDlg != wantMoveDlg {
			t.Fatalf("role=%s: has #os-driver-inf-move-dialog = %v, want %v", tc.role, hasMoveDlg, wantMoveDlg)
		}
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}
	script := `
const fs = require('fs');
const vm = require('vm');
const assert = require('assert');

function makeEl(tag, id, extra) {
  const listeners = Object.create(null);
  const children = [];
  const el = Object.assign({
    tagName: (tag || 'div').toUpperCase(),
    id: id || '',
    type: '',
    className: '',
    hidden: false,
    disabled: false,
    checked: false,
    indeterminate: false,
    open: false,
    value: '',
    textContent: '',
    _innerHTML: '',
    dataset: {},
    style: {},
    children,
    classList: { toggle() {}, add() {}, remove() {} },
    setAttribute() {},
    appendChild(child) { children.push(child); return child; },
    showModal() { this.open = true; },
    close() { this.open = false; },
    addEventListener(type, fn) { (listeners[type] ||= []).push(fn); },
    dispatch(type, ev) { (listeners[type] || []).forEach(fn => fn(ev || { target: this, preventDefault() {} })); },
  }, extra || {});
  Object.defineProperty(el, 'innerHTML', {
    get() { return this._innerHTML; },
    set(v) { this._innerHTML = v; if (v === '') children.length = 0; }
  });
  return el;
}

function findAll(node, pred, out) {
  out = out || [];
  if (!node) return out;
  if (pred(node)) out.push(node);
  if (Array.isArray(node.children)) {
    for (const c of node.children) findAll(c, pred, out);
  }
  return out;
}

function collectText(node) {
  if (!node) return '';
  let out = node.textContent || '';
  if (Array.isArray(node.children)) {
    for (const c of node.children) out += ' ' + collectText(c);
  }
  return out;
}

const byId = Object.create(null);
function reg(id, extra) { const e = makeEl('div', id, extra); byId[id] = e; return e; }

reg('os-pack-contents-root', {
  dataset: {
    packId: '5', packSlug: 'qemu', canDelete: '1', csrf: 'tok123',
    txtFiles: 'файлов', txtFolders: 'папок', txtNoInf: 'NO_INF',
    txtDelInf: 'Удалить драйвер', txtDelInfs: 'Удалить драйверы',
    txtDelSelected: 'Удалить выбранные', txtSelected: 'Выбрано:',
    txtClearSel: 'Снять выбор', txtDelDirWarn: 'Будет удалена папка с диска',
    txtDelFileWarn: 'Будет удалён только файл, папка сохранится',
    txtDelMultiWarn: 'Будут удалены следующие элементы с диска:',
    txtDelKindDir: 'папка', txtDelKindFile: 'только файл',
    txtConfirmBtn: 'Подтвердить удаление', txtDeleting: 'Удаление...'
  },
  querySelector() { return null; }
});
reg('os-contents-status');
reg('os-contents-split', { hidden: true });
reg('os-contents-list');
const detailEl = reg('os-contents-detail');
reg('os-contents-inf-badge');
reg('os-contents-summary');
reg('os-contents-q');

const dlg = reg('os-driver-inf-delete-dialog');
reg('os-inf-del-title');
const dlgLead = reg('os-inf-del-lead');
const dlgList = reg('os-inf-del-list');
reg('os-inf-del-error', { hidden: true });
const dlgConfirm = reg('os-inf-del-confirm');

const initial = {
  slug: 'qemu', inf_count: 2, file_count: 4, size_bytes: 2048,
  entries: [{
    name: 'virtio', kind: 'dir', inf_count: 2, file_count: 4, size_bytes: 2048,
    infs: [
      { path: 'virtio/Balloon/balloon.inf', size_bytes: 512, delete_kind: 'dir', delete_target: 'virtio/Balloon', delete_file_count: 3, delete_size_bytes: 1536 },
      { path: 'virtio/shared.inf', size_bytes: 512, delete_kind: 'file', delete_target: 'virtio/shared.inf', delete_file_count: 1, delete_size_bytes: 512 }
    ]
  }]
};
const afterDelete = {
  slug: 'qemu', inf_count: 1, file_count: 1, size_bytes: 512,
  entries: [{
    name: 'virtio', kind: 'dir', inf_count: 1, file_count: 1, size_bytes: 512,
    infs: [
      { path: 'virtio/shared.inf', size_bytes: 512, delete_kind: 'file', delete_target: 'virtio/shared.inf', delete_file_count: 1, delete_size_bytes: 512 }
    ]
  }]
};

const fetches = [];
const sandbox = {
  document: {
    documentElement: { lang: 'ru' },
    getElementById: (id) => byId[id] || null,
    querySelector: () => null,
    querySelectorAll: () => [],
    createElement: (tag) => makeEl(tag),
    createTextNode: (t) => ({ textContent: t }),
    addEventListener() {},
  },
  window: { location: { href: '' }, addEventListener() {} },
  fetch: (url, opts) => {
    fetches.push({ url, opts });
    if (url.endsWith('/contents')) return Promise.resolve({ ok: true, json: () => Promise.resolve(initial) });
    if (url.endsWith('/infs/delete')) return Promise.resolve({ ok: true, json: () => Promise.resolve({ ok: true, contents: afterDelete }) });
    return Promise.reject(new Error('unexpected url: ' + url));
  },
  URLSearchParams,
  Event: function (t) { this.type = t; },
};

vm.runInNewContext(fs.readFileSync('os_drivers.js', 'utf8'), sandbox);

setImmediate(() => {
  const menuBtns = findAll(detailEl, n => n.className && n.className.includes('os-inf-menu-btn'));
  assert.strictEqual(menuBtns.length, 2, 'expected 2 per-row sandwich menu buttons');
  const delBtns = findAll(detailEl, n => n.className && n.className.includes('row-menu-danger') && n.textContent === 'Delete');
  assert.strictEqual(delBtns.length, 2, 'expected 2 per-row delete menu items');
  assert.strictEqual(findAll(detailEl, n => n.tagName === 'INPUT' && n.type === 'checkbox').length, 0, 'multi-select checkboxes must be hidden by default');

  const toggleBtns = findAll(detailEl, n => n.className && n.className.includes('os-inf-select-toggle'));
  assert.strictEqual(toggleBtns.length, 1, 'expected Select toggle button');
  toggleBtns[0].dispatch('click');

  const checkboxes = findAll(detailEl, n => n.tagName === 'INPUT' && n.type === 'checkbox');
  assert.strictEqual(checkboxes.length, 3, 'expected 1 header + 2 row checkboxes after enabling select mode');

  checkboxes[1].checked = true;
  checkboxes[1].dispatch('change');
  const bulkBars = findAll(detailEl, n => n.className === 'os-inf-bulk-bar');
  assert.strictEqual(bulkBars.length, 1, 'expected bulk bar when 1 row checked');
  assert(collectText(bulkBars[0]).includes('Удалить выбранные (1)'));

  const delBtns2 = findAll(detailEl, n => n.className && n.className.includes('row-menu-danger') && n.textContent === 'Delete');
  delBtns2[0].dispatch('click');
  assert.strictEqual(dlg.open, true, 'delete dialog must open');
  assert.strictEqual(dlgLead.textContent, 'Будет удалена папка с диска');
  assert(collectText(dlgList).includes('Y:\\os-drivers\\qemu\\virtio\\Balloon\\'));

  dlgConfirm.dispatch('click');
  setImmediate(() => {
    const delReq = fetches.find(f => f.url === '/drivers/os/5/infs/delete');
    assert(delReq, 'expected POST /drivers/os/5/infs/delete');
    assert(delReq.opts.body.includes('virtio%2FBalloon%2Fballoon.inf'), 'body must include balloon.inf path');
    assert.strictEqual(dlg.open, false, 'dialog must close after deletion');
    assert.strictEqual(findAll(detailEl, n => n.tagName === 'INPUT' && n.type === 'checkbox').length, 0, 'select mode must reset off after delete');
    const txt = collectText(detailEl);
    assert(!txt.includes('balloon.inf'), 'deleted balloon.inf must disappear');
    assert(txt.includes('shared.inf'), 'remaining shared.inf must stay');

    const remBtn = findAll(detailEl, n => n.className && n.className.includes('row-menu-danger') && n.textContent === 'Delete')[0];
    remBtn.dispatch('click');
    assert.strictEqual(dlgLead.textContent, 'Будет удалён только файл, папка сохранится');
  });
});
`
	cmd := exec.Command(node, "-e", script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("node verification failed: %v\n%s", err, string(out))
	}
}

func TestOSDriverCommonOnlyAllowedOnCreate(t *testing.T) {
	// 1. Creation dialog on /drivers?tab=os keeps the _common checkbox.
	recList := httptest.NewRecorder()
	render(recList, "drivers", pageData{
		Info:      requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: langRU}, CSRF: "tok", Path: "/drivers"},
		ActiveTab: "os",
	})
	if !strings.Contains(recList.Body.String(), `id="os-driver-common"`) {
		t.Fatal("expected #os-driver-common checkbox in creation dialog")
	}

	// 2. Existing pack detail page never renders an editable _common checkbox.
	recNormal := httptest.NewRecorder()
	render(recNormal, "os_driver_pack", pageData{
		Info:         requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: langRU}, CSRF: "tok", Path: "/drivers/os/2"},
		OSDriverPack: OSDriverPack{ID: 2, Slug: "Dell_5440", Title: "Dell 5440", IsCommon: false, Enabled: true},
	})
	if strings.Contains(recNormal.Body.String(), `os-driver-edit-common`) {
		t.Fatal("existing normal pack must not render editable _common checkbox")
	}
	if strings.Contains(recNormal.Body.String(), `Для всех моделей (_common)`) {
		t.Fatal("existing normal pack must not show _common chip")
	}

	recCommon := httptest.NewRecorder()
	render(recCommon, "os_driver_pack", pageData{
		Info:         requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: langRU}, CSRF: "tok", Path: "/drivers/os/1"},
		OSDriverPack: OSDriverPack{ID: 1, Slug: "_common", Title: "Common", IsCommon: true, Enabled: true},
	})
	if strings.Contains(recCommon.Body.String(), `os-driver-edit-common`) {
		t.Fatal("existing _common pack must not render editable _common checkbox")
	}
	if !strings.Contains(recCommon.Body.String(), `Для всех моделей (_common)`) {
		t.Fatal("existing _common pack must show read-only _common chip")
	}

	// 3. Handler rejects promoting an existing normal pack to is_common=1.
	st := &uploadTestStore{pack: OSDriverPack{ID: 2, Slug: "Dell_5440", Title: "Dell 5440", IsCommon: false, Enabled: true}}
	srv := &Server{Store: st, OSDrivers: &uploadTestAgent{}}
	form := url.Values{"title": {"Dell 5440"}, "is_common": {"1"}}
	req := httptest.NewRequest(http.MethodPost, "/drivers/os/2/metadata", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("id", "2")
	req = req.WithContext(context.WithValue(req.Context(), ctxKey{}, requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: langRU}}))
	rec := httptest.NewRecorder()
	srv.osDriverPackUpdateMetadata(rec, req)
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "error=") {
		t.Fatalf("expected redirect with error when promoting existing pack to _common, got %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
	if st.pack.IsCommon {
		t.Fatal("existing normal pack must remain IsCommon=false")
	}

	// 4. Handler preserves IsCommon=true when updating an existing _common pack without is_common field.
	stCommon := &uploadTestStore{pack: OSDriverPack{ID: 1, Slug: "_common", Title: "Common", IsCommon: true, Enabled: true}}
	srvCommon := &Server{Store: stCommon, OSDrivers: &uploadTestAgent{}}
	form2 := url.Values{"title": {"Common Updated"}, "description": {"All PCs"}}
	req2 := httptest.NewRequest(http.MethodPost, "/drivers/os/1/metadata", strings.NewReader(form2.Encode()))
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req2.SetPathValue("id", "1")
	req2 = req2.WithContext(context.WithValue(req2.Context(), ctxKey{}, requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: langRU}}))
	rec2 := httptest.NewRecorder()
	srvCommon.osDriverPackUpdateMetadata(rec2, req2)
	if rec2.Code != http.StatusSeeOther || !strings.Contains(rec2.Header().Get("Location"), "message=") {
		t.Fatalf("expected redirect with message when editing existing _common pack, got %d loc=%q", rec2.Code, rec2.Header().Get("Location"))
	}
	if !stCommon.pack.IsCommon || stCommon.pack.Title != "Common Updated" {
		t.Fatalf("expected existing _common pack to stay IsCommon=true with updated title, got %+v", stCommon.pack)
	}

	// 5. osDriverPackCreate rejects is_common=1 for an existing normal pack slug, allows for a new slug.
	createForm := url.Values{"slug": {"Dell_5440"}, "is_common": {"1"}}
	req3 := httptest.NewRequest(http.MethodPost, "/drivers/os/create", strings.NewReader(createForm.Encode()))
	req3.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req3 = req3.WithContext(context.WithValue(req3.Context(), ctxKey{}, requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: langRU}}))
	rec3 := httptest.NewRecorder()
	srv.osDriverPackCreate(rec3, req3)
	if rec3.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when calling create with is_common=1 on existing normal slug, got %d body=%s", rec3.Code, rec3.Body.String())
	}
	if st.pack.IsCommon {
		t.Fatal("existing normal pack must remain IsCommon=false after rejected create")
	}

	newForm := url.Values{"slug": {"Shared_All"}, "is_common": {"1"}}
	req4 := httptest.NewRequest(http.MethodPost, "/drivers/os/create", strings.NewReader(newForm.Encode()))
	req4.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req4 = req4.WithContext(context.WithValue(req4.Context(), ctxKey{}, requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: langRU}}))
	rec4 := httptest.NewRecorder()
	srv.osDriverPackCreate(rec4, req4)
	if rec4.Code != http.StatusOK || !st.pack.IsCommon {
		t.Fatalf("expected 200 and IsCommon=true for brand-new pack, got %d pack=%+v body=%s", rec4.Code, st.pack, rec4.Body.String())
	}
}

func TestOSDriverINFMoveUIAndScript(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}
	script := `
const fs = require('fs');
const vm = require('vm');
const assert = require('assert');

function makeEl(tag, id, extra) {
  const listeners = Object.create(null);
  const children = [];
  const classSet = new Set();
  const el = Object.assign({
    tagName: (tag || 'div').toUpperCase(),
    id: id || '',
    type: '',
    className: '',
    draggable: false,
    open: false,
    hidden: false,
    disabled: false,
    checked: false,
    indeterminate: false,
    value: '',
    textContent: '',
    _innerHTML: '',
    dataset: {},
    style: {},
    children,
    classList: {
      toggle(c, f) { if (f === undefined ? !classSet.has(c) : f) classSet.add(c); else classSet.delete(c); },
      add(c) { classSet.add(c); },
      remove(c) { classSet.delete(c); },
      contains(c) { return classSet.has(c); }
    },
    setAttribute() {},
    appendChild(child) { children.push(child); return child; },
    querySelectorAll() { return []; },
    showModal() { this.open = true; },
    close() { this.open = false; },
    addEventListener(type, fn) { (listeners[type] ||= []).push(fn); },
    dispatch(type, ev) { (listeners[type] || []).forEach(fn => fn(ev || { target: this, preventDefault() {}, stopPropagation() {} })); },
  }, extra || {});
  Object.defineProperty(el, 'innerHTML', {
    get() { return this._innerHTML; },
    set(v) { this._innerHTML = v; if (v === '') children.length = 0; }
  });
  return el;
}

function findAll(node, pred, out) {
  out = out || [];
  if (!node) return out;
  if (pred(node)) out.push(node);
  if (Array.isArray(node.children)) {
    for (const c of node.children) findAll(c, pred, out);
  }
  return out;
}

function collectText(node) {
  if (!node) return '';
  let out = node.textContent || '';
  if (Array.isArray(node.children)) {
    for (const c of node.children) out += ' ' + collectText(c);
  }
  return out;
}

const byId = Object.create(null);
function reg(id, extra) { const e = makeEl('div', id, extra); byId[id] = e; return e; }

reg('os-pack-contents-root', {
  dataset: {
    packId: '5', packSlug: 'qemu', canRename: '1', canDelete: '0', csrf: 'tok123',
    txtFiles: 'файлов', txtFolders: 'папок', txtNoInf: 'NO_INF',
    txtDropHere: '→ сюда', txtDragHint: 'перетащите за ⋮⋮ на папку слева',
    txtMoveBtn: 'Перенести', txtMoveTarget: 'Целевая папка',
    txtMoveInfMenu: 'Переместить…', txtMoveInfSubmit: 'Переместить',
    txtMovePreview: 'Путь после переноса:', txtEmptyShort: 'пустая',
    txtSelected: 'Выбрано:', txtClearSel: 'Снять выбор',
    txtMoved: 'Перенесено', txtMoveErr: 'Не удалось перенести драйверы'
  },
  querySelector() { return null; }
});
reg('os-contents-status');
reg('os-contents-split', { hidden: true });
const listEl = reg('os-contents-list');
const detailEl = reg('os-contents-detail');
reg('os-contents-inf-badge');
reg('os-contents-summary');
reg('os-contents-q');
const moveDlg = reg('os-driver-inf-move-dialog');
const moveForm = reg('os-driver-inf-move-form');
const moveSrcPath = reg('os-inf-move-src-path');
reg('os-inf-move-src-meta');
const moveTargetSel = reg('os-inf-move-target');
const movePreview = reg('os-inf-move-preview');
reg('os-inf-move-error', { hidden: true });
reg('os-inf-move-submit');

const initial = {
  slug: 'qemu', inf_count: 3, file_count: 9, size_bytes: 3072,
  entries: [
    {
      name: 'src', kind: 'dir', inf_count: 3, file_count: 9, size_bytes: 3072,
      infs: [
        { path: 'src/Balloon/balloon.inf', size_bytes: 512, delete_kind: 'dir', delete_target: 'src/Balloon' },
        { path: 'src/viostor/viostor.inf', size_bytes: 512, delete_kind: 'dir', delete_target: 'src/viostor' },
        { path: 'src/NDIS68/net1.inf', size_bytes: 512, delete_kind: 'file', delete_target: 'src/NDIS68/net1.inf' }
      ]
    },
    { name: 'dst', kind: 'dir', inf_count: 0, file_count: 0, size_bytes: 0, infs: [] }
  ]
};
const afterMove = {
  slug: 'qemu', inf_count: 3, file_count: 9, size_bytes: 3072,
  entries: [
    {
      name: 'src', kind: 'dir', inf_count: 1, file_count: 3, size_bytes: 1024,
      infs: [
        { path: 'src/NDIS68/net1.inf', size_bytes: 512, delete_kind: 'file', delete_target: 'src/NDIS68/net1.inf' }
      ]
    },
    {
      name: 'dst', kind: 'dir', inf_count: 2, file_count: 6, size_bytes: 2048,
      infs: [
        { path: 'dst/Balloon/balloon.inf', size_bytes: 512, delete_kind: 'dir', delete_target: 'dst/Balloon' },
        { path: 'dst/viostor/viostor.inf', size_bytes: 512, delete_kind: 'dir', delete_target: 'dst/viostor' }
      ]
    }
  ]
};

const fetches = [];
const sandbox = {
  document: {
    documentElement: { lang: 'ru' },
    getElementById: (id) => byId[id] || null,
    querySelector: () => null,
    querySelectorAll: () => [],
    createElement: (tag) => makeEl(tag),
    createTextNode: (t) => ({ textContent: t }),
    addEventListener() {},
  },
  window: { location: { href: '' }, addEventListener() {} },
  fetch: (url, opts) => {
    fetches.push({ url, opts });
    if (url.endsWith('/contents')) return Promise.resolve({ ok: true, json: () => Promise.resolve(initial) });
    if (url.endsWith('/infs/move')) return Promise.resolve({ ok: true, json: () => Promise.resolve({ ok: true, moved: ['src/Balloon -> dst/Balloon', 'src/viostor -> dst/viostor'], contents: afterMove }) });
    return Promise.reject(new Error('unexpected url: ' + url));
  },
  URLSearchParams,
  Event: function (t) { this.type = t; },
};

vm.runInNewContext(fs.readFileSync('os_drivers.js', 'utf8'), sandbox);

setImmediate(() => {
  // Operator gets drag handles + row sandwich menu with Move (NO delete items), and checkboxes hidden by default.
  assert.strictEqual(findAll(detailEl, n => n.className && n.className.includes('row-menu-danger')).length, 0, 'operator must not see delete menu items');
  const rowMenus = findAll(detailEl, n => n.className && n.className.includes('os-inf-menu-btn'));
  assert.strictEqual(rowMenus.length, 3, 'operator must see 3 row sandwich menus');
  const moveMenuItems = findAll(detailEl, n => n.className === 'row-menu-item' && n.textContent === 'Переместить…');
  assert.strictEqual(moveMenuItems.length, 3, 'expected 3 Move menu items');
  assert.strictEqual(moveMenuItems[0].disabled, false, 'Balloon Move item must be enabled');
  assert.strictEqual(moveMenuItems[2].disabled, true, 'shared NDIS68/net1.inf Move item must be disabled');

  // Test opening the Move dialog from the row sandwich menu and checking preview + target select.
  moveMenuItems[0].dispatch('click');
  assert.strictEqual(moveDlg.open, true, 'move dialog must open from row menu');
  assert.strictEqual(moveSrcPath.textContent, 'src/Balloon/balloon.inf');
  assert.strictEqual(moveTargetSel.value, 'dst');
  assert(collectText(movePreview).includes('Y:\\os-drivers\\qemu\\dst\\Balloon\\'), 'preview must show target path, got: ' + collectText(movePreview));
  moveDlg.close();

  assert.strictEqual(findAll(detailEl, n => n.tagName === 'INPUT' && n.type === 'checkbox').length, 0, 'checkboxes must be hidden by default');
  const handles = findAll(detailEl, n => n.className && n.className.includes('os-inf-drag-handle'));
  assert.strictEqual(handles.length, 3, 'expected 3 drag handles');
  assert(!handles[0].className.includes('is-disabled'), 'Balloon must be draggable');
  assert(handles[2].className.includes('is-disabled'), 'shared NDIS68/net1.inf must have disabled handle');

  // Enable multi-select mode explicitly via toggle button.
  findAll(detailEl, n => n.className && n.className.includes('os-inf-select-toggle'))[0].dispatch('click');

  // Check both movable rows and drag the first one onto dst folder.
  let cbs = findAll(detailEl, n => n.tagName === 'INPUT' && n.type === 'checkbox');
  cbs[1].checked = true; cbs[1].dispatch('change');
  cbs = findAll(detailEl, n => n.tagName === 'INPUT' && n.type === 'checkbox');
  cbs[2].checked = true; cbs[2].dispatch('change');

  const bulkBars = findAll(detailEl, n => n.className === 'os-inf-bulk-bar');
  assert.strictEqual(bulkBars.length, 1);
  assert(collectText(bulkBars[0]).includes('перетащите за ⋮⋮ на папку слева'));
  const moveBtns = findAll(bulkBars[0], n => n.className && n.className.includes('os-inf-move-btn'));
  assert.strictEqual(moveBtns.length, 1, 'expected bulk Move button');
  assert.strictEqual(moveBtns[0].disabled, false, 'bulk Move button must be enabled for 2 movable rows');
  assert(moveBtns[0].textContent.includes('Перенести (2)'));
  const moveSelects = findAll(bulkBars[0], n => n.className && n.className.includes('os-inf-move-select'));
  assert.strictEqual(moveSelects.length, 1, 'expected target folder select');
  assert.strictEqual(moveSelects[0].value, 'dst');

  const draggableRows = findAll(detailEl, n => n.tagName === 'TR' && n.draggable === true);
  assert.strictEqual(draggableRows.length, 2, 'expected 2 draggable rows');
  draggableRows[0].dispatch('dragstart', { dataTransfer: { effectAllowed: '', setData() {} } });

  const dstRows = findAll(listEl, n => n.className && n.className.includes('os-contents-row'));
  assert.strictEqual(dstRows.length, 2);
  dstRows[1].dispatch('dragover', { preventDefault() {}, dataTransfer: { dropEffect: '' } });
  assert(dstRows[1].classList.contains('is-drop-target'), 'target folder must highlight on dragover');
  dstRows[1].dispatch('drop', { preventDefault() {} });

  setImmediate(() => {
    const moveReq = fetches.find(f => f.url === '/drivers/os/5/infs/move');
    assert(moveReq, 'expected POST /drivers/os/5/infs/move');
    assert(moveReq.opts.body.includes('target_dir=dst'));
    assert(moveReq.opts.body.includes('Balloon%2Fballoon.inf'));
    assert(moveReq.opts.body.includes('viostor%2Fviostor.inf'));
    const txt = collectText(detailEl);
    assert(txt.includes('Перенесено (2) → dst/'), 'expected move success notice, got: ' + txt);
    assert(!txt.includes('balloon.inf'), 'moved balloon.inf must leave src');
    assert(txt.includes('net1.inf'), 'shared net1.inf must remain in src');
  });
});
`
	cmd := exec.Command(node, "-e", script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("node verification failed: %v\n%s", err, string(out))
	}
}

func TestOSDriverMetaFormSaveDirtyState(t *testing.T) {
	rec := httptest.NewRecorder()
	render(rec, "os_driver_pack", pageData{
		Info:         requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: langRU}, CSRF: "tok", Path: "/drivers/os/3"},
		OSDriverPack: OSDriverPack{ID: 3, Slug: "qemu", Title: "QEMU", Description: "", ModelPatterns: []string{"QEMU*"}, Enabled: true},
	})
	html := rec.Body.String()
	formStart := strings.Index(html, `id="os-pack-meta-form"`)
	if formStart < 0 {
		t.Fatal("missing #os-pack-meta-form")
	}
	formEndRel := strings.Index(html[formStart:], `</form>`)
	saveIdx := strings.Index(html, `id="os-pack-meta-save"`)
	if formEndRel < 0 || saveIdx < formStart || saveIdx > formStart+formEndRel {
		t.Fatalf("expected #os-pack-meta-save inside #os-pack-meta-form (start=%d save=%d end=%d)", formStart, saveIdx, formStart+formEndRel)
	}
	if !strings.Contains(html, `id="os-pack-meta-actions" class="os-pack-meta-actions" hidden`) {
		t.Fatal("expected #os-pack-meta-actions to start hidden")
	}
	if !strings.Contains(html, `id="os-pack-meta-save" class="btn btn-sm btn-primary" disabled>Сохранить</button>`) {
		t.Fatal("expected Save button to start disabled inside hidden actions bar")
	}
	if !strings.Contains(html, `id="os-pack-meta-reset"`) {
		t.Fatal("expected Cancel/Reset button inside #os-pack-meta-actions")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}
	script := `
const fs = require('fs');
const vm = require('vm');
const assert = require('assert');

function makeEl(id, extra) {
  const listeners = Object.create(null);
  const classes = new Set();
  return Object.assign({
    id, value: '', disabled: false, hidden: false,
    classList: {
      toggle(c, f) { if (f === undefined ? !classes.has(c) : f) classes.add(c); else classes.delete(c); },
      contains(c) { return classes.has(c); }
    },
    addEventListener(type, fn) { (listeners[type] ||= []).push(fn); },
    dispatch(type) { (listeners[type] || []).forEach(fn => fn({ target: this, preventDefault() {} })); },
  }, extra || {});
}

const byId = Object.create(null);
const reg = (id, extra) => (byId[id] = makeEl(id, extra));
const form = reg('os-pack-meta-form');
const actionsBar = reg('os-pack-meta-actions', { hidden: true });
const saveBtn = reg('os-pack-meta-save', { disabled: true });
const resetBtn = reg('os-pack-meta-reset');
const dirtyHint = reg('os-pack-meta-dirty', { hidden: true });
const titleEl = reg('os-driver-edit-title', { value: 'QEMU' });
const descEl = reg('os-driver-edit-desc', { value: '' });
const patEl = reg('os-driver-edit-patterns', { value: 'QEMU*' });
patEl.dispatchEvent = () => { form.dispatch('input'); };

vm.runInNewContext(fs.readFileSync('os_drivers.js', 'utf8'), {
  document: {
    documentElement: { lang: 'ru' },
    getElementById: (id) => byId[id] || null,
    querySelector: () => null,
    querySelectorAll: () => [],
    addEventListener() {},
  },
  window: { location: { href: '' }, addEventListener() {} },
  URLSearchParams,
  Event: function (t) { this.type = t; },
});

assert.strictEqual(saveBtn.disabled, true, 'must stay disabled initially');
assert.strictEqual(saveBtn.classList.contains('btn-primary'), false);
assert.strictEqual(dirtyHint.hidden, true);

// Editing title activates Save.
titleEl.value = 'QEMU / Proxmox';
form.dispatch('input');
assert.strictEqual(saveBtn.disabled, false, 'must enable after editing title');
assert.strictEqual(saveBtn.classList.contains('btn-primary'), true);
assert.strictEqual(dirtyHint.hidden, false);

// Reverting title disables Save again.
titleEl.value = 'QEMU';
form.dispatch('input');
assert.strictEqual(saveBtn.disabled, true, 'must disable when reverted');
assert.strictEqual(saveBtn.classList.contains('btn-primary'), false);
assert.strictEqual(dirtyHint.hidden, true);

// Editing model patterns activates Save, and Reset restores initial values.
patEl.value = 'QEMU*\nStandard PC*';
form.dispatch('input');
assert.strictEqual(saveBtn.disabled, false, 'must enable after editing patterns');
assert.strictEqual(actionsBar.hidden, false, 'actions bar must show when dirty');
assert.strictEqual(descEl.value, '');

resetBtn.dispatch('click');
assert.strictEqual(patEl.value, 'QEMU*', 'reset must restore patterns');
assert.strictEqual(saveBtn.disabled, true, 'reset must disable save');
assert.strictEqual(actionsBar.hidden, true, 'reset must hide actions bar');
`
	cmd := exec.Command(node, "-e", script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("node verification failed: %v\n%s", err, string(out))
	}
}

func TestOSDriverPackCreateFolderUIAndJS(t *testing.T) {
	// 1. Role visibility in template.
	pack := OSDriverPack{ID: 7, Slug: "qemu", Title: "QEMU", Enabled: true}
	for _, tc := range []struct {
		role string
		want bool
	}{
		{"admin", true},
		{"operator", true},
		{"observer", false},
	} {
		rec := httptest.NewRecorder()
		render(rec, "os_driver_pack", pageData{
			Info:         requestContext{User: User{ID: 1, Username: "u", Role: tc.role, Language: "ru"}, CSRF: "tok", Path: "/drivers/os/7"},
			OSDriverPack: pack,
		})
		body := rec.Body.String()
		if got := strings.Contains(body, `id="os-contents-new-folder"`); got != tc.want {
			t.Errorf("role=%s: #os-contents-new-folder present=%v, want %v", tc.role, got, tc.want)
		}
		if got := strings.Contains(body, `id="os-folder-create-dialog"`); got != tc.want {
			t.Errorf("role=%s: #os-folder-create-dialog present=%v, want %v", tc.role, got, tc.want)
		}
		if tc.want && !strings.Contains(body, `id="os-folder-create-submit" disabled>`) {
			t.Errorf("role=%s: #os-folder-create-submit should be disabled initially", tc.role)
		}
	}

	// 2. JS flow: create folder selects it, renders empty state + delete empty folder button, confirm bar shows counts/size.
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}
	script := `
const fs = require('fs');
const vm = require('vm');
const assert = require('assert');

function makeEl(tag, id, extra) {
  const listeners = Object.create(null);
  const children = [];
  const attrs = Object.create(null);
  const el = Object.assign({
    tagName: (tag || 'div').toUpperCase(),
    id: id || '',
    hidden: false,
    disabled: false,
    open: false,
    value: '',
    textContent: '',
    className: '',
    _innerHTML: '',
    dataset: {},
    style: {},
    children,
    classList: {
      _s: new Set(),
      add(...c) { c.forEach(x => this._s.add(x)); },
      remove(...c) { c.forEach(x => this._s.delete(x)); },
      toggle(c, f) { if (f === undefined) { this._s.has(c) ? this._s.delete(c) : this._s.add(c); } else if (f) this._s.add(c); else this._s.delete(c); },
      contains(c) { return this._s.has(c); }
    },
    setAttribute(k, v) { attrs[k] = String(v); },
    getAttribute(k) { return attrs[k]; },
    appendChild(c) { children.push(c); return c; },
    querySelector() { return null; },
    querySelectorAll() { return []; },
    addEventListener(type, fn) { (listeners[type] ||= []).push(fn); },
    dispatch(type, ev) { (listeners[type] || []).forEach(fn => fn(ev || { target: this, preventDefault() {} })); },
    showModal() { this.open = true; },
    close() { this.open = false; },
    focus() {},
  }, extra || {});
  Object.defineProperty(el, 'innerHTML', {
    get() { return this._innerHTML; },
    set(v) { this._innerHTML = v; if (v === '') children.length = 0; }
  });
  return el;
}

function findAll(node, pred, out = []) {
  if (!node) return out;
  if (pred(node)) out.push(node);
  if (Array.isArray(node.children)) node.children.forEach(c => findAll(c, pred, out));
  return out;
}

function collectText(node) {
  if (!node) return '';
  let s = node.textContent || '';
  if (Array.isArray(node.children)) node.children.forEach(c => s += ' ' + collectText(c));
  return s;
}

const byId = Object.create(null);
function reg(id, extra) { const e = makeEl('div', id, extra); byId[id] = e; return e; }

reg('os-pack-contents-root', {
  dataset: {
    packId: '7',
    packSlug: 'qemu',
    canDelete: '1',
    canRename: '1',
    canToggle: '1',
    canExport: '1',
    csrf: 'tok',
    txtFiles: 'файлов',
    txtEmptyBadge: 'Пустая',
    txtEmptyFolder: 'пустая папка',
    txtEmptyFolderHint: 'Папка пуста — перетащите сюда драйверы из другой папки или загрузите файлы.',
    txtDeleteEmptyFolder: 'Удалить пустую папку',
    txtConfirmDel: 'Удалить с диска',
    txtConfirmBtn: 'Подтвердить удаление',
  }
});
reg('os-contents-status');
reg('os-contents-split', { hidden: true });
const listEl = reg('os-contents-list');
const detailEl = reg('os-contents-detail');
reg('os-contents-inf-badge');
reg('os-contents-summary');
reg('os-contents-q');
const newBtn = reg('os-contents-new-folder');
const dlg = reg('os-folder-create-dialog');
const form = reg('os-folder-create-form', { dataset: { packId: '7', csrf: 'tok', txtSubmit: 'Создать папку', txtSaving: 'Создание...' } });
const input = reg('os-folder-create-input');
const preview = reg('os-folder-create-preview');
reg('os-folder-create-error', { hidden: true });
const createSubmit = reg('os-folder-create-submit', { disabled: true });

let createdReq = null;
const fetchMock = (url, opts) => {
  if (String(url).endsWith('/items/create-folder')) {
    createdReq = { url, body: opts && opts.body };
    return Promise.resolve({
      ok: true,
      json: () => Promise.resolve({
        ok: true,
        folder: 'storage-extra',
        contents: {
          slug: 'qemu', inf_count: 1, file_count: 2, size_bytes: 1024,
          entries: [
            { name: 'virtio', kind: 'dir', inf_count: 1, file_count: 2, size_bytes: 1024, infs: [{ path: 'virtio/v.inf', size_bytes: 512 }] },
            { name: 'storage-extra', kind: 'dir', inf_count: 0, file_count: 0, size_bytes: 0, infs: [] }
          ]
        }
      })
    });
  }
  return Promise.resolve({
    ok: true,
    json: () => Promise.resolve({
      slug: 'qemu', inf_count: 1, file_count: 2, size_bytes: 1024,
      entries: [{ name: 'virtio', kind: 'dir', inf_count: 1, file_count: 2, size_bytes: 1024, infs: [{ path: 'virtio/v.inf', size_bytes: 512 }] }]
    })
  });
};

vm.runInNewContext(fs.readFileSync('os_drivers.js', 'utf8'), {
  console, setTimeout, clearTimeout, URLSearchParams, encodeURIComponent, Promise, Date, Math, String, Number, Object, Array, RegExp,
  fetch: fetchMock,
  document: {
    documentElement: { lang: 'ru' },
    getElementById: (id) => byId[id] || null,
    createElement: (tag) => makeEl(tag),
    createTextNode: (t) => ({ textContent: String(t), children: [] }),
    querySelector: () => null,
    querySelectorAll: () => [],
    addEventListener() {},
  },
  window: { location: { href: '' }, addEventListener() {} },
});

setImmediate(() => {
  newBtn.dispatch('click');
  assert.strictEqual(dlg.open, true, 'create folder dialog should open');
  assert.strictEqual(createSubmit.disabled, true, 'create submit must be disabled when input is empty');
  input.value = '   ';
  input.dispatch('input');
  assert.strictEqual(createSubmit.disabled, true, 'create submit must stay disabled for whitespace-only input');
  input.value = 'storage-extra';
  input.dispatch('input');
  assert.strictEqual(createSubmit.disabled, false, 'create submit must enable after entering name');
  assert.ok(collectText(preview).includes('storage-extra'), 'preview should show folder name');
  form.dispatch('submit', { preventDefault() {} });

  setImmediate(() => {
    assert.ok(createdReq && createdReq.url === '/drivers/os/7/items/create-folder', 'must call create-folder endpoint');
    assert.ok(String(createdReq.body).includes('name=storage-extra'), 'body must include folder name');
    assert.strictEqual(dlg.open, false, 'dialog should close on success');
    assert.ok(collectText(listEl).includes('пустая папка'), 'empty folder label should render in left list');
    const delEmpty = findAll(detailEl, n => n.tagName === 'BUTTON' && n.textContent === 'Удалить пустую папку');
    assert.strictEqual(delEmpty.length, 1, 'empty folder view should render delete button for admin');
    delEmpty[0].dispatch('click');
    const confirmText = collectText(detailEl);
    assert.ok(confirmText.includes('storage-extra/') && confirmText.includes('0 INF · 0 файлов'), 'confirm bar should include INF/file count: ' + confirmText);
    process.exit(0);
  });
});
`
	cmd := exec.Command(node, "-e", script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("node verification failed: %v\n%s", err, string(out))
	}
}

func TestOSDriverDupChipJumpsAndHighlightsTargetRow(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}
	script := `
const fs = require('fs');
const vm = require('vm');
const assert = require('assert');

function makeEl(tag, id, extra) {
  const listeners = Object.create(null);
  const children = [];
  const attrs = Object.create(null);
  const el = Object.assign({
    tagName: (tag || 'div').toUpperCase(),
    id: id || '',
    hidden: false,
    disabled: false,
    value: '',
    textContent: '',
    className: '',
    _innerHTML: '',
    dataset: {},
    style: {},
    children,
    classList: {
      _s: new Set(),
      add(...c) { c.forEach(x => this._s.add(x)); },
      remove(...c) { c.forEach(x => this._s.delete(x)); },
      toggle(c, f) { if (f === undefined) { this._s.has(c) ? this._s.delete(c) : this._s.add(c); } else if (f) this._s.add(c); else this._s.delete(c); },
      contains(c) { return this._s.has(c); }
    },
    setAttribute(k, v) { attrs[k] = String(v); },
    getAttribute(k) { return attrs[k]; },
    appendChild(c) { children.push(c); return c; },
    querySelector() { return null; },
    querySelectorAll() { return []; },
    addEventListener(type, fn) { (listeners[type] ||= []).push(fn); },
    dispatch(type, ev) { (listeners[type] || []).forEach(fn => fn(ev || { target: this, preventDefault() {} })); },
    scrollIntoView(opts) { this._scrolled = opts; },
  }, extra || {});
  Object.defineProperty(el, 'innerHTML', {
    get() { return this._innerHTML; },
    set(v) { this._innerHTML = v; if (v === '') children.length = 0; }
  });
  return el;
}

function findAll(node, pred, out = []) {
  if (!node) return out;
  if (pred(node)) out.push(node);
  if (Array.isArray(node.children)) node.children.forEach(c => findAll(c, pred, out));
  return out;
}

const byId = Object.create(null);
function reg(id, extra) { const e = makeEl('div', id, extra); byId[id] = e; return e; }

const cmp = makeEl('button');
const badge = reg('os-contents-dup-badge');
reg('os-pack-contents-root', { querySelector: sel => sel === '[data-driver-compare-open]' ? cmp : null, dataset: { packId: '1', packSlug: 'qemu-vm', txtFiles: 'файлов' } });
reg('os-contents-status');
reg('os-contents-split', { hidden: true });
reg('os-contents-list');
const detailEl = reg('os-contents-detail');
reg('os-contents-inf-badge');
reg('os-contents-summary');
reg('os-contents-q');

const contents = JSON.parse(process.argv[1]);
const expected = process.argv[2];
const fetchMock = () => Promise.resolve({ ok: true, json: () => Promise.resolve(contents) });

vm.runInNewContext(fs.readFileSync('os_drivers.js', 'utf8'), {
  console, setTimeout, clearTimeout, URLSearchParams, encodeURIComponent, Promise, Date, Math, String, Number, Object, Array, RegExp,
  fetch: fetchMock,
  document: {
    documentElement: { lang: 'ru' },
    getElementById: (id) => byId[id] || null,
    createElement: (tag) => makeEl(tag),
    createTextNode: (t) => ({ textContent: String(t), children: [] }),
    querySelector: () => null,
    querySelectorAll: () => [],
    addEventListener() {},
  },
  window: { location: { href: '' }, addEventListener() {}, matchMedia: () => ({ matches: false }) },
});

setImmediate(() => {
  const dupBtns = findAll(detailEl, n => n.className === 'os-inf-dup-chip');
  assert.strictEqual(badge.hidden, !expected, 'wrong badge visibility');
  if (expected) assert.strictEqual(badge.textContent, '1');
  if (!expected) {
    assert.strictEqual(dupBtns.length, 0, 'unrelated INF must not get a chip');
    process.exit(0);
  }
  assert.ok(dupBtns[0] && dupBtns[0].textContent.startsWith(expected), 'wrong chip: ' + (dupBtns[0] || {}).textContent);
  assert.strictEqual(dupBtns.length, 1, 'should render dup chip in source folder');
  dupBtns[0].dispatch('click');

  const rows = findAll(detailEl, n => n.tagName === 'TR' && n.getAttribute && n.getAttribute('data-inf-path'));
  assert.strictEqual(rows.length, 2, 'target folder should render 2 INF rows');
  const otherRow = rows.find(r => r.getAttribute('data-inf-path').includes('other.inf'));
  const targetRow = rows.find(r => r.getAttribute('data-inf-path').includes('balloon.inf'));
  assert.ok(!String(otherRow.className).includes('is-config-highlighted'), 'unrelated row must not be highlighted');
  assert.ok(String(targetRow.className).includes('is-config-highlighted'), 'matching duplicate row must be highlighted');
  assert.ok(targetRow._scrolled && targetRow._scrolled.behavior === 'smooth' && targetRow._scrolled.block === 'center', 'matching row must scroll into view');
  process.exit(0);
});
`
	source := agent.OSDriverINFFile{Path: "a/balloon.inf", SHA256: "abc", Class: "Display", Provider: "Intel", DriverVersion: "1.0", HardwareIDs: []string{"PCI-A"}}
	unrelated := source
	unrelated.Path, unrelated.SHA256, unrelated.Class, unrelated.DriverVersion = "b/other.inf", "def", "Extension", "2.0"
	for _, tc := range []struct{ name, sha, version, chip string }{
		{"exact", "abc", "1.0", "дубликат"},
		{"other version", "ghi", "2.0", "версия"},
		{"same version and unrelated extension", "ghi", "1.0", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := source
			target.Path, target.SHA256, target.DriverVersion = "b/balloon.inf", tc.sha, tc.version
			contents := agent.OSDriverPackContents{Slug: "qemu-vm", INFCount: 3, Entries: []agent.OSDriverPackEntry{
				{Name: "a", Kind: "dir", INFCount: 1, INFs: []agent.OSDriverINFFile{source}},
				{Name: "b", Kind: "dir", INFCount: 2, INFs: []agent.OSDriverINFFile{unrelated, target}},
			}}
			payload, err := json.Marshal(decorateOSDriverContents(OSDriverPack{}, contents))
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(node, "-e", script, string(payload), tc.chip)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("node verification failed: %v\n%s", err, string(out))
			}
		})
	}
}

func TestOSDriverPackUploadIntoFolderAndRawFilesUIAndJS(t *testing.T) {
	// 1. Verify HTML template exposes parent select, raw files radio/input, and data attributes.
	pack := OSDriverPack{ID: 7, Slug: "latitude-5440", Title: "Latitude 5440", Enabled: true, INFCount: 1, FileCount: 2, SizeBytes: 1024}
	for _, tc := range []struct {
		role string
		want bool
	}{
		{role: "admin", want: true},
		{role: "operator", want: true},
		{role: "observer", want: false},
	} {
		rec := httptest.NewRecorder()
		render(rec, "os_driver_pack", pageData{
			Info:         requestContext{User: User{ID: 1, Username: "u", Role: tc.role, Language: "ru"}, CSRF: "tok", Path: "/drivers/os/7"},
			OSDriverPack: pack,
		})
		body := rec.Body.String()
		for _, marker := range []string{
			`id="os-add-parent"`,
			`id="os-add-kind-files"`,
			`id="os-add-raw-files"`,
			`id="os-add-preview"`,
		} {
			if got := strings.Contains(body, marker); got != tc.want {
				t.Errorf("role=%s: marker %s present=%v, want %v", tc.role, marker, got, tc.want)
			}
		}
		for _, attr := range []string{`data-txt-upload-drivers=`, `data-txt-add-drivers=`} {
			if !strings.Contains(body, attr) {
				t.Errorf("role=%s: expected %s on #os-pack-contents-root", tc.role, attr)
			}
		}
	}

	// 2. Verify JS behavior in Node: empty folder button opens dialog pre-targeted to folder in raw files mode,
	//    direct upload omits subdir and sends field="files", and stays on target folder after upload.
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}
	script := `
const fs = require('fs');
const vm = require('vm');
const assert = require('assert');

function makeEl(tag, id, extra) {
  const listeners = Object.create(null);
  const children = [];
  const attrs = Object.create(null);
  const el = Object.assign({
    tagName: (tag || 'div').toUpperCase(),
    id: id || '',
    hidden: false,
    disabled: false,
    checked: false,
    open: false,
    value: '',
    textContent: '',
    className: '',
    placeholder: '',
    files: [],
    _innerHTML: '',
    dataset: {},
    style: {},
    children,
    classList: {
      _s: new Set(),
      add(...c) { c.forEach(x => this._s.add(x)); },
      remove(...c) { c.forEach(x => this._s.delete(x)); },
      toggle(c, f) { if (f === undefined) { this._s.has(c) ? this._s.delete(c) : this._s.add(c); } else if (f) this._s.add(c); else this._s.delete(c); },
      contains(c) { return this._s.has(c); }
    },
    setAttribute(k, v) { attrs[k] = String(v); },
    getAttribute(k) { return attrs[k]; },
    appendChild(c) { children.push(c); return c; },
    querySelector() { return null; },
    querySelectorAll() { return []; },
    addEventListener(type, fn) { (listeners[type] ||= []).push(fn); },
    dispatch(type, ev) { (listeners[type] || []).forEach(fn => fn(ev || { target: this, preventDefault() {} })); },
    showModal() { this.open = true; },
    close() { this.open = false; },
  }, extra || {});
  Object.defineProperty(el, 'innerHTML', {
    get() { return this._innerHTML; },
    set(v) { this._innerHTML = v; if (v === '') children.length = 0; }
  });
  return el;
}

function findAll(node, pred, out = []) {
  if (!node) return out;
  if (pred(node)) out.push(node);
  if (Array.isArray(node.children)) node.children.forEach(c => findAll(c, pred, out));
  return out;
}

const byId = Object.create(null);
function reg(id, extra) { const e = makeEl('div', id, extra); byId[id] = e; return e; }

reg('os-pack-contents-root', {
  dataset: {
    packId: '7', packSlug: 'latitude-5440', canRename: '1', canDelete: '1', canExport: '1', csrf: 'tok',
    txtUploadDrivers: 'Загрузить драйверы', txtAddDrivers: 'Добавить драйверы…', txtEmptyFolder: 'пустая папка',
    txtDeleteEmptyFolder: 'Удалить пустую папку', txtFiles: 'файлов'
  }
});
reg('os-contents-status');
reg('os-contents-split', { hidden: true });
reg('os-contents-list');
const detailEl = reg('os-contents-detail');
reg('os-contents-inf-badge');
reg('os-contents-summary');
reg('os-contents-q');

const addDialog = reg('os-driver-add-dialog');
const addForm = reg('os-driver-add-form', {
  dataset: {
    packId: '7', packSlug: 'latitude-5440', csrf: 'tok',
    txtRootTarget: 'Корень пакета', txtSubmitPack: 'Загрузить в пакет', txtSubmitFolder: 'Загрузить в папку',
    txtSubdirPhDirect: 'необязательно', txtFilesDirectNote: 'direct', txtMoreFiles: 'ещё',
    maxBytes: String(4 * 1024 * 1024 * 1024)
  }
});
const addParent = reg('os-add-parent');
const addZipRadio = reg('os-add-kind-zip', { checked: true });
const addFolderRadio = reg('os-add-kind-folder', { checked: false });
const addFilesRadio = reg('os-add-kind-files', { checked: false });
reg('os-add-zip-wrap');
reg('os-add-folder-wrap', { hidden: true });
reg('os-add-files-wrap', { hidden: true });
reg('os-add-zip-file');
reg('os-add-folder-files');
const addRawFiles = reg('os-add-raw-files');
const addZipPreview = reg('os-add-zip-preview', { hidden: true });
reg('os-add-subdir-wrap');
const addSubdir = reg('os-add-subdir');
const addSubdirOpt = reg('os-add-subdir-opt', { hidden: true });
reg('os-add-subdir-hint');
const addPreview = reg('os-add-preview', { hidden: true });
reg('os-add-progress', { hidden: true });
reg('os-add-bar');
reg('os-add-status');
reg('os-add-error', { hidden: true });
const addSubmit = reg('os-add-submit', { disabled: true });
const openAddBtn = reg('os-pack-open-add');

class FakeFormData {
  constructor() { this.entries = []; }
  append(k, v, name) { this.entries.push([k, v, name]); }
}
const sentXHRs = [];
class FakeXHR {
  constructor() { this.upload = {}; this.headers = {}; }
  open(method, url) { this.method = method; this.url = url; }
  setRequestHeader(k, v) { this.headers[k] = v; }
  send(fd) {
    sentXHRs.push({ url: this.url, headers: this.headers, fd });
    this.status = 200;
    this.responseText = JSON.stringify({
      ok: true,
      contents: {
        slug: 'latitude-5440', inf_count: 1, file_count: 2, size_bytes: 512,
        entries: [
          { name: 'storage-extra', kind: 'dir', inf_count: 1, file_count: 2, size_bytes: 512, infs: [{ path: 'storage-extra/iaStorVD.inf', size_bytes: 256 }] }
        ]
      }
    });
    if (this.onload) this.onload();
  }
}

const fetchMock = () => Promise.resolve({
  ok: true,
  json: () => Promise.resolve({
    slug: 'latitude-5440', inf_count: 0, file_count: 0, size_bytes: 0,
    entries: [{ name: 'storage-extra', kind: 'dir', inf_count: 0, file_count: 0, size_bytes: 0, infs: [] }]
  })
});

vm.runInNewContext(fs.readFileSync('os_drivers.js', 'utf8'), {
  console, setTimeout, clearTimeout, URLSearchParams, encodeURIComponent, Promise, Date, Math, String, Number, Object, Array, RegExp,
  FormData: FakeFormData,
  XMLHttpRequest: FakeXHR,
  fetch: fetchMock,
  document: {
    documentElement: { lang: 'ru' },
    getElementById: (id) => byId[id] || null,
    createElement: (tag) => makeEl(tag),
    createTextNode: (t) => ({ textContent: String(t), children: [] }),
    querySelector: () => null,
    querySelectorAll: () => [],
    addEventListener() {},
  },
  window: { location: { href: '' }, addEventListener() {} },
});

setImmediate(() => {
  // Empty folder must render Upload drivers button and ☰ menu item "Добавить драйверы…".
  const upBtns = findAll(detailEl, n => n.tagName === 'BUTTON' && n.textContent === 'Загрузить драйверы');
  assert.strictEqual(upBtns.length, 1, 'empty folder must show Upload drivers button');
  const menuItems = findAll(detailEl, n => n.tagName === 'BUTTON' && n.textContent === 'Добавить драйверы…');
  assert.strictEqual(menuItems.length, 1, 'folder menu must include Add drivers… item');

  // Click empty folder upload button -> dialog opens pre-selected to storage-extra in raw files mode.
  upBtns[0].dispatch('click');
  assert.strictEqual(addDialog.open, true, 'add dialog must open');
  assert.strictEqual(addParent.value, 'storage-extra', 'parent select must preselect storage-extra');
  assert.strictEqual(addFilesRadio.checked, true, 'opening from folder must default to raw files mode');
  assert.strictEqual(addSubdirOpt.hidden, false, 'optional label must be visible for raw files inside folder');
  assert.strictEqual(addSubmit.textContent, 'Загрузить в папку', 'submit label must say upload to folder');

  // Select 2 loose raw files (without ZIP).
  addRawFiles.files = [
    { name: 'iaStorVD.inf', size: 128 },
    { name: 'iaStorVD.sys', size: 256 },
  ];
  addRawFiles.dispatch('change');
  assert.strictEqual(addSubdir.value, '', 'subdir must remain blank by default for raw files into folder');
  assert.strictEqual(addSubmit.disabled, false, 'submit must enable for selected raw files');
  assert.strictEqual(addZipPreview.hidden, false, 'file chips preview must be visible');
  assert.strictEqual(addPreview.hidden, false, 'path preview must be visible');

  addForm.dispatch('submit', { preventDefault() {} });
  setImmediate(() => {
    assert.strictEqual(sentXHRs.length, 1, 'should send 1 upload request');
    assert.strictEqual(sentXHRs[0].url, '/drivers/os/7/items/add?parent=storage-extra', 'direct upload URL must pass parent and omit subdir');
    assert.deepStrictEqual(sentXHRs[0].fd.entries.map(e => [e[0], e[2]]), [['files', 'iaStorVD.inf'], ['files', 'iaStorVD.sys']], 'must send raw files under field "files"');
    assert.strictEqual(addDialog.open, false, 'dialog must close after upload');

    // Opening from header resets back to pack root and ZIP mode.
    openAddBtn.dispatch('click');
    assert.strictEqual(addParent.value, '', 'header button must default to pack root');
    assert.strictEqual(addZipRadio.checked, true, 'header button must default to ZIP mode');
    process.exit(0);
  });
});
`
	cmd := exec.Command(node, "-e", script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("node verification failed: %v\n%s", err, string(out))
	}
}

type emptyToggleTestStore struct {
	*uploadTestStore
	packs []OSDriverPack
}

func (s *emptyToggleTestStore) ListOSDriverPacks(context.Context) ([]OSDriverPack, error) {
	if len(s.packs) > 0 {
		return s.packs, nil
	}
	return []OSDriverPack{s.pack}, nil
}

func (s *emptyToggleTestStore) OSDriverPack(_ context.Context, id int64) (OSDriverPack, error) {
	for _, p := range s.packs {
		if p.ID == id {
			return p, nil
		}
	}
	return s.pack, nil
}

func (s *emptyToggleTestStore) SetOSDriverPackEnabled(_ context.Context, id int64, enabled bool) (OSDriverPack, error) {
	for i := range s.packs {
		if s.packs[i].ID == id {
			s.packs[i].Enabled = enabled
			return s.packs[i], nil
		}
	}
	s.pack.Enabled = enabled
	return s.pack, nil
}

func (s *emptyToggleTestStore) SetOSDriverPacksEnabled(_ context.Context, ids []int64, enabled bool) (int, error) {
	count := 0
	for _, id := range ids {
		for i := range s.packs {
			if s.packs[i].ID == id {
				s.packs[i].Enabled = enabled
				count++
			}
		}
	}
	return count, nil
}

func (s *emptyToggleTestStore) SetOSDriverPackDisabledEntries(_ context.Context, id int64, entries []string) (OSDriverPack, error) {
	for i := range s.packs {
		if s.packs[i].ID == id {
			s.packs[i].DisabledEntries = append([]string(nil), entries...)
			return s.packs[i], nil
		}
	}
	s.pack.DisabledEntries = append([]string(nil), entries...)
	return s.pack, nil
}

type emptyInspectTestAgent struct {
	*uploadTestAgent
	contents agent.OSDriverPackContents
}

func (a *emptyInspectTestAgent) InspectOSDriverPack(context.Context, string) (agent.OSDriverPackContents, error) {
	return a.contents, nil
}

func TestOSDriverEmptyPackAndFolderDisabledByDefaultAndLocked(t *testing.T) {
	// 1. decorateOSDriverContents marks empty pack disabled and empty subfolder disabled without counting it active.
	decorated := decorateOSDriverContents(
		OSDriverPack{ID: 1, Slug: "_common", Enabled: true, INFCount: 0},
		agent.OSDriverPackContents{
			Slug:     "_common",
			INFCount: 2,
			Entries: []agent.OSDriverPackEntry{
				{Name: "empty-dir", Kind: "dir", INFCount: 0, FileCount: 0},
				{Name: "readme-only", Kind: "dir", INFCount: 0, FileCount: 1},
				{Name: "net", Kind: "dir", INFCount: 2, FileCount: 4},
			},
		},
	)
	if decorated.PackEnabled {
		t.Fatal("expected PackEnabled=false when pack INFCount == 0")
	}
	if decorated.TotalDirs != 3 || decorated.ActiveDirs != 1 {
		t.Fatalf("expected TotalDirs=3 ActiveDirs=1, got total=%d active=%d", decorated.TotalDirs, decorated.ActiveDirs)
	}
	if !decorated.Entries[0].Disabled || !decorated.Entries[1].Disabled || decorated.Entries[2].Disabled {
		t.Fatalf("expected empty dirs disabled and non-empty dir enabled: %+v", decorated.Entries)
	}

	// 2. HTTP: cannot enable an empty pack (409 JSON + form redirect error).
	st := &emptyToggleTestStore{
		uploadTestStore: &uploadTestStore{},
		packs: []OSDriverPack{
			{ID: 1, Slug: "_common", Title: "Common", IsCommon: true, Enabled: false, INFCount: 0},
			{ID: 2, Slug: "dell", Title: "Dell", Enabled: false, INFCount: 3},
		},
	}
	ag := &emptyInspectTestAgent{
		uploadTestAgent: &uploadTestAgent{},
		contents: agent.OSDriverPackContents{
			Slug: "dell",
			Entries: []agent.OSDriverPackEntry{
				{Name: "empty-sub", Kind: "dir", INFCount: 0},
				{Name: "net", Kind: "dir", INFCount: 3},
			},
		},
	}
	srv := &Server{Store: st, OSDrivers: ag}

	req := httptest.NewRequest(http.MethodPost, "/drivers/os/1/toggle", strings.NewReader("enabled=1"))
	req.SetPathValue("id", "1")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req = req.WithContext(context.WithValue(req.Context(), ctxKey{}, requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: langRU}}))
	rec := httptest.NewRecorder()
	srv.osDriverPackToggle(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 enabling empty pack, got %d: %s", rec.Code, rec.Body.String())
	}
	if st.packs[0].Enabled {
		t.Fatal("empty pack must stay disabled")
	}

	// 3. HTTP: toggle-batch refuses all-empty and skips empty when mixed.
	reqBatchEmpty := httptest.NewRequest(http.MethodPost, "/drivers/os/toggle-batch", strings.NewReader("enabled=1&item=1"))
	reqBatchEmpty.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqBatchEmpty = reqBatchEmpty.WithContext(context.WithValue(reqBatchEmpty.Context(), ctxKey{}, requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: langRU}}))
	recBatchEmpty := httptest.NewRecorder()
	srv.osDriversToggleBatch(recBatchEmpty, reqBatchEmpty)
	if recBatchEmpty.Code != http.StatusSeeOther || !strings.Contains(recBatchEmpty.Header().Get("Location"), "error=") {
		t.Fatalf("expected redirect with error for all-empty batch enable, got %d loc=%q", recBatchEmpty.Code, recBatchEmpty.Header().Get("Location"))
	}

	reqBatchMixed := httptest.NewRequest(http.MethodPost, "/drivers/os/toggle-batch", strings.NewReader("enabled=1&item=1&item=2"))
	reqBatchMixed.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqBatchMixed = reqBatchMixed.WithContext(context.WithValue(reqBatchMixed.Context(), ctxKey{}, requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: langRU}}))
	recBatchMixed := httptest.NewRecorder()
	srv.osDriversToggleBatch(recBatchMixed, reqBatchMixed)
	if st.packs[0].Enabled || !st.packs[1].Enabled {
		t.Fatalf("expected only non-empty pack enabled in mixed batch, got _common=%v dell=%v", st.packs[0].Enabled, st.packs[1].Enabled)
	}

	// 4. HTTP: cannot enable an empty subfolder inside a non-empty pack.
	reqItem := httptest.NewRequest(http.MethodPost, "/drivers/os/2/items/toggle", strings.NewReader("name=empty-sub&enabled=1"))
	reqItem.SetPathValue("id", "2")
	reqItem.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqItem = reqItem.WithContext(context.WithValue(reqItem.Context(), ctxKey{}, requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: langRU}}))
	recItem := httptest.NewRecorder()
	srv.osDriverPackToggleItem(recItem, reqItem)
	if recItem.Code != http.StatusConflict {
		t.Fatalf("expected 409 enabling empty subfolder, got %d: %s", recItem.Code, recItem.Body.String())
	}

	// 5. Templates: empty _common renders disabled row and disabled enable menu button; pack page disables switch & hides reenable btn.
	recList := httptest.NewRecorder()
	render(recList, "drivers", pageData{
		Info:          requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: langRU}, CSRF: "tok", Path: "/drivers"},
		ActiveTab:     "os",
		OSDriverPacks: []OSDriverPack{{ID: 1, Slug: "_common", Title: "Common", IsCommon: true, Enabled: true, INFCount: 0}},
	})
	listHTML := recList.Body.String()
	if !strings.Contains(listHTML, `is-disabled-row`) || !strings.Contains(listHTML, `disabled title="Сначала добавьте драйверы (.inf)"`) {
		t.Fatalf("expected empty pack rendered disabled with locked enable button in drivers.html")
	}

	recPack := httptest.NewRecorder()
	render(recPack, "os_driver_pack", pageData{
		Info:         requestContext{User: User{ID: 1, Username: "admin", Role: "admin", Language: langRU}, CSRF: "tok", Path: "/drivers/os/1"},
		OSDriverPack: OSDriverPack{ID: 1, Slug: "_common", Title: "Common", IsCommon: true, Enabled: true, INFCount: 0},
	})
	packHTML := recPack.Body.String()
	if !strings.Contains(packHTML, `id="os-pack-toggle-input" disabled`) || !strings.Contains(packHTML, `id="os-pack-reenable-btn" hidden`) {
		t.Fatalf("expected empty pack page to disable header switch and hide reenable button")
	}
	if !strings.Contains(packHTML, `id="os-pack-menu-toggle"`) || !strings.Contains(packHTML, `data-txt-enable="Включить пакет"`) {
		t.Fatalf("expected header sandwich menu toggle button on pack page")
	}
	if !strings.Contains(packHTML, `Пакет пуст и отключён до добавления драйверов (.inf).`) {
		t.Fatalf("expected empty pack banner copy on pack detail page")
	}

	// 6. JS: empty subfolder renders disabled OFF switch and "Отключена" chip.
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}
	script := `
const fs = require('fs');
const vm = require('vm');
const assert = require('assert');
function makeEl(tag, id, extra) {
  const listeners = Object.create(null);
  const children = [];
  const attrs = Object.create(null);
  const el = Object.assign({
    tagName: (tag || 'div').toUpperCase(), id: id || '', hidden: false, disabled: false, checked: false,
    value: '', textContent: '', className: '', title: '', _innerHTML: '', dataset: {}, style: {}, children,
    classList: {
      _s: new Set(),
      add(...c) { c.forEach(x => this._s.add(x)); },
      remove(...c) { c.forEach(x => this._s.delete(x)); },
      toggle(c, f) { if (f === undefined) { this._s.has(c) ? this._s.delete(c) : this._s.add(c); } else if (f) this._s.add(c); else this._s.delete(c); },
      contains(c) { return this._s.has(c); }
    },
    setAttribute(k, v) { attrs[k] = String(v); },
    getAttribute(k) { return attrs[k]; },
    appendChild(c) { children.push(c); return c; },
    querySelector() { return null; }, querySelectorAll() { return []; },
    addEventListener(type, fn) { (listeners[type] ||= []).push(fn); },
    dispatch(type, ev) { (listeners[type] || []).forEach(fn => fn(ev || { target: this, preventDefault() {} })); },
  }, extra || {});
  Object.defineProperty(el, 'innerHTML', { get() { return this._innerHTML; }, set(v) { this._innerHTML = v; if (v === '') children.length = 0; } });
  return el;
}
function findAll(node, pred, out = []) {
  if (!node) return out;
  if (pred(node)) out.push(node);
  if (Array.isArray(node.children)) node.children.forEach(c => findAll(c, pred, out));
  return out;
}
const byId = Object.create(null);
function reg(id, extra) { const e = makeEl('div', id, extra); byId[id] = e; return e; }
reg('os-pack-contents-root', { dataset: { packId: '1', packSlug: '_common', canToggle: '1', canRename: '1', canDelete: '1', txtDirDisabled: 'Отключена', txtDirEnabled: 'Включена', txtEnableFolder: 'Включить папку', txtDisableFolder: 'Отключить папку', txtNeedInf: 'Сначала добавьте драйверы (.inf)' } });
const packSwitch = reg('os-pack-toggle-input', { disabled: false, checked: true });
reg('os-pack-toggle-wrap', { dataset: { txtOn: 'Пакет включён', txtOff: 'Пакет отключён', txtEmptyTip: 'Сначала добавьте драйверы (.inf)' } });
reg('os-pack-toggle-label');
const offChip = reg('os-pack-disabled-chip', { hidden: true });
const offBanner = reg('os-pack-disabled-banner', { hidden: true, dataset: { txtEmpty: 'empty', txtOff: 'off' } });
const offBannerTxt = reg('os-pack-disabled-banner-text');
const reenableBtn = reg('os-pack-reenable-btn', { hidden: false });
const menuToggleBtn = reg('os-pack-menu-toggle', { disabled: false, dataset: { txtEnable: 'Включить пакет', txtDisable: 'Отключить пакет', txtEmptyTip: 'Сначала добавьте драйверы (.inf)' } });
reg('os-contents-status'); reg('os-contents-split', { hidden: true });
const listEl = reg('os-contents-list');
const detailEl = reg('os-contents-detail');
reg('os-contents-inf-badge'); reg('os-contents-summary'); reg('os-contents-q');

const fetchMock = () => Promise.resolve({
  ok: true,
  json: () => Promise.resolve({
    slug: '_common', pack_enabled: true, inf_count: 0, file_count: 0, size_bytes: 0,
    entries: [{ name: 'storage-extra', kind: 'dir', inf_count: 0, file_count: 0, size_bytes: 0, disabled: false, infs: [] }]
  })
});
vm.runInNewContext(fs.readFileSync('os_drivers.js', 'utf8'), {
  console, setTimeout, clearTimeout, URLSearchParams, encodeURIComponent, Promise, Date, Math, String, Number, Object, Array, RegExp,
  fetch: fetchMock,
  document: {
    documentElement: { lang: 'ru' },
    getElementById: (id) => byId[id] || null,
    createElement: (tag) => makeEl(tag),
    createTextNode: (t) => ({ textContent: String(t), children: [] }),
    querySelector: () => null, querySelectorAll: () => [], addEventListener() {},
  },
  window: { location: { href: '' }, addEventListener() {} },
});
setImmediate(() => {
  assert.strictEqual(packSwitch.checked, false, 'empty pack header switch must be unchecked');
  assert.strictEqual(packSwitch.disabled, true, 'empty pack header switch must be disabled');
  assert.strictEqual(offChip.hidden, false, 'disabled chip must be visible for empty pack');
  assert.strictEqual(offBanner.hidden, false, 'banner must be visible for empty pack');
  assert.strictEqual(offBannerTxt.textContent, 'empty', 'banner must use empty pack text');
  assert.strictEqual(reenableBtn.hidden, true, 'reenable button must be hidden for empty pack');
  assert.strictEqual(menuToggleBtn.disabled, true, 'header menu toggle must be disabled for empty pack');
  assert.strictEqual(menuToggleBtn.textContent, 'Включить пакет', 'header menu toggle must show Enable pack');
  const swInputs = findAll(listEl, n => n.tagName === 'INPUT' && n.type === 'checkbox');
  assert.strictEqual(swInputs.length, 1, 'subfolder switch must render');
  assert.strictEqual(swInputs[0].checked, false, 'empty subfolder switch must be unchecked');
  assert.strictEqual(swInputs[0].disabled, true, 'empty subfolder switch must be disabled');
  const folderMenuToggle = findAll(detailEl, n => n.tagName === 'BUTTON' && n.textContent === 'Включить папку');
  assert.strictEqual(folderMenuToggle.length, 1, 'folder sandwich menu must include Enable folder button');
  assert.strictEqual(folderMenuToggle[0].disabled, true, 'folder sandwich menu enable button must be disabled for empty folder');
  const chips = findAll(detailEl, n => n.textContent === 'Отключена');
  assert.strictEqual(chips.length, 1, 'empty subfolder detail must show Отключена chip');
  process.exit(0);
});
`
	cmd := exec.Command(node, "-e", script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("node verification failed: %v\n%s", err, string(out))
	}
}

func TestAgentClientInspectOSDriverPackLargeResponse(t *testing.T) {
	// Build a realistic large OSDriverPackContents payload (> 1 MiB) like a Dell driver pack
	// with many INF files and thousands of HardwareIDs.
	hwIDs := make([]string, 0, 1000)
	for i := 0; i < 1000; i++ {
		hwIDs = append(hwIDs, fmt.Sprintf(`HDAUDIO\FUNC_01&VEN_10EC&DEV_0289&SUBSYS_1028%04X`, i))
	}
	entries := make([]agent.OSDriverPackEntry, 0, 40)
	for d := 0; d < 40; d++ {
		entries = append(entries, agent.OSDriverPackEntry{
			Name:      fmt.Sprintf("folder_%02d", d),
			Kind:      "dir",
			INFCount:  1,
			FileCount: 10,
			SizeBytes: 1024 * 1024,
			INFs: []agent.OSDriverINFFile{
				{
					Path:          fmt.Sprintf("folder_%02d/driver_%02d.inf", d, d),
					SizeBytes:     200 * 1024,
					SHA256:        strings.Repeat("a", 64),
					Class:         "MEDIA",
					Provider:      "Realtek",
					DriverDate:    "2026-01-01",
					DriverVersion: "6.0.9500.1",
					HardwareIDs:   hwIDs,
				},
			},
		})
	}
	payload := agent.OSDriverPackContents{
		Slug:      "Dell_Latitude_5521",
		INFCount:  len(entries),
		FileCount: len(entries) * 10,
		SizeBytes: int64(len(entries)) * 1024 * 1024,
		Entries:   entries,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	if len(encoded) <= 1<<20 {
		t.Fatalf("expected test payload > 1 MiB, got %d bytes", len(encoded))
	}

	sockPath := filepath.Join(t.TempDir(), "agent.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	defer ln.Close()

	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/os-drivers/Dell_Latitude_5521/contents" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(encoded)
		}),
	}
	go srv.Serve(ln)
	defer srv.Close()

	client := NewAgentClient(sockPath)
	got, err := client.InspectOSDriverPack(context.Background(), "Dell_Latitude_5521")
	if err != nil {
		t.Fatalf("InspectOSDriverPack failed on %d-byte response: %v", len(encoded), err)
	}
	if got.Slug != payload.Slug || got.INFCount != payload.INFCount || len(got.Entries) != len(payload.Entries) {
		t.Fatalf("unexpected decoded contents: slug=%q infs=%d entries=%d", got.Slug, got.INFCount, len(got.Entries))
	}
}
