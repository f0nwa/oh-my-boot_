package control

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
)

func TestShaChipScriptEndpoint(t *testing.T) {
	req := httptest.NewRequest("GET", "/assets/sha-chip.js", nil)
	rec := httptest.NewRecorder()

	shaChipScript(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/javascript") {
		t.Errorf("expected text/javascript content type, got %s", ct)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "data-sha-chip") || !strings.Contains(body, "data-sha-copy") {
		t.Errorf("expected sha_chip.js to handle data-sha-chip and data-sha-copy, got: %s", body)
	}
}

func TestShaChipTemplateRender(t *testing.T) {
	tmpl := pagesByLanguage[langRU]
	if tmpl == nil {
		t.Fatal("pagesByLanguage not initialized")
	}

	var buf bytes.Buffer
	sha := "5eecca2780bd49c900565e124516a1bd666ec5e012825f34991b6ba1ef2fa6cf"
	if err := tmpl.ExecuteTemplate(&buf, "sha_chip", sha); err != nil {
		t.Fatalf("failed to execute sha_chip template: %v", err)
	}

	out := buf.String()
	if !strings.Contains(out, `class="sha-chip"`) {
		t.Errorf("expected class sha-chip, got: %s", out)
	}
	if !strings.Contains(out, `data-sha-chip`) {
		t.Errorf("expected data-sha-chip attribute, got: %s", out)
	}
	if !strings.Contains(out, `data-short="5eec…a6cf"`) {
		t.Errorf("expected short sha 5eec…a6cf, got: %s", out)
	}
	if !strings.Contains(out, `data-full="`+sha+`"`) {
		t.Errorf("expected full sha attribute, got: %s", out)
	}
	if !strings.Contains(out, `data-sha-copy`) {
		t.Errorf("expected data-sha-copy button, got: %s", out)
	}
}

func TestTemplatesRenderUnifiedSHAChips(t *testing.T) {
	sha := "5eecca2780bd49c900565e124516a1bd666ec5e012825f34991b6ba1ef2fa6cf"
	short := shortSHA(sha)

	// 1. Windows answer editor meta bar
	winData := samplePageData(langRU)
	winData.Editor = &editorView{
		Section:   "language",
		Sections:  editorSections,
		SourceID:  4,
		SourceSHA: sha,
		CanSave:   true,
	}
	winBody := renderPage("answer_editor", winData)
	if !strings.Contains(winBody, `data-sha-chip data-short="`+short+`" data-full="`+sha+`"`) {
		t.Fatalf("answer_editor missing unified sha-chip for SourceSHA")
	}

	// 2. Ubuntu uploaded YAML view
	yamlData := samplePageData(langRU)
	yamlData.UbuntuEditor = &ubuntuAutoinstallEditorView{
		Title: "Ubuntu YAML",
		YAML:  "#cloud-config\n",
		File:  &UbuntuAutoinstallFile{ID: 5, Title: "Ubuntu YAML", SourceKind: "uploaded", SHA256: sha},
	}
	yamlBody := renderPage("ubuntu_autoinstall_editor", yamlData)
	if !strings.Contains(yamlBody, `data-sha-chip data-short="`+short+`" data-full="`+sha+`"`) {
		t.Fatalf("ubuntu uploaded view missing unified sha-chip")
	}

	// 3. Ubuntu constructor saved view
	savedData := samplePageData(langRU)
	savedData.UbuntuEditor = &ubuntuAutoinstallEditorView{
		Title: "Ubuntu Saved",
		YAML:  "#cloud-config\n",
		File:  &UbuntuAutoinstallFile{ID: 6, Title: "Ubuntu Saved", SourceKind: "editor", SHA256: sha},
	}
	savedBody := renderPage("ubuntu_autoinstall_editor", savedData)
	if !strings.Contains(savedBody, `data-sha-chip data-short="`+short+`" data-full="`+sha+`"`) {
		t.Fatalf("ubuntu saved view missing unified sha-chip")
	}

	// 4. Ubuntu constructor edit mode (EditSHA + SourceDigest)
	editData := samplePageData(langRU)
	editData.UbuntuEditor = &ubuntuAutoinstallEditorView{
		Section:      "source",
		Sections:     []ubuntuEditorSection{{"source", "Файл и источник"}},
		EditID:       7,
		EditSHA:      sha,
		SourceDigest: sha,
	}
	editBody := renderPage("ubuntu_autoinstall_editor", editData)
	if got := strings.Count(editBody, `data-sha-chip data-short="`+short+`" data-full="`+sha+`"`); got != 2 {
		t.Fatalf("ubuntu edit view expected 2 sha-chips (EditSHA + SourceDigest), got %d", got)
	}
}

