// Answer file editor: sections in place, variant blocks, list rows, tabs and
// a live summary/XML preview. The page works without this script.
(function () {
  'use strict';
  var form = document.getElementById('editor');
  if (!form) return;

  // Variant blocks: show the one whose radio is chosen.
  function syncVariants() {
    form.querySelectorAll('.variant[data-for]').forEach(function (block) {
      var checked = form.querySelector('input[type=radio][name="' + block.dataset.for + '"]:checked');
      block.hidden = !checked || checked.value !== block.dataset.value;
    });
  }

  // Sections.
  var order = Array.prototype.map.call(form.querySelectorAll('.ed-toc-item'), function (b) { return b.dataset.section; });
  var current = document.getElementById('ed-section');
  function show(id) {
    if (order.indexOf(id) < 0) return;
    current.value = id;
    form.querySelectorAll('.ed-section').forEach(function (s) { s.hidden = s.dataset.section !== id; });
    form.querySelectorAll('.ed-toc-item').forEach(function (b) {
      var on = b.dataset.section === id;
      b.classList.toggle('on', on);
      if (on) b.setAttribute('aria-current', 'true'); else b.removeAttribute('aria-current');
    });
    var main = form.querySelector('.ed-main');
    if (main && main.getBoundingClientRect().top < 0) main.scrollIntoView({ block: 'start' });
  }
  form.querySelectorAll('.ed-toc-item').forEach(function (b) {
    b.addEventListener('click', function (e) { e.preventDefault(); show(b.dataset.section); });
  });

  // Step sub-tabs (Main / More).
  function showSubtab(group, tab) {
    var bar = form.querySelector('[data-subtabs="' + group + '"]');
    if (!bar) return;
    bar.querySelectorAll('[data-subtab]').forEach(function (b) {
      var on = b.dataset.subtab === tab;
      b.classList.toggle('on', on);
      b.setAttribute('aria-selected', on ? 'true' : 'false');
    });
    ['main', 'more'].forEach(function (key) {
      var panel = form.querySelector('[data-subpanel="' + group + ':' + key + '"]');
      if (panel) panel.hidden = key !== tab;
    });
  }
  form.querySelectorAll('[data-subtabs]').forEach(function (bar) {
    var group = bar.dataset.subtabs;
    bar.querySelectorAll('[data-subtab]').forEach(function (b) {
      b.addEventListener('click', function () { showSubtab(group, b.dataset.subtab); });
    });
    showSubtab(group, 'main');
  });

  // Browsers can leave a partly visible control at the edge of a scrollport.
  form.addEventListener('focusin', function (e) {
    var scroller = e.target.closest('.ed-table-wrap');
    if (!scroller || scroller.scrollWidth <= scroller.clientWidth) return;
    var control = e.target.matches('[data-script-file]') ? e.target.parentElement : e.target;
    var bounds = control.getBoundingClientRect();
    var style = getComputedStyle(scroller);
    var left = scroller.getBoundingClientRect().left + scroller.clientLeft;
    var right = left + scroller.clientWidth;
    left += parseFloat(style.paddingLeft);
    right -= parseFloat(style.paddingRight);
    if (bounds.left < left) scroller.scrollLeft += bounds.left - left;
    else if (bounds.right > right) scroller.scrollLeft += bounds.right - right;
  });

  // Scripts & custom components empty state & undo helpers.
  var scriptsPath = 'ScriptSettings.Scripts';
  var scriptsTable = form.querySelector('table[data-rows="' + scriptsPath + '"]');
  var scriptsUndoBar = document.getElementById('ed-scripts-undo');
  var deletedScript = null;

  var componentsPath = 'Components';
  var componentsTable = form.querySelector('table[data-rows="' + componentsPath + '"]');
  var componentsUndoBar = document.getElementById('ed-components-undo');
  var deletedComponent = null;

  var deletedKept = {};

  function clearScriptsUndo() {
    deletedScript = null;
    if (scriptsUndoBar) scriptsUndoBar.hidden = true;
  }

  function clearComponentsUndo() {
    deletedComponent = null;
    if (componentsUndoBar) componentsUndoBar.hidden = true;
  }

  function syncScriptsEmptyState() {
    if (!scriptsTable) return;
    var hasRows = scriptsTable.querySelectorAll('tr[data-row]').length > 0;
    var emptyEl = form.querySelector('[data-scripts-empty]');
    var barEl = form.querySelector('[data-scripts-bar]');
    var wrapEl = form.querySelector('[data-scripts-table-wrap]');
    var addEl = form.querySelector('[data-scripts-add]');
    if (emptyEl) emptyEl.hidden = hasRows;
    if (barEl) barEl.hidden = !hasRows;
    if (wrapEl) wrapEl.hidden = !hasRows;
    if (addEl) addEl.hidden = !hasRows;
  }

  function syncComponentsEmptyState() {
    if (!componentsTable) return;
    var hasRows = componentsTable.querySelectorAll('tr[data-row]').length > 0;
    var emptyEl = form.querySelector('[data-components-empty]');
    var hintEl = form.querySelector('[data-components-hint]');
    var wrapEl = form.querySelector('[data-components-table-wrap]');
    var addEl = form.querySelector('[data-components-add]');
    if (emptyEl) emptyEl.hidden = hasRows;
    if (hintEl) hintEl.hidden = !hasRows;
    if (wrapEl) wrapEl.hidden = !hasRows;
    if (addEl) addEl.hidden = !hasRows;
  }

  function syncKeptBlock(kind) {
    var block = form.querySelector('[data-kept-block="' + kind + '"]');
    if (!block) return;
    var count = block.querySelectorAll('[data-kept-row]').length;
    var badge = block.querySelector('[data-kept-count]');
    if (badge) badge.textContent = String(count);
    block.hidden = count === 0;
  }

  // New list rows: copy template or last row with the next number, emptied.
  function addRow(path) {
    var table = form.querySelector('table[data-rows="' + path + '"]');
    if (!table) return null;
    var rows = table.querySelectorAll('tr[data-row]');
    var tpl = form.querySelector('template[data-row-template="' + path + '"]');
    var source = (tpl && tpl.content && tpl.content.firstElementChild) ? tpl.content.firstElementChild : rows[rows.length - 1];
    if (!source) return null;
    var prefix = path + '.';
    var max = -1;
    table.querySelectorAll('[name^="' + prefix + '"]').forEach(function (el) {
      var n = parseInt(el.name.slice(prefix.length), 10);
      if (n > max) max = n;
    });
    var row = source.cloneNode(true);
    row.querySelectorAll('[name]').forEach(function (el) {
      var rest = el.name.slice(prefix.length);
      el.name = prefix + (max + 1) + rest.slice(rest.indexOf('.'));
      if (el.type === 'checkbox') el.checked = false;
      else if (el.tagName === 'SELECT') el.selectedIndex = 0;
      else el.value = '';
    });
    row.querySelectorAll('[data-loaded],[data-script-meta],[data-ps-badge]').forEach(function (el) { el.textContent = ''; });
    row.querySelectorAll('[data-ps-row-update],[data-ps-row-save]').forEach(function (el) { el.hidden = true; });
    row.querySelectorAll('input[type=file]').forEach(function (el) { el.value = ''; });
    row.querySelectorAll('[data-nojs]').forEach(function (el) { el.hidden = true; });
    row.querySelectorAll('[data-jsonly]').forEach(function (el) { el.hidden = false; });
    var parent = (rows.length > 0 && rows[rows.length - 1].parentNode) ? rows[rows.length - 1].parentNode : (table.tBodies[0] || table);
    parent.appendChild(row);
    if (path === scriptsPath) {
      clearScriptsUndo();
      syncScriptsEmptyState();
    } else if (path === componentsPath) {
      clearComponentsUndo();
      syncComponentsEmptyState();
    }
    return row;
  }
  form.querySelectorAll('[data-add]').forEach(function (b) {
    b.addEventListener('click', function (e) {
      var row = addRow(b.dataset.add);
      if (!row) return;
      e.preventDefault();
      var first = row.querySelector('input,textarea');
      if (first) first.focus();
    });
  });

  form.addEventListener('click', function (e) {
    var delBtn = e.target.closest('[data-script-delete]');
    if (delBtn && scriptsTable) {
      var row = delBtn.closest('tr[data-row]');
      if (!row) return;
      var nameIn = row.querySelector('input[name$=".Name"]');
      var contentIn = row.querySelector('textarea[name$=".Content"]');
      var nameVal = nameIn ? nameIn.value.trim() : '';
      var contentVal = contentIn ? contentIn.value.trim() : '';
      var parent = row.parentNode;
      var nextSibling = row.nextSibling;
      row.remove();
      if (scriptsUndoBar && (nameVal || contentVal)) {
        deletedScript = { row: row, parent: parent, nextSibling: nextSibling };
        var txt = scriptsUndoBar.querySelector('[data-undo-text]');
        if (txt) {
          var namedTpl = scriptsUndoBar.dataset.removedNamed || '%s';
          var unnamedTpl = scriptsUndoBar.dataset.removedUnnamed || '';
          txt.textContent = nameVal ? namedTpl.replace('%s', nameVal) : unnamedTpl;
        }
        scriptsUndoBar.hidden = false;
      } else {
        clearScriptsUndo();
      }
      syncScriptsEmptyState();
      document.dispatchEvent(new CustomEvent('omb:scripts-updated'));
      schedule();
      return;
    }
    var undoBtn = e.target.closest('[data-scripts-undo]');
    if (undoBtn && deletedScript) {
      if (deletedScript.nextSibling && deletedScript.nextSibling.parentNode === deletedScript.parent) {
        deletedScript.parent.insertBefore(deletedScript.row, deletedScript.nextSibling);
      } else if (deletedScript.parent) {
        deletedScript.parent.appendChild(deletedScript.row);
      }
      clearScriptsUndo();
      syncScriptsEmptyState();
      document.dispatchEvent(new CustomEvent('omb:scripts-updated'));
      schedule();
      return;
    }
    var compDelBtn = e.target.closest('[data-component-delete]');
    if (compDelBtn && componentsTable) {
      var compRow = compDelBtn.closest('tr[data-row]');
      if (!compRow) return;
      var compIn = compRow.querySelector('input[name$=".Key.Component"]');
      var valIn = compRow.querySelector('textarea[name$=".Value"]');
      var compName = compIn ? compIn.value.trim() : '';
      var compVal = valIn ? valIn.value.trim() : '';
      var compParent = compRow.parentNode;
      var compNext = compRow.nextSibling;
      compRow.remove();
      if (componentsUndoBar && (compName || compVal)) {
        deletedComponent = { row: compRow, parent: compParent, nextSibling: compNext };
        var cTxt = componentsUndoBar.querySelector('[data-undo-text]');
        if (cTxt) {
          var cNamedTpl = componentsUndoBar.dataset.removedNamed || '%s';
          var cUnnamedTpl = componentsUndoBar.dataset.removedUnnamed || '';
          cTxt.textContent = compName ? cNamedTpl.replace('%s', compName) : cUnnamedTpl;
        }
        componentsUndoBar.hidden = false;
      } else {
        clearComponentsUndo();
      }
      syncComponentsEmptyState();
      schedule();
      return;
    }
    var compUndoBtn = e.target.closest('[data-components-undo]');
    if (compUndoBtn && deletedComponent) {
      if (deletedComponent.nextSibling && deletedComponent.nextSibling.parentNode === deletedComponent.parent) {
        deletedComponent.parent.insertBefore(deletedComponent.row, deletedComponent.nextSibling);
      } else if (deletedComponent.parent) {
        deletedComponent.parent.appendChild(deletedComponent.row);
      }
      clearComponentsUndo();
      syncComponentsEmptyState();
      schedule();
      return;
    }
    var keptDelBtn = e.target.closest('[data-kept-delete]');
    if (keptDelBtn) {
      var keptRow = keptDelBtn.closest('[data-kept-row]');
      var keptBlock = keptDelBtn.closest('[data-kept-block]');
      if (!keptRow || !keptBlock) return;
      var kind = keptBlock.dataset.keptBlock;
      deletedKept[kind] = { row: keptRow, parent: keptRow.parentNode, nextSibling: keptRow.nextSibling };
      keptRow.remove();
      var kUndoBar = form.querySelector('[data-kept-undo="' + kind + '"]');
      if (kUndoBar) {
        var kTxt = kUndoBar.querySelector('[data-undo-text]');
        if (kTxt) {
          var kTpl = kUndoBar.dataset.removedNamed || '%s';
          kTxt.textContent = kTpl.replace('%s', keptDelBtn.dataset.keptLabel || '');
        }
        kUndoBar.hidden = false;
      }
      syncKeptBlock(kind);
      schedule();
      return;
    }
    var keptRestoreBtn = e.target.closest('[data-kept-restore]');
    if (keptRestoreBtn) {
      var rKind = keptRestoreBtn.dataset.keptRestore;
      var saved = deletedKept[rKind];
      if (!saved) return;
      if (saved.nextSibling && saved.nextSibling.parentNode === saved.parent) {
        saved.parent.insertBefore(saved.row, saved.nextSibling);
      } else if (saved.parent) {
        saved.parent.appendChild(saved.row);
      }
      delete deletedKept[rKind];
      var rUndoBar = form.querySelector('[data-kept-undo="' + rKind + '"]');
      if (rUndoBar) rUndoBar.hidden = true;
      syncKeptBlock(rKind);
      schedule();
    }
  });

  document.addEventListener('omb:scripts-updated', function () {
    if (!scriptsTable) return;
    var removedAny = false;
    scriptsTable.querySelectorAll('tr[data-row]').forEach(function (row) {
      var rm = row.querySelector('input[type="checkbox"][name$=".remove"]');
      if (rm && rm.checked) {
        row.remove();
        removedAny = true;
      }
    });
    syncScriptsEmptyState();
    if (removedAny) schedule();
  });

  // Script files: the encoding by the byte order mark, else UTF-8 if the
  // bytes are valid UTF-8, else Windows-1251; the type by the extension.
  var scriptTypes = { ps1: 'Ps1', cmd: 'Cmd', bat: 'Cmd', reg: 'Reg', vbs: 'Vbs' };
  function decodeScript(buffer) {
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
  function fillScript(row, file, decoded) {
    var nameIn = row.querySelector('input[name$=".Name"]');
    var content = row.querySelector('textarea[name$=".Content"]');
    var type = row.querySelector('select[name$=".Type"]');
    if (nameIn && !nameIn.value.trim()) nameIn.value = (file.name || '').replace(/\.[^.]+$/, '');
    content.value = decoded.text.replace(/\r\n?/g, '\n');
    var ext = (file.name.split('.').pop() || '').toLowerCase();
    if (scriptTypes[ext]) type.value = scriptTypes[ext];
    var note = row.querySelector('[data-loaded]');
    if (note) note.textContent = file.name + ' · ' + decoded.encoding;
    document.dispatchEvent(new CustomEvent('omb:scripts-updated'));
  }
  form.addEventListener('change', function (e) {
    var input = e.target;
    if (input.matches('[data-script-file-empty]') && input.files.length) {
      var emptyFiles = Array.prototype.slice.call(input.files);
      Promise.all(emptyFiles.map(function (f) { return f.arrayBuffer(); })).then(function (buffers) {
        buffers.forEach(function (buffer, i) {
          var target = addRow(scriptsPath);
          if (target) fillScript(target, emptyFiles[i], decodeScript(buffer));
        });
        input.value = '';
        syncScriptsEmptyState();
        schedule();
      });
      return;
    }
    if (!input.matches('[data-script-file]') || !input.files.length) return;
    var row = input.closest('tr[data-row]');
    var path = row.closest('table[data-rows]').dataset.rows;
    var files = Array.prototype.slice.call(input.files);
    Promise.all(files.map(function (f) { return f.arrayBuffer(); })).then(function (buffers) {
      buffers.forEach(function (buffer, i) {
        var target = row;
        if (i > 0 || row.querySelector('textarea[name$=".Content"]').value.trim() !== '' && row.querySelector('[data-loaded]').textContent === '') {
          target = addRow(path);
        }
        fillScript(target, files[i], decodeScript(buffer));
      });
      input.value = '';
      schedule();
    });
  });

  // Tabs of the side panel.
  var panel = form.querySelector('.ed-panel');
  function tab(name) {
    panel.querySelectorAll('[data-tab]').forEach(function (b) { b.classList.toggle('on', b.dataset.tab === name); b.setAttribute('aria-selected', b.dataset.tab === name); });
    panel.querySelectorAll('[data-panel]').forEach(function (p) { p.hidden = p.dataset.panel !== name; });
  }
  panel.querySelectorAll('[data-tab]').forEach(function (b) { b.addEventListener('click', function () { tab(b.dataset.tab); }); });
  tab('summary');

  // Live preview.
  var xml = document.getElementById('ed-xml');
  var timer = null, seq = 0;
  function text(el, s) { el.textContent = s; }
  function li(label, value, danger) {
    var item = document.createElement('li');
    if (label !== null) {
      var k = document.createElement('span'); k.className = 'k'; k.textContent = label; item.appendChild(k);
    }
    var v = document.createElement('span'); v.textContent = value; if (danger) v.className = 'ed-danger'; item.appendChild(v);
    return item;
  }
  function render(data) {
    var error = document.getElementById('ed-error');
    error.hidden = !data.error; text(error, data.error || '');
    var summary = document.getElementById('ed-summary');
    summary.replaceChildren.apply(summary, (data.summary || []).map(function (l) { return li(l.Label, l.Text, l.Danger); }));
    var questions = document.getElementById('ed-questions');
    var warnings = data.warnings || [];
    if (warnings.length) questions.replaceChildren.apply(questions, warnings.map(function (w) { return li(null, w.Text, false); }));
    else { var none = document.createElement('li'); none.className = 'muted'; none.textContent = form.dataset.noquestions; questions.replaceChildren(none); }
    text(document.getElementById('ed-qcount'), String(warnings.length));
    document.getElementById('ed-wipes').hidden = !data.wipes;
    if (data.xml && xml) {
      xml.textContent = data.xml;
    }
    Object.keys(data.marks || {}).forEach(function (id) {
      var m = data.marks[id], el = form.querySelector('[data-mark="' + id + '"]');
      if (el) {
        el.classList.toggle('bad', m.questions > 0);
        el.classList.toggle('chg', !m.questions && !!m.mark);
        el.textContent = m.questions > 0 ? m.questions + ' ' + form.dataset.questions : (m.mark === 'changed' ? form.dataset.changed : (m.mark || ''));
      }
      var subCnt = form.querySelector('[data-subtab-count="' + id + '"]');
      if (subCnt) {
        var n = m.more || 0;
        subCnt.textContent = n > 0 ? String(n) : '';
        subCnt.hidden = n === 0;
      }
    });
  }
  function preview() {
    var body = new URLSearchParams(new FormData(form));
    body.set('do', 'preview');
    var mine = ++seq;
    fetch(form.dataset.preview, { method: 'POST', body: body, credentials: 'same-origin', headers: { 'Accept': 'application/json' } })
      .then(function (r) { return r.ok ? r.json() : null; })
      .then(function (data) { if (data && mine === seq) render(data); })
      .catch(function () {});
  }
  var updateSaveBtn = form.querySelector('button[name="save_mode"][value="update"]');
  var initialEditorSnap = null;
  function captureEditorSnap() {
    var fd = new FormData(form);
    var pairs = [];
    fd.forEach(function (v, k) {
      if (k === 'csrf' || k === 'do' || k === 'save_mode') return;
      pairs.push(k + '=' + String(v));
    });
    return pairs.join('\n');
  }
  function syncEditorSave() {
    if (!updateSaveBtn || initialEditorSnap === null) return;
    updateSaveBtn.disabled = captureEditorSnap() === initialEditorSnap;
  }
  function schedule() { syncEditorSave(); clearTimeout(timer); timer = setTimeout(preview, 400); }
  form.addEventListener('input', schedule);
  form.addEventListener('change', function (e) { if (e.target.matches('[data-variant]')) syncVariants(); schedule(); });
  document.addEventListener('omb:scripts-updated', syncEditorSave);
  form.querySelectorAll('[data-nojs]').forEach(function (el) { el.hidden = true; });
  form.querySelectorAll('[data-jsonly]').forEach(function (el) { el.hidden = false; });
  syncScriptsEmptyState();
  syncComponentsEmptyState();
  window.OMBAnswerEditor = { addRow: addRow, decodeScript: decodeScript };
  syncVariants();
  initialEditorSnap = captureEditorSnap();
  syncEditorSave();
})();
