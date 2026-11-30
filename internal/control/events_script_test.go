package control

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestEventsScriptEndpoint(t *testing.T) {
	s := &Server{}
	req := httptest.NewRequest(http.MethodGet, "/assets/events.js", nil)
	rec := httptest.NewRecorder()

	s.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/javascript; charset=utf-8" {
		t.Fatalf("unexpected Content-Type: %q", ct)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"journal-settings-dialog",
		"data-journal-clear-open",
		"data-close-dialog",
		"journal-days",
		"btn-primary",
		"system-events-filter",
		"system-events-results",
		"/events/content",
		"AbortController",
		"is-loading",
		"initInfiniteScroll",
		"replaceState",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("events.js lacks %q", want)
		}
	}
}

func TestEventsScriptSystemLiveSearchBehavior(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	nodeScript := `
const assert = require('assert');
const fs = require('fs');
const vm = require('vm');
const scriptCode = fs.readFileSync(0, 'utf8');

const docListeners = {};
const winListeners = {};
let fetchCalls = [];
let historyURL = '';
let infiniteScrollInits = 0;

function makeClassList() {
  const set = new Set();
  return {
    add: (c) => set.add(c),
    remove: (c) => set.delete(c),
    toggle: (c, force) => {
      if (force === undefined) {
        if (set.has(c)) { set.delete(c); return false; }
        set.add(c); return true;
      }
      if (force) set.add(c); else set.delete(c);
      return !!force;
    },
    contains: (c) => set.has(c)
  };
}

const filtersNav = {
  children: ['initial-filters'],
  replaceChildren(...nodes) { this.children = nodes; }
};
const resultsArea = {
  id: 'system-events-results',
  classList: makeClassList(),
  children: ['initial-results'],
  replaceChildren(...nodes) { this.children = nodes; }
};
const contentArea = {
  id: 'events-content',
  dataset: { eventsUrl: '/events/content?tab=system&sev=all&cat=all' },
  hasAttribute: (name) => name === 'data-events-url'
};

const searchInput = {
  name: 'q',
  value: '',
  attrs: {},
  form: null,
  setAttribute(k, v) { this.attrs[k] = v; },
  closest(sel) { return sel === '.system-events-filter input[name="q"]' ? this : null; }
};
const catSelect = {
  name: 'cat',
  value: 'all',
  form: null,
  closest(sel) { return sel === '.system-events-filter select' ? this : null; }
};
const filterForm = {
  classList: makeClassList(),
  _fields: { tab: 'system', sev: 'all', cat: 'all', q: '' },
  getAttribute(name) { return name === 'action' ? '/events' : null; },
  querySelector(sel) { return sel === 'input[name="q"]' ? searchInput : null; },
  closest(sel) { return sel === '.system-events-filter' ? this : null; },
  submit() { throw new Error('unexpected full form.submit()'); }
};
searchInput.form = filterForm;
catSelect.form = filterForm;

const documentMock = {
  readyState: 'complete',
  addEventListener(ev, fn) { (docListeners[ev] = docListeners[ev] || []).push(fn); },
  querySelectorAll() { return []; },
  getElementById(id) {
    if (id === 'system-events-results') return resultsArea;
    if (id === 'events-content') return contentArea;
    return null;
  },
  querySelector(sel) {
    if (sel === '.system-events-toolbar nav.filters') return filtersNav;
    return null;
  }
};

class AbortControllerMock {
  constructor() { this.signal = { aborted: false }; }
  abort() { this.signal.aborted = true; }
}

class FormDataMock {
  constructor(form) { this.form = form; }
  entries() {
    return Object.entries({
      tab: this.form._fields.tab,
      sev: this.form._fields.sev,
      cat: catSelect.value,
      q: searchInput.value
    });
  }
  [Symbol.iterator]() { return this.entries()[Symbol.iterator](); }
}

class DOMParserMock {
  parseFromString(html) {
    return {
      getElementById(id) {
        if (id === 'system-events-results') return { childNodes: ['updated-results:' + html] };
        return null;
      },
      querySelector(sel) {
        if (sel === '.system-events-toolbar nav.filters') return { childNodes: ['updated-filters:' + html] };
        return null;
      }
    };
  }
}

const windowMock = {
  location: { href: 'https://127.0.0.1:8443/events?tab=system' },
  addEventListener(ev, fn) { (winListeners[ev] = winListeners[ev] || []).push(fn); },
  history: {
    replaceState(_state, _title, url) { historyURL = url; }
  },
  fetch(url, opts) {
    fetchCalls.push({ url, opts });
    return Promise.resolve({
      ok: true,
      redirected: false,
      text: () => Promise.resolve(url)
    });
  },
  DOMParser: DOMParserMock,
  AbortController: AbortControllerMock,
  initInfiniteScroll() { infiniteScrollInits++; }
};
windowMock.window = windowMock;

const context = vm.createContext({
  window: windowMock,
  document: documentMock,
  location: windowMock.location,
  fetch: windowMock.fetch,
  DOMParser: DOMParserMock,
  AbortController: AbortControllerMock,
  FormData: FormDataMock,
  URL: URL,
  URLSearchParams: URLSearchParams,
  setTimeout: setTimeout,
  clearTimeout: clearTimeout,
  console: console
});

vm.runInContext(scriptCode, context);

// 1. Typing triggers debounced live search (not immediate)
searchInput.value = 'SMB';
docListeners['input'].forEach((fn) => fn({ target: searchInput }));
assert.strictEqual(fetchCalls.length, 0, 'search must debounce on input');

async function flushMicrotasks() {
  for (let i = 0; i < 6; i++) await Promise.resolve();
}

setTimeout(async () => {
  await flushMicrotasks();
  assert.strictEqual(fetchCalls.length, 1, 'debounced fetch must fire');
  assert.strictEqual(fetchCalls[0].url, 'https://127.0.0.1:8443/events/content?tab=system&sev=all&cat=all&q=SMB');
  assert.deepStrictEqual(resultsArea.children, ['updated-results:https://127.0.0.1:8443/events/content?tab=system&sev=all&cat=all&q=SMB']);
  assert.deepStrictEqual(filtersNav.children, ['updated-filters:https://127.0.0.1:8443/events/content?tab=system&sev=all&cat=all&q=SMB']);
  assert.strictEqual(historyURL, '/events?tab=system&sev=all&cat=all&q=SMB');
  assert.strictEqual(contentArea.dataset.eventsUrl, '/events/content?tab=system&sev=all&cat=all&q=SMB');
  assert.strictEqual(infiniteScrollInits, 1);

  // 2. Category select change triggers immediate search keeping q
  catSelect.value = 'storage';
  docListeners['change'].forEach((fn) => fn({ target: catSelect }));
  await flushMicrotasks();
  assert.strictEqual(fetchCalls.length, 2);
  assert.strictEqual(fetchCalls[1].url, 'https://127.0.0.1:8443/events/content?tab=system&sev=all&cat=storage&q=SMB');

  // 3. Clearing search input removes q parameter cleanly
  searchInput.value = '';
  let prevented = false;
  docListeners['submit'].forEach((fn) => fn({ target: filterForm, preventDefault: () => { prevented = true; } }));
  assert.strictEqual(prevented, true, 'submit must preventDefault');
  await flushMicrotasks();
  assert.strictEqual(fetchCalls.length, 3);
  assert.strictEqual(fetchCalls[2].url, 'https://127.0.0.1:8443/events/content?tab=system&sev=all&cat=storage');
  assert.strictEqual(historyURL, '/events?tab=system&sev=all&cat=storage');
  console.log('ALL EVENTS JS TESTS PASSED');
}, 200);
`
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "node", "-e", nodeScript)
	cmd.Stdin = strings.NewReader(string(eventsJS))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node test failed: %v\nOutput: %s", err, string(out))
	}
	if !strings.Contains(string(out), "ALL EVENTS JS TESTS PASSED") {
		t.Fatalf("expected test success, got output: %s", string(out))
	}
}