func TestJSModulesCreateUnifiedSHAChips(t *testing.T) {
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
  const attrs = Object.create(null);
  const children = [];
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
    classList: { toggle() {}, add() {}, remove() {}, contains() { return false; } },
    setAttribute(k, v) { attrs[k] = String(v); },
    getAttribute(k) { return Object.prototype.hasOwnProperty.call(attrs, k) ? attrs[k] : null; },
    appendChild(child) { children.push(child); return child; },
    querySelector() { return null; },
    querySelectorAll() { return []; },
    addEventListener(type, fn) { (listeners[type] ||= []).push(fn); },
    dispatch(type, ev) { (listeners[type] || []).forEach(fn => fn(ev || { target: this, preventDefault() {} })); },
    closest() { return null; },
    focus() {},
    select() {},
    showModal() { this.open = true; },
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
  if (Array.isArray(node.children)) {
    for (const c of node.children) findAll(c, pred, out);
  }
  return out;
}

const byId = Object.create(null);
function reg(id, extra) { const e = makeEl('div', id, extra); byId[id] = e; return e; }

// Load sha_chip.js
const docListeners = Object.create(null);
const sandbox = {
  console,
  setTimeout,
  clearTimeout,
  URLSearchParams,
  encodeURIComponent,
  Promise,
  Date,
  Math,
  String,
  Number,
  Boolean,
  Object,
  Array,
  RegExp,
  window: null,
  document: {
    documentElement: { lang: 'ru' },
    getElementById(id) { return byId[id] || null; },
    querySelector() { return null; },
    querySelectorAll() { return []; },
    createElement(tag) { return makeEl(tag); },
    createTextNode(text) { return { tag: '#text', textContent: String(text || ''), children: [] }; },
    addEventListener(type, fn) { (docListeners[type] ||= []).push(fn); },
  },
  fetch: null,
};
sandbox.window = sandbox;
vm.createContext(sandbox);
vm.runInContext(fs.readFileSync('sha_chip.js', 'utf8'), sandbox);

const fullSha = '5eecca2780bd49c900565e124516a1bd666ec5e012825f34991b6ba1ef2fa6cf';
const shortSha = '5eec…a6cf';
assert.strictEqual(typeof sandbox.ombCreateSHAChip, 'function');
assert.strictEqual(sandbox.ombShortSHA(fullSha), shortSha);

const chip = sandbox.ombCreateSHAChip(fullSha);
assert.strictEqual(chip.getAttribute('data-sha-chip'), '');
assert.strictEqual(chip.getAttribute('data-short'), shortSha);
assert.strictEqual(chip.getAttribute('data-full'), fullSha);
assert.strictEqual(findAll(chip, n => n.getAttribute && n.getAttribute('data-sha-copy') !== null).length, 1);

// 1. Test os_drivers.js INF table SHA-256 cell
reg('os-pack-contents-root', { dataset: { packId: '1', packSlug: 'qemu-vm', txtFiles: 'файлов', txtFolders: 'папок', txtNoInf: 'NO_INF' } });
reg('os-contents-status');
reg('os-contents-split', { hidden: true });
reg('os-contents-list');
const detailEl = reg('os-contents-detail');
reg('os-contents-inf-badge');
reg('os-contents-summary');
reg('os-contents-q');
sandbox.fetch = () => Promise.resolve({
  ok: true,
  json: () => Promise.resolve({
    slug: 'qemu-vm', inf_count: 1, file_count: 2, size_bytes: 1024,
    entries: [{
      name: 'virtio', kind: 'dir', inf_count: 1, file_count: 2, size_bytes: 1024,
      infs: [{ path: 'virtio/v.inf', sha256: fullSha, size_bytes: 512 }]
    }]
  })
});
vm.runInContext(fs.readFileSync('os_drivers.js', 'utf8'), sandbox);

