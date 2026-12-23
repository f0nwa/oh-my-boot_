// Post-scripts library (/scripts) and picker/sync integration for Windows & Ubuntu answer editors.
(function () {
  'use strict';

  var extToType = { ps1: 'Ps1', cmd: 'Cmd', bat: 'Cmd', reg: 'Reg', vbs: 'Vbs', sh: 'Sh' };
  var typeToLang = { Ps1: 'powershell', Cmd: 'cmd', Reg: 'reg', Vbs: 'vbscript', Sh: 'shell' };

  function decodeBuffer(buffer) {
    if (window.OMBAnswerEditor && typeof window.OMBAnswerEditor.decodeScript === 'function') {
      return window.OMBAnswerEditor.decodeScript(buffer);
    }
    var b = new Uint8Array(buffer);
    if (b[0] === 0xEF && b[1] === 0xBB && b[2] === 0xBF) return { text: new TextDecoder('utf-8').decode(b.subarray(3)), encoding: 'UTF-8 BOM' };
    if (b[0] === 0xFF && b[1] === 0xFE) return { text: new TextDecoder('utf-16le').decode(b.subarray(2)), encoding: 'UTF-16 LE' };
    if (b[0] === 0xFE && b[1] === 0xFF) return { text: new TextDecoder('utf-16be').decode(b.subarray(2)), encoding: 'UTF-16 BE' };
    try {
      return { text: new TextDecoder('utf-8', { fatal: true }).decode(b), encoding: 'UTF-8' };
    } catch (e) {
      return { text: new TextDecoder('windows-1251').decode(b), encoding: 'Windows-1251' };
    }
  }

  function stripExt(filename) {
    return (filename || '').replace(/\.[^.]+$/, '');
  }

  function normContent(s) {
    return (s || '').replace(/\r\n?/g, '\n');
  }

  async function sha256Hex(text) {
    if (!window.crypto || !window.crypto.subtle) return '';
    var data = new TextEncoder().encode(normContent(text));
    var hash = await window.crypto.subtle.digest('SHA-256', data);
    return Array.from(new Uint8Array(hash)).map(function (b) { return b.toString(16).padStart(2, '0'); }).join('');
  }

  function parseI18N(el) {
    try { return JSON.parse((el && el.dataset && el.dataset.ceI18n) || '{}'); }
    catch (e) { return {}; }
  }

  function tr(dict, key, fallback) {
    return Object.prototype.hasOwnProperty.call(dict, key) ? dict[key] : (fallback || key);
  }

  function formatBytes(dict, n) {
    if (n >= 1024) return (n / 1024).toFixed(1).replace(/\.0$/, '') + ' ' + tr(dict, 'unit_kib', 'KiB');
    return String(n) + ' ' + tr(dict, 'unit_b', 'B');
  }

  // Generic modal dialog open/close triggers on /scripts and picker.
  document.addEventListener('click', function (e) {
    var openBtn = e.target.closest('[data-open-dialog]');
    if (openBtn) {
      var dlg = document.getElementById(openBtn.dataset.openDialog);
      if (dlg && typeof dlg.showModal === 'function') {
        var pop = openBtn.closest('[popover]');
        if (pop && typeof pop.hidePopover === 'function') pop.hidePopover();
        dlg.showModal();
      }
      return;
    }
    var closeBtn = e.target.closest('[data-close-dialog]');
    if (closeBtn) {
      var d = closeBtn.closest('dialog');
      if (d && d.open) d.close();
    }
  });

  // Live search on /scripts
  var psSearchForm = document.querySelector('[data-ps-search]');
  var psTableArea = document.getElementById('post-scripts-table-area');
  var psFilters = document.getElementById('post-scripts-filters');
  if (psSearchForm && psTableArea && window.fetch && window.DOMParser && window.AbortController) {
    var psSearchInput = psSearchForm.querySelector('input[name="q"]');
    var psSearchTimer, psSearchPending, psSearchSeq = 0;

    function setPsLoading(on) {
      psSearchForm.classList.toggle('is-loading', on);
      psTableArea.classList.toggle('is-loading', on);
      if (psSearchInput) psSearchInput.setAttribute('aria-busy', on ? 'true' : 'false');
    }

    function runPsSearch(immediate) {
      var current = ++psSearchSeq;
      clearTimeout(psSearchTimer);
      if (psSearchPending) psSearchPending.abort();

      function exec() {
        var url = new URL(psSearchForm.action, window.location.href);
        var params = new URLSearchParams(new FormData(psSearchForm));
        if (!params.get('q')) params.delete('q');
        url.search = params.toString();
        psSearchPending = new AbortController();
        setPsLoading(true);

        fetch(url, { credentials: 'same-origin', signal: psSearchPending.signal, headers: { 'Accept': 'text/html' } })
          .then(function (res) {
            if (!res.ok || res.redirected) throw new Error('search failed');
            return res.text();
          })
          .then(function (html) {
            if (current !== psSearchSeq) return;
            var doc = new DOMParser().parseFromString(html, 'text/html');
            var nextArea = doc.getElementById('post-scripts-table-area');
            var nextFilters = doc.getElementById('post-scripts-filters');
            if (nextArea && psTableArea) psTableArea.innerHTML = nextArea.innerHTML;
            if (nextFilters && psFilters) psFilters.innerHTML = nextFilters.innerHTML;
            if (window.history && window.history.replaceState) {
              window.history.replaceState(null, '', url);
            }
            setPsLoading(false);
          })
          .catch(function () {
            if (current === psSearchSeq) setPsLoading(false);
          });
      }

      if (immediate) exec();
      else psSearchTimer = setTimeout(exec, 150);
    }

    if (psSearchInput) {
      psSearchInput.addEventListener('input', function () { runPsSearch(false); });
    }
    psSearchForm.addEventListener('submit', function (ev) {
      ev.preventDefault();
      runPsSearch(true);
    });
  }

  // =========================================================================
  // 1. /scripts page: fullscreen CodeMirror editor + file upload/download
  // =========================================================================
  var psDialog = document.getElementById('ps-editor-dialog');
  if (psDialog) {
    var dict = parseI18N(psDialog);
    var form = document.getElementById('ps-editor-form');
    var idInput = document.getElementById('ps-ed-id');
    var contentInput = document.getElementById('ps-ed-content');
    var headingEl = document.getElementById('ps-ed-heading');
    var nameInput = document.getElementById('ps-ed-name');
    var descInput = document.getElementById('ps-ed-desc');
    var osSel = document.getElementById('ps-ed-os');
    var phaseWrap = document.getElementById('ps-ed-phase-wrap');
    var phaseSel = document.getElementById('ps-ed-phase');
    var typeWrap = document.getElementById('ps-ed-type-wrap');
    var typeSel = document.getElementById('ps-ed-type');
    var saveBtn = document.getElementById('ps-ed-save');
    var cancelBtn = document.getElementById('ps-ed-cancel');
    var wrapBtn = document.getElementById('ps-ed-wrap');
    var searchBtn = document.getElementById('ps-ed-search');
    var uploadIn = document.getElementById('ps-ed-upload');
    var mountEl = document.getElementById('ps-ed-mount');
    var posEl = document.getElementById('ps-ed-pos');
    var sizeEl = document.getElementById('ps-ed-size');

    var WRAP_KEY = 'omb.codeEditor.wrap';
    var wrapOn = false;
    try { wrapOn = localStorage.getItem(WRAP_KEY) === '1'; } catch (e) {}
    var cm = null;
    var psInitialSnap = '';

    function currentPSSnap() {
      return JSON.stringify({
        name: nameInput.value,
        desc: descInput.value,
        os: osSel.value,
        phase: phaseSel.value,
        type: typeSel.value,
        content: cm ? cm.getDoc() : (contentInput ? contentInput.value : '')
      });
    }

    function syncPSSave() {
      if (!saveBtn || saveBtn.hidden) return;
      var hasName = nameInput.value.trim() !== '';
      if (idInput.value) {
        saveBtn.disabled = !hasName || currentPSSnap() === psInitialSnap;
      } else {
        saveBtn.disabled = !hasName;
      }
    }

    function syncWrap() {
      wrapBtn.classList.toggle('is-on', wrapOn);
      wrapBtn.setAttribute('aria-pressed', wrapOn ? 'true' : 'false');
    }
    syncWrap();

    function currentLang() {
      if (osSel.value === 'ubuntu') return 'shell';
      return typeToLang[typeSel.value] || 'powershell';
    }

    function syncOSVisibility() {
      var isWin = osSel.value !== 'ubuntu';
      phaseWrap.hidden = !isWin;
      typeWrap.hidden = !isWin;
      if (cm) cm.setLang(currentLang());
    }

    function updateStatus(info) {
      if (!info) return;
      posEl.textContent = tr(dict, 'ln', 'Ln') + ' ' + info.line + ', ' + tr(dict, 'col', 'Col') + ' ' + info.col;
      sizeEl.className = 'mono';
      var txt = info.lines + ' ' + tr(dict, 'lines', 'lines') + ' · ' + formatBytes(dict, info.bytes);
      if (osSel.value === 'ubuntu') {
        txt += ' / ' + formatBytes(dict, 16384);
        if (info.bytes > 16384) sizeEl.classList.add('ce-status-bad');
        else if (info.bytes >= 16384 * 0.85) sizeEl.classList.add('ce-status-warn');
      }
      sizeEl.textContent = txt;
    }

    function openPSEditor(opts) {
      idInput.value = opts.id || '';
      nameInput.value = opts.name || '';
      descInput.value = opts.desc || '';
      osSel.value = opts.os === 'ubuntu' ? 'ubuntu' : 'windows';
      phaseSel.value = opts.phase || 'System';
      typeSel.value = opts.type && opts.type !== 'Sh' ? opts.type : 'Ps1';
      var ro = !!opts.readOnly;
      nameInput.readOnly = ro;
      descInput.readOnly = ro;
      osSel.disabled = ro;
      phaseSel.disabled = ro;
      typeSel.disabled = ro;
      saveBtn.hidden = ro;
      headingEl.textContent = opts.id ? (opts.name || tr(dict, 'editor_title', 'Code editor')) : tr(dict, 'new_post_script', 'New post-script');
      syncOSVisibility();

      if (cm) { cm.destroy(); cm = null; }
      mountEl.replaceChildren();
      contentInput.value = opts.content || '';
      psDialog.showModal();
      if (window.OMBCodeMirror && typeof window.OMBCodeMirror.createEditor === 'function') {
        cm = window.OMBCodeMirror.createEditor({
          parent: mountEl,
          doc: opts.content || '',
          lang: currentLang(),
          wrap: wrapOn,
          readOnly: ro,
          onCursor: updateStatus,
          onChange: function () { syncPSSave(); },
          onApply: function () {
            if (!ro && !saveBtn.disabled) form.requestSubmit();
          }
        });
        if (!opts.name && !ro) nameInput.focus();
        else cm.focus();
      }
      psInitialSnap = currentPSSnap();
      syncPSSave();
    }

    function closePSEditor() {
      if (cm) { cm.destroy(); cm = null; }
      if (psDialog.open) psDialog.close();
    }

    osSel.addEventListener('change', function () { syncOSVisibility(); syncPSSave(); });
    typeSel.addEventListener('change', function () {
      if (cm) cm.setLang(currentLang());
      syncPSSave();
    });
    phaseSel.addEventListener('change', syncPSSave);
    nameInput.addEventListener('input', syncPSSave);
    descInput.addEventListener('input', syncPSSave);
    wrapBtn.addEventListener('click', function () {
      wrapOn = !wrapOn;
      try { localStorage.setItem(WRAP_KEY, wrapOn ? '1' : '0'); } catch (e) {}
      syncWrap();
      if (cm) cm.setWrap(wrapOn);
    });
    searchBtn.addEventListener('click', function () { if (cm) cm.openSearch(); });
    cancelBtn.addEventListener('click', closePSEditor);

    form.addEventListener('submit', function () {
      if (cm) contentInput.value = cm.getDoc();
    });

    function loadFileIntoEditor(file, openFresh) {
      file.arrayBuffer().then(function (buf) {
        var dec = decodeBuffer(buf);
        var ext = (file.name.split('.').pop() || '').toLowerCase();
        var mapped = extToType[ext] || 'Ps1';
        var osKind = mapped === 'Sh' ? 'ubuntu' : 'windows';
        var text = normContent(dec.text);
        if (openFresh) {
          openPSEditor({
            id: '',
            name: stripExt(file.name),
            os: osKind,
            type: mapped,
            phase: 'System',
            content: text
          });
        } else {
          if (!nameInput.value.trim()) nameInput.value = stripExt(file.name);
          osSel.value = osKind;
          if (mapped !== 'Sh') typeSel.value = mapped;
          syncOSVisibility();
          if (cm) cm.setDoc(text);
          else contentInput.value = text;
          syncPSSave();
        }
      });
    }

    var topUpload = document.getElementById('ps-upload-new');
    if (topUpload) {
      topUpload.addEventListener('change', function () {
        if (!topUpload.files || !topUpload.files.length) return;
        loadFileIntoEditor(topUpload.files[0], true);
        topUpload.value = '';
      });
    }
    uploadIn.addEventListener('change', function () {
      if (!uploadIn.files || !uploadIn.files.length) return;
      loadFileIntoEditor(uploadIn.files[0], false);
      uploadIn.value = '';
    });

    document.addEventListener('click', function (e) {
      var newBtn = e.target.closest('[data-ps-new]');
      if (newBtn) {
        openPSEditor({ os: 'windows', type: 'Ps1', phase: 'System', content: '' });
        return;
      }
      var editBtn = e.target.closest('[data-ps-edit]');
      if (editBtn) {
        var id = editBtn.dataset.psEdit;
        var ta = document.querySelector('textarea[data-ps-content="' + id + '"]');
        openPSEditor({
          id: id,
          os: editBtn.dataset.psOs,
          name: editBtn.dataset.psName,
          desc: editBtn.dataset.psDesc,
          type: editBtn.dataset.psType,
          phase: editBtn.dataset.psPhase,
          content: ta ? ta.value : '',
          readOnly: editBtn.dataset.psReadonly === '1'
        });
        return;
      }
      var dlBtn = e.target.closest('[data-ps-download]');
      if (dlBtn) {
        var id2 = dlBtn.dataset.psDownload;
        var ta2 = document.querySelector('textarea[data-ps-content="' + id2 + '"]');
        var ext = (dlBtn.dataset.psType || 'txt').toLowerCase();
        var fname = (dlBtn.dataset.psName || ('post-script-' + id2)).replace(/[^\w.-]+/g, '_') + '.' + ext;
        var blob = new Blob([ta2 ? ta2.value : ''], { type: 'text/plain;charset=utf-8' });
        var url = URL.createObjectURL(blob);
        var a = document.createElement('a');
        a.href = url; a.download = fname;
        document.body.appendChild(a); a.click(); a.remove();
        setTimeout(function () { URL.revokeObjectURL(url); }, 1000);
      }
    });
  }

  // =========================================================================
  // 2. Windows & Ubuntu Answer Editors: compact scripts + picker + save-to-lib
  // =========================================================================
  var pickerDialog = document.getElementById('post-script-picker-dialog');
  var pickerDict = parseI18N(document.getElementById('code-editor-dialog'));
  var winScriptsTable = document.querySelector('table[data-rows="ScriptSettings.Scripts"]');
  var ubuntuTextarea = document.getElementById('ai-post_install_script');

  // Compact mode for Windows step 11 when JS is active.
  if (winScriptsTable) {
    winScriptsTable.classList.add('ed-scripts-compact');
  }

  var cachedByOS = { windows: null, ubuntu: null };
  function fetchPostScripts(osKind, force) {
    if (!force && cachedByOS[osKind]) return Promise.resolve(cachedByOS[osKind]);
    return fetch('/api/post-scripts?os=' + encodeURIComponent(osKind), {
      credentials: 'same-origin',
      headers: { 'Accept': 'application/json' }
    }).then(function (r) { return r.ok ? r.json() : { scripts: [] }; })
      .then(function (data) {
        var list = (data && Array.isArray(data.scripts)) ? data.scripts : [];
        cachedByOS[osKind] = list;
        return list;
      }).catch(function () { return []; });
  }

  function findScriptByID(list, idStr) {
    var id = parseInt(idStr, 10);
    if (!id) return null;
    for (var i = 0; i < list.length; i++) {
      if (list[i].id === id) return list[i];
    }
    return null;
  }

  function dispatchFormEvents(el) {
    if (!el) return;
    el.dispatchEvent(new Event('input', { bubbles: true }));
    el.dispatchEvent(new Event('change', { bubbles: true }));
  }

  // Render Windows row link badge + Update / Save-to-library actions.
  function refreshWinRowStatus(row, libList) {
    var idIn = row.querySelector('input[name$=".LibraryID"]');
    var shaIn = row.querySelector('input[name$=".LibrarySHA"]');
    var ta = row.querySelector('textarea[name$=".Content"]');
    var badgeSlot = row.querySelector('[data-ps-badge]');
    var updBtn = row.querySelector('[data-ps-row-update]');
    var saveLibBtn = row.querySelector('[data-ps-row-save]');
    if (!badgeSlot) return;

    var libID = idIn ? idIn.value.trim() : '';
    var syncedSHA = shaIn ? shaIn.value.trim() : '';
    var ps = libID ? findScriptByID(libList, libID) : null;

    badgeSlot.replaceChildren();
    if (updBtn) updBtn.hidden = true;
    if (saveLibBtn) saveLibBtn.hidden = !!ps || !(ta && ta.value.trim());

    if (!ps) return;
    sha256Hex(ta ? ta.value : '').then(function (curSHA) {
      badgeSlot.replaceChildren();
      var chip = document.createElement('span');
      var isUpToDate = curSHA && curSHA === ps.sha256;
      var isLocal = curSHA && syncedSHA && curSHA !== syncedSHA;
      if (isUpToDate) {
        chip.className = 'chip chip-ok';
        chip.textContent = tr(pickerDict, 'ps_prefix', 'Post-script') + ' #' + ps.id + ' · ' + tr(pickerDict, 'ps_uptodate', 'up to date');
      } else {
        chip.className = 'chip chip-accent';
        chip.textContent = tr(pickerDict, 'ps_prefix', 'Post-script') + ' #' + ps.id + ' · ' +
          (isLocal ? tr(pickerDict, 'ps_local', 'edited locally') : tr(pickerDict, 'ps_has_update', 'update available'));
        if (updBtn) updBtn.hidden = false;
      }
      badgeSlot.appendChild(chip);
    });
  }

  function refreshAllWinRows() {
    if (!winScriptsTable) return;
    fetchPostScripts('windows', false).then(function (list) {
      winScriptsTable.querySelectorAll('tr[data-row]').forEach(function (row) {
        refreshWinRowStatus(row, list);
      });
    });
  }

  if (winScriptsTable) {
    refreshAllWinRows();
    winScriptsTable.addEventListener('input', function (e) {
      var row = e.target.closest('tr[data-row]');
      if (row && cachedByOS.windows) refreshWinRowStatus(row, cachedByOS.windows);
    });
    document.addEventListener('omb:scripts-updated', refreshAllWinRows);
  }

  // Save a local Windows script row or Ubuntu script into /scripts via JSON.
  function saveToPostScripts(payload) {
    var csrfIn = document.querySelector('input[name="csrf"]');
    var body = new URLSearchParams();
    if (csrfIn) body.set('csrf', csrfIn.value);
    body.set('os_kind', payload.osKind);
    body.set('name', payload.name);
    body.set('description', payload.description || '');
    body.set('script_type', payload.type);
    body.set('phase', payload.phase || 'System');
    body.set('content', payload.content);
    return fetch('/scripts/save', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Accept': 'application/json', 'Content-Type': 'application/x-www-form-urlencoded' },
      body: body
    }).then(function (r) { return r.json(); });
  }

  // Windows row actions: Update from library / Save to library.
  if (winScriptsTable) {
    winScriptsTable.addEventListener('click', function (e) {
      var updBtn = e.target.closest('[data-ps-row-update]');
      if (updBtn) {
        var row = updBtn.closest('tr[data-row]');
        var idIn = row && row.querySelector('input[name$=".LibraryID"]');
        if (!idIn || !idIn.value) return;
        fetchPostScripts('windows', true).then(function (list) {
          var ps = findScriptByID(list, idIn.value);
          if (!ps) return;
          var nameIn = row.querySelector('input[name$=".Name"]');
          var ta = row.querySelector('textarea[name$=".Content"]');
          var ph = row.querySelector('select[name$=".Phase"]');
          var tp = row.querySelector('select[name$=".Type"]');
          var shaIn = row.querySelector('input[name$=".LibrarySHA"]');
          if (nameIn) nameIn.value = ps.name;
          if (ta) ta.value = ps.content;
          if (ph) ph.value = ps.phase;
          if (tp) tp.value = ps.script_type;
          if (shaIn) shaIn.value = ps.sha256;
          dispatchFormEvents(ta);
          refreshWinRowStatus(row, list);
        });
        return;
      }
      var saveBtn = e.target.closest('[data-ps-row-save]');
      if (saveBtn) {
        var row2 = saveBtn.closest('tr[data-row]');
        var ta2 = row2 && row2.querySelector('textarea[name$=".Content"]');
        if (!ta2 || !ta2.value.trim()) return;
        var nameIn2 = row2.querySelector('input[name$=".Name"]');
        var ph2 = row2.querySelector('select[name$=".Phase"]');
        var tp2 = row2.querySelector('select[name$=".Type"]');
        var nameVal = (nameIn2 && nameIn2.value.trim()) || ('Script ' + (tp2 ? '.' + tp2.value : ''));
        saveBtn.disabled = true;
        saveToPostScripts({
          osKind: 'windows',
          name: nameVal,
          type: tp2 ? tp2.value : 'Ps1',
          phase: ph2 ? ph2.value : 'System',
          content: ta2.value
        }).then(function (res) {
          saveBtn.disabled = false;
          if (!res || !res.ok || !res.script) return;
          var idIn2 = row2.querySelector('input[name$=".LibraryID"]');
          var shaIn2 = row2.querySelector('input[name$=".LibrarySHA"]');
          if (nameIn2 && !nameIn2.value.trim()) nameIn2.value = res.script.name;
          if (idIn2) idIn2.value = String(res.script.id);
          if (shaIn2) shaIn2.value = res.script.sha256;
          cachedByOS.windows = null;
          dispatchFormEvents(ta2);
          refreshAllWinRows();
        }).catch(function () { saveBtn.disabled = false; });
      }
    });
  }

  // Ubuntu post-script bar actions (Update / Detach / Save to library).
  var ubBar = document.getElementById('ub-post-script-bar');
  var ubIDInput = document.getElementById('ai-post_script_id');
  var ubSHAInput = document.getElementById('ai-post_script_synced_sha');
  var ubNameEl = document.getElementById('ub-ps-name');
  var ubIDBadge = document.getElementById('ub-ps-id-badge');
  var ubStatusBadge = document.getElementById('ub-ps-status-badge');
  var ubUpdateBtn = document.getElementById('ub-ps-update');
  var ubDetachBtn = document.getElementById('ub-ps-detach');
  var ubSaveLibBtn = document.getElementById('ub-ps-save-lib');

  function applyUbuntuLink(ps) {
    if (!ubuntuTextarea || !ubIDInput || !ubSHAInput) return;
    ubuntuTextarea.value = ps.content;
    ubIDInput.value = String(ps.id);
    ubSHAInput.value = ps.sha256;
    if (ubBar) ubBar.hidden = false;
    if (ubIDBadge) ubIDBadge.textContent = tr(pickerDict, 'ps_prefix', 'Post-script') + ' #' + ps.id;
    if (ubNameEl) ubNameEl.textContent = ps.name;
    if (ubStatusBadge) {
      ubStatusBadge.className = 'chip chip-ok';
      ubStatusBadge.textContent = tr(pickerDict, 'ps_uptodate', 'up to date');
    }
    if (ubUpdateBtn) ubUpdateBtn.hidden = true;
    dispatchFormEvents(ubuntuTextarea);
  }

  if (ubDetachBtn) {
    ubDetachBtn.addEventListener('click', function () {
      if (ubIDInput) ubIDInput.value = '';
      if (ubSHAInput) ubSHAInput.value = '';
      if (ubBar) ubBar.hidden = true;
    });
  }
  if (ubUpdateBtn) {
    ubUpdateBtn.addEventListener('click', function () {
      var idVal = ubIDInput ? ubIDInput.value : '';
      if (!idVal) return;
      fetchPostScripts('ubuntu', true).then(function (list) {
        var ps = findScriptByID(list, idVal);
        if (ps) applyUbuntuLink(ps);
      });
    });
  }
  if (ubSaveLibBtn && ubuntuTextarea) {
    ubSaveLibBtn.addEventListener('click', function () {
      if (!ubuntuTextarea.value.trim()) return;
      var titleIn = document.getElementById('ai-title');
      var nameVal = (titleIn && titleIn.value.trim()) ? (titleIn.value.trim() + ' (post-install)') : 'Ubuntu post-install';
      ubSaveLibBtn.disabled = true;
      saveToPostScripts({
        osKind: 'ubuntu',
        name: nameVal,
        type: 'Sh',
        phase: 'PostInstall',
        content: ubuntuTextarea.value
      }).then(function (res) {
        ubSaveLibBtn.disabled = false;
        if (res && res.ok && res.script) {
          cachedByOS.ubuntu = null;
          applyUbuntuLink(res.script);
        }
      }).catch(function () { ubSaveLibBtn.disabled = false; });
    });
  }

  // Picker dialog (#post-script-picker-dialog) for both Windows (multi) and Ubuntu (single).
  if (pickerDialog) {
    var pickerSearch = document.getElementById('ps-picker-search');
    var pickerListEl = document.getElementById('ps-picker-list');
    var pickerApplyBtn = document.getElementById('ps-picker-apply');
    var pickerOS = 'windows';
    var pickerItems = [];

    function renderPickerList() {
      var q = (pickerSearch ? pickerSearch.value : '').trim().toLowerCase();
      var frag = document.createDocumentFragment();
      var shown = 0;
      pickerItems.forEach(function (ps) {
        var hay = (ps.name + ' ' + ps.description + ' ' + ps.script_type + ' ' + ps.content).toLowerCase();
        if (q && hay.indexOf(q) === -1) return;
        shown++;
        var row = document.createElement('label');
        row.className = 'ps-sync-row';
        var inp = document.createElement('input');
        inp.type = pickerOS === 'ubuntu' ? 'radio' : 'checkbox';
        inp.name = 'ps_pick';
        inp.value = String(ps.id);
        var body = document.createElement('span');
        body.className = 'ps-sync-body';
        var title = document.createElement('span');
        title.className = 'ps-sync-title';
        title.textContent = ps.name + ' ';
        var chip = document.createElement('span');
        chip.className = 'chip mono';
        chip.textContent = '.' + ps.script_type;
        title.appendChild(chip);
        var sub = document.createElement('span');
        sub.className = 'ps-sync-sub';
        sub.textContent = (ps.description ? ps.description + ' · ' : '') + ps.lines + ' ' + tr(pickerDict, 'lines', 'lines') + ' · ' + formatBytes(pickerDict, ps.bytes);
        body.appendChild(title);
        body.appendChild(sub);
        row.appendChild(inp);
        row.appendChild(body);
        frag.appendChild(row);
      });
      if (!shown) {
        var empty = document.createElement('p');
        empty.className = 'muted ps-picker-empty';
        empty.textContent = tr(pickerDict, 'ps_empty', 'No post-scripts found.');
        frag.appendChild(empty);
      }
      pickerListEl.replaceChildren(frag);
    }

    if (pickerSearch) pickerSearch.addEventListener('input', renderPickerList);

    document.addEventListener('click', function (e) {
      var trigger = e.target.closest('[data-ps-picker]');
      if (!trigger) return;
      pickerOS = trigger.dataset.psPicker === 'ubuntu' ? 'ubuntu' : 'windows';
      if (pickerSearch) pickerSearch.value = '';
      pickerDialog.showModal();
      fetchPostScripts(pickerOS, true).then(function (list) {
        pickerItems = list;
        renderPickerList();
        if (pickerSearch) pickerSearch.focus();
      });
    });

    if (pickerApplyBtn) {
      pickerApplyBtn.addEventListener('click', function () {
        var checked = Array.prototype.slice.call(pickerListEl.querySelectorAll('input[name="ps_pick"]:checked'));
        if (!checked.length) { pickerDialog.close(); return; }
        if (pickerOS === 'ubuntu') {
          var ps = findScriptByID(pickerItems, checked[0].value);
          if (ps) applyUbuntuLink(ps);
        } else if (winScriptsTable) {
          var path = winScriptsTable.dataset.rows;
          var lastTa = null;
          checked.forEach(function (inp) {
            var ps = findScriptByID(pickerItems, inp.value);
            if (!ps) return;
            // Reuse first empty row if available, else addRow.
            var target = null;
            var rows = winScriptsTable.querySelectorAll('tr[data-row]');
            for (var i = 0; i < rows.length; i++) {
              var ta = rows[i].querySelector('textarea[name$=".Content"]');
              var nm = rows[i].querySelector('input[name$=".Name"]');
              if (ta && !ta.value.trim() && (!nm || !nm.value.trim())) {
                target = rows[i];
                break;
              }
            }
            if (!target && window.OMBAnswerEditor && typeof window.OMBAnswerEditor.addRow === 'function') {
              target = window.OMBAnswerEditor.addRow(path);
            }
            if (!target) return;
            var nameIn = target.querySelector('input[name$=".Name"]');
            var ta2 = target.querySelector('textarea[name$=".Content"]');
            var ph = target.querySelector('select[name$=".Phase"]');
            var tp = target.querySelector('select[name$=".Type"]');
            var idIn = target.querySelector('input[name$=".LibraryID"]');
            var shaIn = target.querySelector('input[name$=".LibrarySHA"]');
            if (nameIn) nameIn.value = ps.name;
            if (ta2) { ta2.value = ps.content; lastTa = ta2; }
            if (ph) ph.value = ps.phase;
            if (tp) tp.value = ps.script_type;
            if (idIn) idIn.value = String(ps.id);
            if (shaIn) shaIn.value = ps.sha256;
          });
          if (lastTa) dispatchFormEvents(lastTa);
          document.dispatchEvent(new CustomEvent('omb:scripts-updated'));
        }
        pickerDialog.close();
      });
    }
  }
})();