func TestEventsScriptSystemResolveBehavior(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	nodeScript := `
const assert = require('assert');
const fs = require('fs');
const vm = require('vm');
const scriptCode = fs.readFileSync(0, 'utf8');

const docListeners = {};
const fetchCalls = [];
let dialogClosed = false;
let dialogOpened = false;
let tabBadgeRemoved = false;
let navDotRemoved = false;

function makeClassList() {
  const set = new Set();
  return {
    add: (c) => set.add(c),
    remove: (c) => set.delete(c),
    toggle: (c, force) => { if (force) set.add(c); else set.delete(c); return !!force; },
    contains: (c) => set.has(c)
  };
}

const tabBadge = { textContent: '1', remove() { tabBadgeRemoved = true; } };
const navDot = { remove() { navDotRemoved = true; } };
const resultsArea = { id: 'system-events-results', classList: makeClassList(), replaceChildren() {} };
const filtersNav = { replaceChildren() {} };
const resolveAllBtn = { textContent: '✓ Разрешить все (1)', disabled: false, replaceWith() {} };
const filterForm = {
  classList: makeClassList(),
  getAttribute(name) { return name === 'action' ? '/events' : null; },
  querySelector() { return null; }
};
const resolveDialog = {
  id: 'system-events-resolve-all-dialog',
  showModal() { dialogOpened = true; },
  close() { dialogClosed = true; }
};
const openBtn = {
  closest(sel) { return sel === '[data-system-events-resolve-all-open]' ? this : null; }
};
const submitBtn = { disabled: false };
const resolveForm = {
  getAttribute(name) { return name === 'action' ? '/events/system/resolve' : null; },
  querySelector(sel) { return sel === 'button[type="submit"], button:not([type])' ? submitBtn : null; },
  closest(sel) {
    if (sel === '[data-system-resolve-form]') return this;
    if (sel === '#system-events-resolve-all-dialog') return resolveDialog;
    return null;
  }
};

const documentMock = {
  readyState: 'complete',
  addEventListener(ev, fn) { (docListeners[ev] = docListeners[ev] || []).push(fn); },
  querySelectorAll() { return []; },
  getElementById(id) {
    if (id === 'system-events-resolve-all-dialog') return resolveDialog;
    if (id === 'system-events-results') return resultsArea;
    return null;
  },
  querySelector(sel) {
    if (sel === '.system-events-filter') return filterForm;
    if (sel === '.system-events-toolbar nav.filters') return filtersNav;
    if (sel === '.tabs a[href*="tab=system"] .tab-badge') return tabBadge;
    if (sel === '#topnav a[href="/events"] .nav-dot') return navDot;
    if (sel === '[data-system-events-resolve-all-open]') return resolveAllBtn;
    return null;
  }
};

class AbortControllerMock { constructor() { this.signal = { aborted: false }; } abort() {} }
class FormDataMock {
  constructor(form) { this.form = form; }
  entries() {
    if (this.form === resolveForm) return [['csrf', 'tok'], ['scope', 'all']];
    return [['tab', 'system'], ['sev', 'all'], ['cat', 'all']];
  }
  [Symbol.iterator]() { return this.entries()[Symbol.iterator](); }
}
class DOMParserMock {
  parseFromString() {
    return {
      getElementById(id) { return id === 'system-events-results' ? { childNodes: [] } : null; },
      querySelector(sel) {
        if (sel === '.system-events-toolbar nav.filters') return { childNodes: [] };
        if (sel === '[data-system-events-resolve-all-open]') return { textContent: '✓ Разрешить все', disabled: true };
        return null;
      }
    };
  }
}

const windowMock = {
  location: { href: 'https://127.0.0.1:8443/events?tab=system' },
  addEventListener() {},
  history: { replaceState() {} },
  fetch(url, opts) {
    fetchCalls.push({ url, opts });
    if (String(url).includes('/events/system/resolve')) {
      return Promise.resolve({
        ok: true,
        redirected: false,
        json: () => Promise.resolve({ ok: true, resolved: 1, active_errors: 0, resolvable: 0 })
      });
    }
    return Promise.resolve({ ok: true, redirected: false, text: () => Promise.resolve('<html></html>') });
  },
  DOMParser: DOMParserMock,
  AbortController: AbortControllerMock,
  FormData: FormDataMock,
  initInfiniteScroll() {}
};
windowMock.window = windowMock;

vm.runInContext(scriptCode, vm.createContext({
  window: windowMock, document: documentMock, location: windowMock.location,
  fetch: windowMock.fetch, DOMParser: DOMParserMock, AbortController: AbortControllerMock,
  FormData: FormDataMock, URL, URLSearchParams, setTimeout, clearTimeout, console
}));

(async () => {
  docListeners['click'].forEach((fn) => fn({ target: openBtn }));
  assert.strictEqual(dialogOpened, true, 'resolve-all button must open dialog');

  let prevented = false;
  docListeners['submit'].forEach((fn) => fn({ target: resolveForm, preventDefault: () => { prevented = true; } }));
  assert.strictEqual(prevented, true, 'resolve form submit must preventDefault');

  for (let i = 0; i < 12; i++) await Promise.resolve();
  assert.strictEqual(fetchCalls[0].url, '/events/system/resolve');
  assert.strictEqual(fetchCalls[0].opts.method, 'POST');
  assert.strictEqual(dialogClosed, true, 'dialog must close after resolve');
  assert.strictEqual(tabBadgeRemoved, true, 'tab-badge must be removed when active_errors=0');
  assert.strictEqual(navDotRemoved, true, 'topnav dot must be removed when active_errors=0');
  assert.ok(fetchCalls.some((c) => String(c.url).includes('/events/content')), 'must refresh system events list');
  console.log('ALL RESOLVE JS TESTS PASSED');
})();
`
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "-e", nodeScript)
	cmd.Stdin = strings.NewReader(string(eventsJS))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node resolve test failed: %v\nOutput: %s", err, string(out))
	}
	if !strings.Contains(string(out), "ALL RESOLVE JS TESTS PASSED") {
		t.Fatalf("expected resolve test success, got output: %s", string(out))
	}
}