// 2. Test driver_compare.js (dups + search)
const dcBody = makeEl('div');
const searchModeBtn = makeEl('button', '', { dataset: { dcMode: 'search' } });
const dcDlg = reg('driver-compare-dialog', {
  dataset: { canDelete: '0', csrf: 'tok' },
  querySelector(sel) {
    if (sel === '[data-dc-body]') return dcBody;
    return null;
  },
  querySelectorAll(sel) {
    if (sel === '[data-dc-mode]') return [searchModeBtn];
    return [];
  },
});
const openBtn = makeEl('button', '', { dataset: { compareScope: 'all' } });
openBtn.closest = (sel) => sel === '[data-driver-compare-open]' ? openBtn : null;
sandbox.fetch = () => Promise.resolve({
  ok: true,
  json: () => Promise.resolve({
    groups: [{
      kind: 'sha256',
      key: fullSha,
      scope: 'os',
      items: [{ scope: 'os', pack_id: 1, pack_slug: 'p1', entry_name: 'e1', inf_path: 'e1/a.inf', inf_sha256: fullSha, size_bytes: 512 }]
    }],
    entries: [{ scope: 'os', pack_id: 1, pack_slug: 'p1', entry_name: 'e1', inf_path: 'e1/a.inf', inf_sha256: fullSha, size_bytes: 512 }]
  })
});
vm.runInContext(fs.readFileSync('driver_compare.js', 'utf8'), sandbox);

// 3. Test answers.js metadata dialog SHA chip
const metaForm = makeEl('form');
reg('answer-metadata-dialog', {
  querySelector(sel) { return sel === 'form' ? metaForm : null; }
});
const metaSHA = reg('answer-meta-sha');
reg('answer-meta-title-input');
const metaBtn = makeEl('button', '', {
  getAttribute(k) {
    if (k === 'data-meta-sha') return fullSha;
    if (k === 'data-meta-kind') return 'ubuntu';
    if (k === 'data-meta-id') return '5';
    if (k === 'data-meta-title') return 'Ubuntu';
    return '';
  }
});
metaBtn.closest = (sel) => sel === '[data-answer-metadata-open]' ? metaBtn : null;
vm.runInContext(fs.readFileSync('answers.js', 'utf8'), sandbox);

setImmediate(() => {
  const osChips = findAll(detailEl, n => n.getAttribute && n.getAttribute('data-sha-chip') !== null);
  assert.strictEqual(osChips.length, 1, 'os_drivers INF table should render 1 sha-chip');
  assert.strictEqual(osChips[0].getAttribute('data-full'), fullSha);

  // Trigger driver compare open
  (docListeners.click || []).forEach(fn => fn({ target: openBtn, preventDefault() {} }));
  // Trigger answers metadata open
  (docListeners.click || []).forEach(fn => fn({ target: metaBtn, preventDefault() {} }));

  setImmediate(() => {
    const dcChips = findAll(dcBody, n => n.getAttribute && n.getAttribute('data-sha-chip') !== null);
    assert.strictEqual(dcChips.length, 2, 'driver_compare dups should render sha-chips in group header and INF row, got ' + dcChips.length);
    dcChips.forEach(c => assert.strictEqual(c.getAttribute('data-full'), fullSha));

    // Switch driver_compare to search mode and verify SHA-256 column chip
    searchModeBtn.dispatch('click');
    const dcSearchChips = findAll(dcBody, n => n.getAttribute && n.getAttribute('data-sha-chip') !== null);
    assert.strictEqual(dcSearchChips.length, 1, 'driver_compare search should render 1 sha-chip in SHA-256 column, got ' + dcSearchChips.length);
    assert.strictEqual(dcSearchChips[0].getAttribute('data-full'), fullSha);

    const metaChips = findAll(metaSHA, n => n.getAttribute && n.getAttribute('data-sha-chip') !== null);
    assert.strictEqual(metaChips.length, 1, 'answers metadata dialog should render 1 sha-chip');
    assert.strictEqual(metaChips[0].getAttribute('data-full'), fullSha);
    process.exit(0);
  });
});
`
	cmd := exec.Command(node, "-e", script)
	cmd.Dir = "."
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node check failed: %v\n%s", err, string(out))
	}
}
