// Fullscreen CodeMirror 6 script/code editor for Windows answer files and Ubuntu autoinstall.
(function () {
  'use strict';

  var dialog = document.getElementById('code-editor-dialog');
  if (!dialog) return;

  var i18n = {};
  try {
    i18n = JSON.parse(dialog.dataset.ceI18n || '{}');
  } catch (e) {
    i18n = {};
  }
  function tr(key, fallback) {
    return Object.prototype.hasOwnProperty.call(i18n, key) ? i18n[key] : (fallback || key);
  }

  var WRAP_KEY = 'omb.codeEditor.wrap';
  var wrapEnabled = false;
  try {
    wrapEnabled = localStorage.getItem(WRAP_KEY) === '1';
  } catch (e) {
    wrapEnabled = false;
  }

  var scriptTypeExt = { Ps1: 'ps1', Cmd: 'cmd', Reg: 'reg', Vbs: 'vbs' };
  var scriptExtType = { ps1: 'Ps1', cmd: 'Cmd', bat: 'Cmd', reg: 'Reg', vbs: 'Vbs' };
  var scriptTypeLang = { Ps1: 'powershell', Cmd: 'cmd', Reg: 'reg', Vbs: 'vbscript' };

  function langLabel(lang) {
    switch ((lang || '').toLowerCase()) {
      case 'powershell': case 'ps1': return 'PowerShell (.ps1)';
      case 'reg': return 'Windows Registry (.reg)';
      case 'cmd': case 'bat': return 'Batch / CMD (.cmd)';
      case 'vbscript': case 'vbs': return 'VBScript (.vbs)';
      case 'diskpart': return 'diskpart';
      case 'shell': case 'bash': case 'sh': return 'Bash / sh';
      case 'xml': return 'XML';
      case 'json': return 'JSON';
      default: return tr('lang_text', 'Text');
    }
  }

  function scriptEncodingHint(type) {
    if (type === 'Ps1') return tr('enc_ps1', 'UTF-8 BOM on install');
    if (type === 'Reg' || type === 'Vbs') return tr('enc_utf16', 'UTF-16 on install');
    if (type === 'Cmd') return tr('enc_ansi', 'Windows ANSI on install');
    return '';
  }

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

  function formatBytes(n) {
    if (n >= 1024) return (n / 1024).toFixed(1).replace(/\.0$/, '') + ' ' + tr('unit_kib', 'KiB');
    return String(n) + ' ' + tr('unit_b', 'B');
  }

  function cmPhrases() {
    return {
      'Find': tr('cm_find', 'Find'),
      'Replace': tr('cm_replace', 'Replace'),
      'next': tr('cm_next', 'next'),
      'previous': tr('cm_prev', 'previous'),
      'all': tr('cm_all', 'all'),
      'match case': tr('cm_match_case', 'match case'),
      'by word': tr('cm_by_word', 'by word'),
      'regexp': tr('cm_regexp', 'regexp'),
      'replace': tr('cm_replace_one', 'replace'),
      'replace all': tr('cm_replace_all', 'replace all'),
      'close': tr('close', 'Close')
    };
  }

  // Build dialog shell once via safe DOM API.
  var shell = document.createElement('div');
  shell.className = 'ce-shell';

  // Header
  var head = document.createElement('div');
  head.className = 'ce-head';
  var headLeft = document.createElement('div');
  headLeft.className = 'ce-head-left';
  var titleEl = document.createElement('span');
  titleEl.className = 'ce-title';
  var dirtyChip = document.createElement('span');
  dirtyChip.className = 'chip chip-accent';
  dirtyChip.textContent = tr('unsaved_chip', 'Edited in form');
  dirtyChip.hidden = true;
  headLeft.appendChild(titleEl);
  headLeft.appendChild(dirtyChip);

  var headRight = document.createElement('div');
  headRight.className = 'ce-head-right';
  var cancelBtn = document.createElement('button');
  cancelBtn.type = 'button';
  cancelBtn.className = 'btn btn-ghost btn-sm';
  cancelBtn.textContent = tr('cancel', 'Cancel');
  var applyBtn = document.createElement('button');
  applyBtn.type = 'button';
  applyBtn.className = 'btn btn-primary btn-sm';
  applyBtn.textContent = tr('apply', 'Done');
  headRight.appendChild(cancelBtn);
  headRight.appendChild(applyBtn);
  head.appendChild(headLeft);
  head.appendChild(headRight);

  // Unsaved confirmation strip
  var unsavedBar = document.createElement('div');
  unsavedBar.className = 'ce-unsaved-bar';
  unsavedBar.hidden = true;
  var unsavedText = document.createElement('span');
  unsavedText.textContent = tr('unsaved_prompt', 'There are unsaved changes in the editor.');
  var unsavedActions = document.createElement('div');
  unsavedActions.className = 'ce-unsaved-actions';
  var stayBtn = document.createElement('button');
  stayBtn.type = 'button';
  stayBtn.className = 'btn btn-sm';
  stayBtn.textContent = tr('stay', 'Keep editing');
  var discardBtn = document.createElement('button');
  discardBtn.type = 'button';
  discardBtn.className = 'btn btn-sm btn-danger-outline';
  discardBtn.textContent = tr('discard', 'Close without saving');
  unsavedActions.appendChild(stayBtn);
  unsavedActions.appendChild(discardBtn);
  unsavedBar.appendChild(unsavedText);
  unsavedBar.appendChild(unsavedActions);

  // Script tabs bar (multi-script mode only)
  var tabsBar = document.createElement('div');
  tabsBar.className = 'ce-tabs-bar';
  tabsBar.setAttribute('role', 'tablist');
  tabsBar.hidden = true;

  // Toolbar
  var toolbar = document.createElement('div');
  toolbar.className = 'ce-toolbar';
  var tbLeft = document.createElement('div');
  tbLeft.className = 'ce-toolbar-group';
  var tbRight = document.createElement('div');
  tbRight.className = 'ce-toolbar-group';

  var nameWrap = document.createElement('label');
  nameWrap.className = 'ce-field';
  var nameLbl = document.createElement('span');
  nameLbl.textContent = tr('name', 'Name');
  var nameInput = document.createElement('input');
  nameInput.type = 'text';
  nameInput.maxLength = 120;
  nameInput.className = 'ce-name-input';
  nameInput.placeholder = tr('script_name_placeholder', 'Script name');
  nameWrap.appendChild(nameLbl);
  nameWrap.appendChild(nameInput);

  var phaseWrap = document.createElement('label');
  phaseWrap.className = 'ce-field';
  var phaseLbl = document.createElement('span');
  phaseLbl.textContent = tr('phase', 'When');
  var phaseSel = document.createElement('select');
  phaseWrap.appendChild(phaseLbl);
  phaseWrap.appendChild(phaseSel);

  var typeWrap = document.createElement('label');
  typeWrap.className = 'ce-field';
  var typeLbl = document.createElement('span');
  typeLbl.textContent = tr('type', 'Type');
  var typeSel = document.createElement('select');
  ['Ps1', 'Cmd', 'Reg', 'Vbs'].forEach(function (v) {
    var o = document.createElement('option');
    o.value = v;
    o.textContent = '.' + v;
    typeSel.appendChild(o);
  });
  typeWrap.appendChild(typeLbl);
  typeWrap.appendChild(typeSel);

  var langChip = document.createElement('span');
  langChip.className = 'chip mono';

  var uploadLabel = document.createElement('label');
  uploadLabel.className = 'btn btn-sm ce-file-btn';
  var uploadInput = document.createElement('input');
  uploadInput.type = 'file';
  uploadInput.className = 'sr-only';
  uploadLabel.appendChild(uploadInput);
  uploadLabel.appendChild(document.createTextNode(tr('load_file', 'Load file')));

  var downloadBtn = document.createElement('button');
  downloadBtn.type = 'button';
  downloadBtn.className = 'btn btn-sm';
  downloadBtn.textContent = tr('download', 'Download');

  tbLeft.appendChild(nameWrap);
  tbLeft.appendChild(phaseWrap);
  tbLeft.appendChild(typeWrap);
  tbLeft.appendChild(langChip);
  tbLeft.appendChild(uploadLabel);
  tbLeft.appendChild(downloadBtn);

  var wrapBtn = document.createElement('button');
  wrapBtn.type = 'button';
  wrapBtn.className = 'btn btn-sm';
  wrapBtn.textContent = tr('word_wrap', 'Wrap lines');

  var searchBtn = document.createElement('button');
  searchBtn.type = 'button';
  searchBtn.className = 'btn btn-sm';
  searchBtn.textContent = tr('search', 'Find');

  var removeBtn = document.createElement('button');
  removeBtn.type = 'button';
  removeBtn.className = 'btn btn-sm btn-danger-outline';
  removeBtn.textContent = tr('remove', 'Remove');

  tbRight.appendChild(wrapBtn);
  tbRight.appendChild(searchBtn);
  tbRight.appendChild(removeBtn);

  toolbar.appendChild(tbLeft);
  toolbar.appendChild(tbRight);

  // CodeMirror mount
  var bodyEl = document.createElement('div');
  bodyEl.className = 'ce-body';
  var mountEl = document.createElement('div');
  mountEl.className = 'ce-mount';
  bodyEl.appendChild(mountEl);

  // Status bar
  var statusEl = document.createElement('div');
  statusEl.className = 'ce-status';
  var stLeft = document.createElement('div');
  stLeft.className = 'ce-status-group';
  var stPos = document.createElement('span');
  stPos.className = 'mono';
  var stSize = document.createElement('span');
  stSize.className = 'mono';
  var stInfo = document.createElement('span');
  stLeft.appendChild(stPos);
  stLeft.appendChild(stSize);
  stLeft.appendChild(stInfo);

  var stRight = document.createElement('div');
  stRight.className = 'ce-status-group ce-shortcuts';
  function addShortcut(key, label) {
    var s = document.createElement('span');
    var k = document.createElement('kbd');
    k.textContent = key;
    s.appendChild(k);
    s.appendChild(document.createTextNode(' ' + label));
    stRight.appendChild(s);
  }
  addShortcut('Ctrl+F', tr('hk_find', 'find'));
  addShortcut('Ctrl+Enter', tr('hk_apply', 'apply'));
  addShortcut('Esc', tr('hk_close', 'close'));

  statusEl.appendChild(stLeft);
  statusEl.appendChild(stRight);

  shell.appendChild(head);
  shell.appendChild(unsavedBar);
  shell.appendChild(tabsBar);
  shell.appendChild(toolbar);
  shell.appendChild(bodyEl);
  shell.appendChild(statusEl);
  dialog.replaceChildren(shell);

  // Runtime session state
  var session = null;
  var cm = null;
  var openerBtn = null;

  function syncWrapButton() {
    wrapBtn.classList.toggle('is-on', wrapEnabled);
    wrapBtn.setAttribute('aria-pressed', wrapEnabled ? 'true' : 'false');
  }
  syncWrapButton();

  function activeItem() {
    return session ? session.items[session.active] : null;
  }

  function isItemDirty(item) {
    if (item.isNew) {
      return item.doc !== '' || item.name !== '' || item.removed;
    }
    return item.doc !== item.origDoc ||
      item.name !== item.origName ||
      item.phase !== item.origPhase ||
      item.type !== item.origType ||
      item.removed !== item.origRemoved;
  }

  function isSessionDirty() {
    if (!session) return false;
    for (var i = 0; i < session.items.length; i++) {
      if (isItemDirty(session.items[i])) return true;
    }
    return false;
  }

  function syncDirtyUI() {
    var dirty = isSessionDirty();
    dirtyChip.hidden = !dirty;
    if (session && session.mode === 'scripts') {
      renderTabs();
    }
  }

  function updateStatus(info) {
    if (!info || !session) return;
    var pos = tr('ln', 'Ln') + ' ' + info.line + ', ' + tr('col', 'Col') + ' ' + info.col;
    if (info.selected > 0) {
      pos += ' (' + tr('sel', 'sel') + ' ' + info.selected + ')';
    }
    stPos.textContent = pos;

    var sizeText = info.lines + ' ' + tr('lines', 'lines') + ' · ' + formatBytes(info.bytes);
    stSize.className = 'mono';
    if (session.maxBytes > 0) {
      sizeText += ' / ' + formatBytes(session.maxBytes);
      if (info.bytes > session.maxBytes) stSize.classList.add('ce-status-bad');
      else if (info.bytes >= session.maxBytes * 0.85) stSize.classList.add('ce-status-warn');
    }
    stSize.textContent = sizeText;

    var item = activeItem();
    if (session.mode === 'scripts' && item) {
      stInfo.textContent = scriptEncodingHint(item.type);
    } else if (item) {
      stInfo.textContent = langLabel(item.lang);
    }
  }

  function phaseText(val) {
    if (!session || !session.phaseLabels) return val;
    return session.phaseLabels[val] || val;
  }

  function renderTabs() {
    if (!session || session.mode !== 'scripts') {
      tabsBar.hidden = true;
      return;
    }
    tabsBar.hidden = false;
    var frag = document.createDocumentFragment();
    session.items.forEach(function (item, idx) {
      var b = document.createElement('button');
      b.type = 'button';
      b.className = 'ce-tab' + (idx === session.active ? ' on' : '') + (item.removed ? ' is-removed' : '');
      b.setAttribute('role', 'tab');
      b.setAttribute('aria-selected', idx === session.active ? 'true' : 'false');

      var num = document.createElement('span');
      num.className = 'tab-count';
      num.textContent = String(idx + 1);
      b.appendChild(num);

      var lbl = document.createElement('span');
      lbl.textContent = (item.name && item.name.trim()) ? item.name.trim() : phaseText(item.phase);
      b.appendChild(lbl);

      var ext = document.createElement('span');
      ext.className = 'chip mono';
      ext.textContent = '.' + item.type;
      b.appendChild(ext);

      if (isItemDirty(item)) {
        var dot = document.createElement('span');
        dot.className = 'ce-dirty-dot';
        b.appendChild(dot);
      }

      b.addEventListener('click', function () { switchTab(idx); });
      frag.appendChild(b);
    });

    if (!session.readOnly) {
      var addBtn = document.createElement('button');
      addBtn.type = 'button';
      addBtn.className = 'ce-tab-add';
      addBtn.textContent = '+ ' + tr('add_script', 'Script');
      addBtn.addEventListener('click', addNewScriptTab);
      frag.appendChild(addBtn);
    }
    tabsBar.replaceChildren(frag);
  }

  function syncToolbarForActive() {
    var item = activeItem();
    if (!item || !session) return;
    var isScripts = session.mode === 'scripts';
    nameWrap.hidden = !isScripts;
    phaseWrap.hidden = !isScripts;
    typeWrap.hidden = !isScripts;
    removeBtn.hidden = !isScripts || session.readOnly;
    langChip.hidden = isScripts;
    uploadLabel.hidden = session.readOnly;
    applyBtn.hidden = session.readOnly;
    cancelBtn.textContent = session.readOnly ? tr('close', 'Close') : tr('cancel', 'Cancel');

    if (isScripts) {
      nameInput.value = item.name || '';
      nameInput.readOnly = session.readOnly;
      phaseSel.value = item.phase;
      phaseSel.disabled = session.readOnly;
      typeSel.value = item.type;
      typeSel.disabled = session.readOnly;
      uploadInput.accept = '.ps1,.cmd,.bat,.reg,.vbs,.txt';
      removeBtn.textContent = item.removed ? tr('restore', 'Restore') : tr('remove', 'Remove');
      removeBtn.classList.toggle('is-on', item.removed);
    } else {
      langChip.textContent = langLabel(item.lang);
      uploadInput.accept = '.sh,.ps1,.cmd,.bat,.reg,.vbs,.xml,.json,.txt';
    }
  }

  function saveCurrentState() {
    var item = activeItem();
    if (!item || !cm) return;
    item.doc = cm.getDoc();
    item.cmState = cm.getState();
  }

  function switchTab(idx) {
    if (!session || idx === session.active || idx < 0 || idx >= session.items.length) return;
    saveCurrentState();
    session.active = idx;
    var item = activeItem();
    if (!item.cmState) {
      item.cmState = cm.createState(item.doc, item.lang, wrapEnabled, session.readOnly);
    }
    cm.setState(item.cmState);
    cm.setWrap(wrapEnabled);
    syncToolbarForActive();
    renderTabs();
    cm.focus();
  }

  function addNewScriptTab() {
    if (!session || session.mode !== 'scripts' || session.readOnly) return;
    saveCurrentState();
    var defaultPhase = phaseSel.options.length ? phaseSel.options[0].value : 'System';
    var item = {
      row: null,
      isNew: true,
      name: '',
      origName: '',
      doc: '',
      origDoc: '',
      phase: defaultPhase,
      origPhase: defaultPhase,
      type: 'Ps1',
      origType: 'Ps1',
      lang: 'powershell',
      removed: false,
      origRemoved: false,
      cmState: null
    };
    session.items.push(item);
    session.active = session.items.length - 1;
    item.cmState = cm.createState('', item.lang, wrapEnabled, session.readOnly);
    cm.setState(item.cmState);
    syncToolbarForActive();
    syncDirtyUI();
    cm.focus();
  }

  function ensureCM(item) {
    if (cm) {
      cm.destroy();
      cm = null;
    }
    mountEl.replaceChildren();
    if (!window.OMBCodeMirror || typeof window.OMBCodeMirror.createEditor !== 'function') {
      return false;
    }
    cm = window.OMBCodeMirror.createEditor({
      parent: mountEl,
      doc: item.doc,
      lang: item.lang,
      wrap: wrapEnabled,
      readOnly: session.readOnly,
      phrases: cmPhrases(),
      onChange: function (text) {
        var cur = activeItem();
        if (cur) cur.doc = text;
        unsavedBar.hidden = true;
        syncDirtyUI();
      },
      onCursor: updateStatus,
      onApply: function () {
        if (!session.readOnly) applyAndClose();
      }
    });
    item.cmState = cm.getState();
    return true;
  }

  function closeNow() {
    unsavedBar.hidden = true;
    if (cm) {
      cm.destroy();
      cm = null;
    }
    session = null;
    if (dialog.open) dialog.close();
    if (openerBtn && typeof openerBtn.focus === 'function') {
      openerBtn.focus();
    }
    openerBtn = null;
  }

  function requestClose() {
    if (!session) { closeNow(); return; }
    saveCurrentState();
    if (isSessionDirty()) {
      unsavedBar.hidden = false;
      stayBtn.focus();
      return;
    }
    closeNow();
  }

  function dispatchFormEvents(el) {
    el.dispatchEvent(new Event('input', { bubbles: true }));
    el.dispatchEvent(new Event('change', { bubbles: true }));
  }

  function applyAndClose() {
    if (!session) return;
    saveCurrentState();
    if (session.mode === 'scripts') {
      var table = session.table;
      var path = table.dataset.rows;
      var lastTouched = null;
      session.items.forEach(function (item) {
        var row = item.row;
        if (!row) {
          if (item.doc === '' && !item.removed) return;
          if (window.OMBAnswerEditor && typeof window.OMBAnswerEditor.addRow === 'function') {
            row = window.OMBAnswerEditor.addRow(path);
          }
        }
        if (!row) return;
        var nm = row.querySelector('input[name$=".Name"]');
        var ta = row.querySelector('textarea[name$=".Content"]');
        var ph = row.querySelector('select[name$=".Phase"]');
        var tp = row.querySelector('select[name$=".Type"]');
        var rm = row.querySelector('input[type="checkbox"][name$=".remove"]');
        if (nm) nm.value = item.name || '';
        if (ta) { ta.value = item.doc; lastTouched = ta; }
        if (ph) ph.value = item.phase;
        if (tp) tp.value = item.type;
        if (rm) rm.checked = !!item.removed;
      });
      if (lastTouched) dispatchFormEvents(lastTouched);
      updateAllRowMeta(table);
      document.dispatchEvent(new CustomEvent('omb:scripts-updated'));
    } else if (session.textarea) {
      var item = session.items[0];
      session.textarea.value = item.doc;
      dispatchFormEvents(session.textarea);
    }
    closeNow();
  }

  // Toolbar event handlers
  nameInput.addEventListener('input', function () {
    var item = activeItem();
    if (!item) return;
    item.name = nameInput.value;
    syncDirtyUI();
  });

  phaseSel.addEventListener('change', function () {
    var item = activeItem();
    if (!item) return;
    item.phase = phaseSel.value;
    syncDirtyUI();
  });

  typeSel.addEventListener('change', function () {
    var item = activeItem();
    if (!item || !cm) return;
    item.type = typeSel.value;
    item.lang = scriptTypeLang[item.type] || 'text';
    cm.setLang(item.lang);
    stInfo.textContent = scriptEncodingHint(item.type);
    syncDirtyUI();
  });

  removeBtn.addEventListener('click', function () {
    var item = activeItem();
    if (!item) return;
    item.removed = !item.removed;
    syncToolbarForActive();
    syncDirtyUI();
  });

  wrapBtn.addEventListener('click', function () {
    wrapEnabled = !wrapEnabled;
    try { localStorage.setItem(WRAP_KEY, wrapEnabled ? '1' : '0'); } catch (e) {}
    syncWrapButton();
    if (cm) cm.setWrap(wrapEnabled);
  });

  searchBtn.addEventListener('click', function () {
    if (cm) cm.openSearch();
  });

  uploadInput.addEventListener('change', function () {
    if (!uploadInput.files || !uploadInput.files.length || !session || !cm) return;
    var file = uploadInput.files[0];
    file.arrayBuffer().then(function (buf) {
      var decoded = decodeBuffer(buf);
      var text = decoded.text.replace(/\r\n?/g, '\n');
      var item = activeItem();
      if (!item) return;
      cm.setDoc(text);
      if (session.mode === 'scripts') {
        var ext = (file.name.split('.').pop() || '').toLowerCase();
        if (scriptExtType[ext]) {
          item.type = scriptExtType[ext];
          item.lang = scriptTypeLang[item.type] || 'text';
          typeSel.value = item.type;
          cm.setLang(item.lang);
          stInfo.textContent = scriptEncodingHint(item.type);
        }
      }
      syncDirtyUI();
      uploadInput.value = '';
    });
  });

  downloadBtn.addEventListener('click', function () {
    if (!session || !cm) return;
    var item = activeItem();
    if (!item) return;
    var filename = session.filename || 'script.txt';
    if (session.mode === 'scripts') {
      var ext = scriptTypeExt[item.type] || 'txt';
      filename = 'script-' + (session.active + 1) + '.' + ext;
    }
    var blob = new Blob([cm.getDoc()], { type: 'text/plain;charset=utf-8' });
    var url = URL.createObjectURL(blob);
    var a = document.createElement('a');
    a.href = url;
    a.download = filename;
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(function () { URL.revokeObjectURL(url); }, 1000);
  });

  cancelBtn.addEventListener('click', requestClose);
  applyBtn.addEventListener('click', applyAndClose);
  stayBtn.addEventListener('click', function () {
    unsavedBar.hidden = true;
    if (cm) cm.focus();
  });
  discardBtn.addEventListener('click', closeNow);

  dialog.addEventListener('cancel', function (e) {
    e.preventDefault();
    requestClose();
  });

  function openSingle(btn, textarea) {
    openerBtn = btn;
    var lang = btn.dataset.lang || 'text';
    var title = btn.dataset.title || '';
    if (!title) {
      var row = btn.closest('tr[data-row]');
      if (row) {
        var comp = row.querySelector('input[name$="Key.Component"]');
        var pass = row.querySelector('select[name$="Key.Pass"]');
        if (comp || pass) {
          title = [comp && comp.value.trim(), pass && pass.value].filter(Boolean).join(' / ') || tr('xml_component', 'XML component');
        }
      }
    }
    var doc = textarea.value || '';
    session = {
      mode: 'single',
      textarea: textarea,
      filename: btn.dataset.filename || ('script.' + (lang === 'xml' ? 'xml' : lang === 'json' ? 'json' : lang === 'shell' ? 'sh' : 'txt')),
      maxBytes: parseInt(btn.dataset.maxBytes || '0', 10) || 0,
      readOnly: textarea.readOnly || textarea.disabled,
      active: 0,
      items: [{
        doc: doc,
        origDoc: doc,
        lang: lang,
        phase: '', origPhase: '',
        type: '', origType: '',
        removed: false, origRemoved: false,
        cmState: null
      }]
    };
    titleEl.textContent = title || tr('editor_title', 'Code editor');
    dirtyChip.hidden = true;
    unsavedBar.hidden = true;
    tabsBar.hidden = true;
    dialog.showModal();
    syncToolbarForActive();
    if (ensureCM(session.items[0])) {
      cm.focus();
    }
  }

  function openScripts(btn) {
    var row = btn.closest('tr[data-row]');
    var table = btn.closest('table[data-rows]');
    if (!row || !table) return;
    openerBtn = btn;
    var rows = Array.prototype.slice.call(table.querySelectorAll('tr[data-row]'));
    var activeIdx = Math.max(0, rows.indexOf(row));

    // Populate phase select from first row so labels match server i18n.
    var firstPhase = rows[0] && rows[0].querySelector('select[name$=".Phase"]');
    var phaseLabels = {};
    phaseSel.replaceChildren();
    if (firstPhase) {
      Array.prototype.forEach.call(firstPhase.options, function (opt) {
        phaseLabels[opt.value] = opt.textContent;
        var o = document.createElement('option');
        o.value = opt.value;
        o.textContent = opt.textContent;
        phaseSel.appendChild(o);
      });
    }

    var readOnly = false;
    var items = rows.map(function (r) {
      var nm = r.querySelector('input[name$=".Name"]');
      var ta = r.querySelector('textarea[name$=".Content"]');
      var ph = r.querySelector('select[name$=".Phase"]');
      var tp = r.querySelector('select[name$=".Type"]');
      var rm = r.querySelector('input[type="checkbox"][name$=".remove"]');
      if (ta && (ta.readOnly || ta.disabled)) readOnly = true;
      var nameVal = nm ? nm.value : '';
      var val = ta ? ta.value : '';
      var phase = ph ? ph.value : 'System';
      var type = tp ? tp.value : 'Ps1';
      var removed = rm ? rm.checked : false;
      return {
        row: r,
        isNew: false,
        name: nameVal,
        origName: nameVal,
        doc: val,
        origDoc: val,
        phase: phase,
        origPhase: phase,
        type: type,
        origType: type,
        lang: scriptTypeLang[type] || 'text',
        removed: removed,
        origRemoved: removed,
        cmState: null
      };
    });

    var formTitle = document.getElementById('ed-title');
    var suffix = formTitle && formTitle.value.trim() ? ' — ' + formTitle.value.trim() : '';
    session = {
      mode: 'scripts',
      table: table,
      phaseLabels: phaseLabels,
      maxBytes: 0,
      readOnly: readOnly,
      active: activeIdx,
      items: items
    };
    titleEl.textContent = tr('scripts_title', 'Scripts') + suffix;
    dirtyChip.hidden = true;
    unsavedBar.hidden = true;
    dialog.showModal();
    renderTabs();
    syncToolbarForActive();
    if (ensureCM(session.items[activeIdx])) {
      cm.focus();
    }
  }

  function updateRowMeta(row) {
    var meta = row.querySelector('[data-script-meta]');
    var ta = row.querySelector('textarea[name$=".Content"]');
    if (!meta || !ta) return;
    var text = ta.value || '';
    if (!text) {
      meta.textContent = '';
      return;
    }
    var lines = text.split('\n').length;
    var bytes = typeof TextEncoder !== 'undefined' ? new TextEncoder().encode(text).length : text.length;
    meta.textContent = lines + ' ' + tr('lines', 'lines') + ' · ' + formatBytes(bytes);
  }

  function updateAllRowMeta(table) {
    if (!table) return;
    table.querySelectorAll('tr[data-row]').forEach(updateRowMeta);
  }

  function openPreview(btn, doc) {
    openerBtn = btn;
    var lang = btn.dataset.lang || 'text';
    var title = btn.dataset.title || tr('editor_title', 'Code editor');
    session = {
      mode: 'single',
      textarea: null,
      filename: btn.dataset.filename || ('preview.' + (lang === 'xml' ? 'xml' : lang === 'powershell' ? 'ps1' : 'txt')),
      maxBytes: 0,
      readOnly: true,
      active: 0,
      items: [{
        doc: doc || '',
        origDoc: doc || '',
        lang: lang,
        phase: '', origPhase: '',
        type: '', origType: '',
        removed: false, origRemoved: false,
        cmState: null
      }]
    };
    titleEl.textContent = title;
    dirtyChip.hidden = true;
    unsavedBar.hidden = true;
    tabsBar.hidden = true;
    dialog.showModal();
    syncToolbarForActive();
    if (ensureCM(session.items[0])) {
      cm.focus();
    }
  }

  document.addEventListener('click', function (e) {
    var pBtn = e.target.closest('[data-code-preview]');
    if (pBtn) {
      e.preventDefault();
      if (pBtn.dataset.previewSource) {
        var src = document.querySelector(pBtn.dataset.previewSource);
        if (src) openPreview(pBtn, src.value !== undefined ? src.value : (src.textContent || ''));
        return;
      }
      var keptRow = pBtn.closest('[data-kept-row]');
      var field = keptRow && keptRow.querySelector('input[name$=".Content"], input[name$=".XML"]');
      if (field) openPreview(pBtn, field.value || '');
      return;
    }
    var sBtn = e.target.closest('[data-code-editor-scripts]');
    if (sBtn) {
      e.preventDefault();
      openScripts(sBtn);
      return;
    }
    var btn = e.target.closest('[data-code-editor-open]');
    if (!btn) return;
    e.preventDefault();
    var target = null;
    if (btn.dataset.target) {
      target = document.querySelector(btn.dataset.target);
    }
    if (!target) {
      var scope = btn.closest('td, .variant, fieldset, .step');
      if (scope) target = scope.querySelector('textarea');
    }
    if (target) openSingle(btn, target);
  });

  document.addEventListener('input', function (e) {
    if (e.target && e.target.matches('textarea[name$=".Content"]')) {
      var row = e.target.closest('tr[data-row]');
      if (row) updateRowMeta(row);
    }
  });

  var scriptsTable = document.querySelector('table[data-rows="ScriptSettings.Scripts"]');
  if (scriptsTable) updateAllRowMeta(scriptsTable);
})();
