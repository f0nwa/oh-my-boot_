(function () {
  var dlg = document.getElementById('script-history-dialog');
  if (!dlg) return;

  var titleEl = document.getElementById('sh-title');
  var subEl = document.getElementById('sh-sub');
  var tabsEl = document.getElementById('sh-tabs');
  var errEl = document.getElementById('sh-error');
  var bodyEl = document.getElementById('sh-body');

  function tr(key) {
    return dlg.getAttribute('data-t-' + key) || '';
  }

  function esc(s) {
    return String(s == null ? '' : s)
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;');
  }

  var state = {
    kind: '',
    id: 0,
    data: null,
    tab: 'revisions',
    selectedVer: 0,
    detail: null,
    mode: 'diff',
    compare: 'prev',
    confirmRestore: false,
    busy: false,
    syncChecks: {}
  };

  function showError(msg) {
    if (!msg) {
      errEl.hidden = true;
      errEl.textContent = '';
      return;
    }
    errEl.textContent = msg;
    errEl.hidden = false;
  }

  function kindChipHTML(r) {
    if (r.current) return '<span class="chip chip-ok">' + esc(tr('cur')) + '</span>';
    if (r.kind === 'created') return '<span class="chip">' + esc(tr('created')) + '</span>';
    if (r.kind === 'metadata') return '<span class="chip">' + esc(tr('metadata')) + '</span>';
    if (r.kind === 'synced') return '<span class="chip chip-accent">' + esc(tr('synced')) + '</span>';
    if (r.kind === 'restored') {
      var rf = r.restored_from_version ? ' v' + r.restored_from_version : '';
      return '<span class="chip chip-accent">' + esc(tr('restored') + rf) + '</span>';
    }
    return '<span class="chip">' + esc(tr('edited')) + '</span>';
  }

  function closeDialog() {
    if (dlg.open) dlg.close();
  }

  // Close on backdrop click (pointerdown + pointerup outside dialog rect).
  var pointerDownOutside = false;
  dlg.addEventListener('pointerdown', function (e) {
    var rect = dlg.getBoundingClientRect();
    pointerDownOutside = e.clientX < rect.left || e.clientX > rect.right || e.clientY < rect.top || e.clientY > rect.bottom;
  });
  dlg.addEventListener('pointerup', function (e) {
    if (!pointerDownOutside) return;
    pointerDownOutside = false;
    var rect = dlg.getBoundingClientRect();
    var out = e.clientX < rect.left || e.clientX > rect.right || e.clientY < rect.top || e.clientY > rect.bottom;
    if (out) closeDialog();
  });

  dlg.querySelectorAll('[data-close-dialog]').forEach(function (btn) {
    btn.addEventListener('click', closeDialog);
  });

  function openHistory(kind, id) {
    state.kind = kind;
    state.id = Number(id) || 0;
    state.data = null;
    state.tab = 'revisions';
    state.selectedVer = 0;
    state.detail = null;
    state.mode = 'diff';
    state.compare = 'prev';
    state.confirmRestore = false;
    state.busy = false;
    state.syncChecks = {};
    showError('');
    titleEl.textContent = tr('history');
    subEl.textContent = tr('loading');
    tabsEl.hidden = true;
    bodyEl.innerHTML = '<div class="sh-loading muted">' + esc(tr('loading')) + '</div>';
    if (!dlg.open) dlg.showModal();
    loadList();
  }

  function loadList() {
    fetch('/script-revisions/' + encodeURIComponent(state.kind) + '/' + state.id, {
      headers: { 'Accept': 'application/json' },
      credentials: 'same-origin'
    })
      .then(function (res) { return res.json().then(function (j) { return { ok: res.ok, json: j }; }); })
      .then(function (r) {
        if (!r.ok || !r.json.ok) {
          showError((r.json && r.json.detail) || tr('load-err'));
          bodyEl.innerHTML = '';
          return;
        }
        state.data = r.json;
        var d = state.data;
        titleEl.innerHTML = esc(tr('history')) + ' · ' + esc(d.title) +
          ' <span class="chip">' + esc(d.badge) + '</span>' +
          ' <span class="chip mono">#' + esc(d.entity_id) + '</span>';
        subEl.textContent = '';

        // Init default sync checks.
        if (Array.isArray(d.sync_batches)) {
          d.sync_batches.forEach(function (b) {
            state.syncChecks[b.id] = {};
            (b.targets || []).forEach(function (t) {
              state.syncChecks[b.id][t.key] = !!t.default_check;
            });
          });
        }

        if (Array.isArray(d.revisions) && d.revisions.length > 0) {
          state.selectedVer = d.revisions[0].version;
          renderTabs();
          renderBody();
          loadDetail();
        } else {
          renderTabs();
          bodyEl.innerHTML = '<div class="sh-loading muted">' + esc(tr('no-diff')) + '</div>';
        }
      })
      .catch(function () {
        showError(tr('load-err'));
        bodyEl.innerHTML = '';
      });
  }

  function loadDetail() {
    if (!state.selectedVer) return;
    var pane = bodyEl.querySelector('.sh-detail');
    if (pane) {
      if (!pane.innerHTML.trim()) {
        pane.innerHTML = '<div class="sh-loading muted">' + esc(tr('loading')) + '</div>';
      } else {
        pane.classList.add('is-loading');
      }
    }
    var url = '/script-revisions/' + encodeURIComponent(state.kind) + '/' + state.id + '/' + state.selectedVer +
      '?mode=' + encodeURIComponent(state.mode) + '&compare=' + encodeURIComponent(state.compare);
    fetch(url, {
      headers: { 'Accept': 'application/json' },
      credentials: 'same-origin'
    })
      .then(function (res) { return res.json().then(function (j) { return { ok: res.ok, json: j }; }); })
      .then(function (r) {
        if (pane) pane.classList.remove('is-loading');
        if (!r.ok || !r.json.ok) {
          showError((r.json && r.json.detail) || tr('load-err'));
          return;
        }
        state.detail = r.json;
        renderDetail();
      })
      .catch(function () {
        if (pane) pane.classList.remove('is-loading');
        showError(tr('load-err'));
      });
  }

  function renderTabs() {
    var d = state.data;
    if (!d || !Array.isArray(d.sync_batches) || d.sync_batches.length === 0) {
      tabsEl.hidden = true;
      tabsEl.innerHTML = '';
      return;
    }
    tabsEl.hidden = false;
    tabsEl.innerHTML =
      '<button type="button" class="sh-tab' + (state.tab === 'revisions' ? ' active' : '') + '" data-sh-tab="revisions">' +
        esc(tr('tab-revs')) + ' <span class="tab-count">' + d.revisions.length + '</span>' +
      '</button>' +
      '<button type="button" class="sh-tab' + (state.tab === 'sync' ? ' active' : '') + '" data-sh-tab="sync">' +
        esc(tr('tab-sync')) + ' <span class="tab-count">' + d.sync_batches.length + '</span>' +
      '</button>';
    tabsEl.querySelectorAll('[data-sh-tab]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        state.tab = btn.getAttribute('data-sh-tab');
        state.confirmRestore = false;
        showError('');
        renderTabs();
        renderBody();
        if (state.tab === 'revisions') renderDetail();
      });
    });
  }

  function renderBody() {
    var d = state.data;
    if (!d) return;
    if (state.tab === 'sync') {
      renderSyncPanel();
      return;
    }
    var listHTML = d.revisions.map(function (r) {
      var actor = r.actor_name || tr('no-actor');
      var active = r.version === state.selectedVer ? ' active' : '';
      return '<button type="button" class="sh-rev-item' + active + '" data-sh-ver="' + r.version + '">' +
        '<div class="sh-rev-top"><span class="sh-rev-ver mono">v' + r.version + '</span>' + kindChipHTML(r) + '</div>' +
        '<div class="sh-rev-meta"><span>' + esc(r.changed_at_display) + '</span><span>·</span><span>' + esc(actor) + '</span></div>' +
        (r.note ? '<div class="sh-rev-note">' + esc(r.note) + '</div>' : '') +
      '</button>';
    }).join('');
    bodyEl.innerHTML = '<div class="sh-grid"><div class="sh-list">' + listHTML + '</div><div class="sh-detail"></div></div>';
    bodyEl.querySelectorAll('[data-sh-ver]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        state.selectedVer = Number(btn.getAttribute('data-sh-ver'));
        state.confirmRestore = false;
        showError('');
        bodyEl.querySelectorAll('.sh-rev-item').forEach(function (x) { x.classList.remove('active'); });
        btn.classList.add('active');
        loadDetail();
      });
    });
  }

  function renderDiffContent(det) {
    if (det.kind === 'metadata') {
      var rows = (det.meta_changes || []).map(function (c) {
        return '<dt>' + esc(c.label) + '</dt><dd>' + esc(c.old || '—') + ' → ' + esc(c.new || '—') + '</dd>';
      }).join('');
      return '<div class="sh-meta-box"><p class="muted">' + esc(tr('meta-only')) + '</p>' +
        (rows ? '<dl class="sh-meta-kv">' + rows + '</dl>' : '') + '</div>';
    }
    var lines = det.lines || [];
    if (lines.length === 0) {
      return '<div class="sh-loading muted">' + esc(tr('no-diff')) + '</div>';
    }
    var isFull = det.mode === 'full';
    var rowsHTML = lines.map(function (l) {
      if (l.type === 'hunk') {
        return '<tr class="sh-diff-hunk"><td class="sh-ln"></td><td class="sh-ln"></td><td class="sh-sgn"></td><td>' + esc(l.text) + '</td></tr>';
      }
      var cls = l.type === 'add' ? 'sh-diff-add' : (l.type === 'del' ? 'sh-diff-del' : 'sh-diff-ctx');
      var sgn = l.type === 'add' ? '+' : (l.type === 'del' ? '−' : ' ');
      if (isFull) {
        return '<tr class="' + cls + '"><td class="sh-ln">' + (l.new_line || '') + '</td><td>' + esc(l.text) + '</td></tr>';
      }
      return '<tr class="' + cls + '"><td class="sh-ln">' + (l.old_line || '') + '</td><td class="sh-ln">' + (l.new_line || '') + '</td><td class="sh-sgn">' + sgn + '</td><td>' + esc(l.text) + '</td></tr>';
    }).join('');
    return '<div class="sh-diff-wrap"><table class="sh-diff-table"><tbody>' + rowsHTML + '</tbody></table></div>';
  }

  function renderDetail() {
    var pane = bodyEl.querySelector('.sh-detail');
    var det = state.detail;
    var d = state.data;
    if (!pane || !det || !d) return;

    var canRestore = !!d.can_restore && !det.current && !det.virtual;
    var showModeControls = det.kind !== 'metadata' && det.kind !== 'created' && !det.virtual;
    var actor = det.actor_name || tr('no-actor');

    var controlsHTML = '';
    if (showModeControls) {
      controlsHTML =
        '<div class="sh-seg">' +
          '<button type="button" data-sh-mode="diff"' + (state.mode === 'diff' ? ' class="active"' : '') + '>' + esc(tr('diff')) + '</button>' +
          '<button type="button" data-sh-mode="full"' + (state.mode === 'full' ? ' class="active"' : '') + '>' + esc(tr('full')) + '</button>' +
        '</div>';
      if (state.mode === 'diff' && !det.current) {
        controlsHTML +=
          '<select class="sh-cmp-sel" id="sh-cmp-sel">' +
            '<option value="prev"' + (state.compare === 'prev' ? ' selected' : '') + '>' + esc(tr('cmp-prev')) + '</option>' +
            '<option value="current"' + (state.compare === 'current' ? ' selected' : '') + '>' + esc(tr('cmp-cur')) + ' (v' + esc(det.latest_version) + ')</option>' +
          '</select>';
      }
    }

    function buildFooterHTML() {
      if (state.confirmRestore && canRestore) {
        return '<div class="sh-restore-warn">' +
          '<p>' + esc(tr('restore-confirm')) + '</p>' +
          '<div class="sh-restore-actions">' +
            '<button type="button" class="btn btn-sm" id="sh-cancel-restore"' + (state.busy ? ' disabled' : '') + '>' + esc(tr('cancel')) + '</button>' +
            '<button type="button" class="btn btn-sm btn-primary" id="sh-do-restore"' + (state.busy ? ' disabled' : '') + '>' + esc(state.busy ? tr('restoring') : tr('confirm-btn')) + '</button>' +
          '</div>' +
        '</div>';
      }
      return '<div class="sh-restore-bar">' +
        '<span class="muted sh-keep-hint">' + esc(tr('keep-hint')) + '</span>' +
        (canRestore ? '<button type="button" class="btn btn-primary" id="sh-ask-restore">' + esc(tr('restore-btn')) + ' v' + det.version + '</button>' : '') +
      '</div>';
    }

    function bindFooter() {
      var askBtn = document.getElementById('sh-ask-restore');
      if (askBtn) {
        askBtn.addEventListener('click', function () {
          state.confirmRestore = true;
          updateFooter();
        });
      }
      var cancelBtn = document.getElementById('sh-cancel-restore');
      if (cancelBtn) {
        cancelBtn.addEventListener('click', function () {
          state.confirmRestore = false;
          updateFooter();
        });
      }
      var doBtn = document.getElementById('sh-do-restore');
      if (doBtn) {
        doBtn.addEventListener('click', performRestore);
      }
    }

    function updateFooter() {
      var slot = pane.querySelector('.sh-footer-slot');
      if (!slot) return;
      slot.innerHTML = buildFooterHTML();
      bindFooter();
    }

    pane.innerHTML =
      '<div class="sh-detail-bar">' +
        '<div class="sh-detail-info">' +
          '<div class="sh-detail-title"><span class="mono">v' + det.version + '</span>' + kindChipHTML(det) +
          (det.short_sha ? '<span class="chip mono">' + esc(det.short_sha) + '</span>' : '') + '</div>' +
          '<div class="sh-rev-meta"><span>' + esc(det.changed_at_display) + '</span><span>·</span><span>' + esc(actor) + '</span>' +
          (det.note ? '<span>·</span><span>' + esc(det.note) + '</span>' : '') + '</div>' +
        '</div>' +
        '<div class="sh-detail-controls">' + controlsHTML + '</div>' +
      '</div>' +
      renderDiffContent(det) +
      '<div class="sh-footer-slot">' + buildFooterHTML() + '</div>';

    pane.querySelectorAll('[data-sh-mode]').forEach(function (b) {
      b.addEventListener('click', function () {
        state.mode = b.getAttribute('data-sh-mode');
        loadDetail();
      });
    });
    var cmpSel = document.getElementById('sh-cmp-sel');
    if (cmpSel) {
      cmpSel.addEventListener('change', function () {
        state.compare = cmpSel.value;
        loadDetail();
      });
    }
    bindFooter();
  }

  function performRestore() {
    if (state.busy) return;
    state.busy = true;
    showError('');
    renderDetail();
    var body = new URLSearchParams();
    body.set('csrf', dlg.getAttribute('data-csrf') || '');
    body.set('version', String(state.selectedVer));
    fetch('/script-revisions/' + encodeURIComponent(state.kind) + '/' + state.id + '/restore', {
      method: 'POST',
      headers: { 'Content-Type': 'application/x-www-form-urlencoded', 'Accept': 'application/json' },
      credentials: 'same-origin',
      body: body.toString()
    })
      .then(function (res) { return res.json().then(function (j) { return { ok: res.ok, json: j }; }); })
      .then(function (r) {
        state.busy = false;
        if (!r.ok || !r.json.ok) {
          state.confirmRestore = false;
          showError((r.json && r.json.detail) || tr('load-err'));
          renderDetail();
          return;
        }
        var u = new URL(window.location.href);
        if (r.json.message) u.searchParams.set('message', r.json.message);
        window.location.href = u.toString();
      })
      .catch(function () {
        state.busy = false;
        state.confirmRestore = false;
        showError(tr('load-err'));
        renderDetail();
      });
  }

  function renderSyncPanel() {
    var d = state.data;
    if (!d) return;
    var cardsHTML = (d.sync_batches || []).map(function (b) {
      var checks = state.syncChecks[b.id] || {};
      var checkedCount = 0;
      var rowsHTML = (b.targets || []).map(function (t) {
        var isChecked = !!checks[t.key];
        if (isChecked) checkedCount++;
        var disabled = !d.can_restore || !t.can_rollback ? ' disabled' : '';
        var rowCls = 'sh-sync-row' + (t.modified_after ? ' is-modified' : '');
        var badge = t.modified_after
          ? '<span class="chip chip-accent">' + esc(tr('sync-mod')) + '</span>'
          : '<span class="chip chip-ok">' + esc(tr('sync-clean')) + '</span>';
        var sub = !t.can_rollback
          ? tr('sync-no-prev')
          : (t.modified_after
              ? (t.modified_at ? esc(t.modified_at) + (t.modified_by ? ' (' + esc(t.modified_by) + ')' : '') + ' · ' : '') + esc(tr('sync-mod-hint'))
              : esc(tr('sync-clean-hint')));
        return '<label class="' + rowCls + '">' +
          '<input type="checkbox" data-sh-sync-batch="' + b.id + '" data-sh-sync-key="' + esc(t.key) + '"' + (isChecked ? ' checked' : '') + disabled + '>' +
          '<div class="sh-sync-row-body">' +
            '<div class="sh-sync-row-title"><span>' + esc(t.title) + '</span>' +
              (t.can_rollback ? '<span class="chip mono">v' + t.sync_version + ' → v' + t.prev_version + '</span>' : '') +
              badge +
            '</div>' +
            '<div class="sh-sync-row-sub">' + sub + '</div>' +
          '</div>' +
        '</label>';
      }).join('');

      var actionHTML = d.can_restore
        ? '<div class="sh-sync-foot"><button type="button" class="btn btn-primary" data-sh-sync-rollback="' + b.id + '"' + (checkedCount === 0 || state.busy ? ' disabled' : '') + '>' + esc(tr('sync-btn')) + ' (' + checkedCount + ')</button></div>'
        : '';

      return '<div class="sh-sync-card">' +
        '<div class="sh-sync-head">' +
          '<div><strong>' + esc(tr('sync-batch')) + ' #' + b.id + '</strong>' +
            (b.post_script_version ? ' <span class="chip mono">' + esc(tr('sync-ver')) + ' v' + b.post_script_version + '</span>' : '') +
            ' <span class="muted sh-sync-meta">' + esc(b.created_at_display) + (b.actor_name ? ' · ' + esc(b.actor_name) : '') + '</span>' +
            (b.rolled_back_at ? ' <span class="chip">' + esc(tr('sync-rolled')) + ': ' + esc(b.rolled_back_at) + '</span>' : '') +
          '</div>' +
          '<span class="chip">' + esc(tr('sync-files')) + ': ' + (b.targets || []).length + '</span>' +
        '</div>' +
        '<div class="sh-sync-rows">' + rowsHTML + '</div>' +
        actionHTML +
      '</div>';
    }).join('');

    bodyEl.innerHTML = '<div class="sh-sync-panel">' +
      '<p class="muted sh-sync-intro">' + esc(tr('sync-intro')) + '</p>' +
      cardsHTML +
      (!d.can_restore ? '<p class="muted">' + esc(tr('sync-obs')) + '</p>' : '') +
    '</div>';

    bodyEl.querySelectorAll('[data-sh-sync-batch]').forEach(function (cb) {
      cb.addEventListener('change', function () {
        var bid = cb.getAttribute('data-sh-sync-batch');
        var key = cb.getAttribute('data-sh-sync-key');
        if (!state.syncChecks[bid]) state.syncChecks[bid] = {};
        state.syncChecks[bid][key] = cb.checked;
        renderSyncPanel();
      });
    });
    bodyEl.querySelectorAll('[data-sh-sync-rollback]').forEach(function (btn) {
      btn.addEventListener('click', function () {
        performSyncRollback(Number(btn.getAttribute('data-sh-sync-rollback')));
      });
    });
  }

  function performSyncRollback(batchID) {
    if (state.busy) return;
    var checks = state.syncChecks[batchID] || {};
    var body = new URLSearchParams();
    body.set('csrf', dlg.getAttribute('data-csrf') || '');
    Object.keys(checks).forEach(function (k) {
      if (checks[k]) body.append('target', k);
    });
    state.busy = true;
    showError('');
    renderSyncPanel();
    fetch('/scripts/' + state.id + '/sync-batches/' + batchID + '/rollback', {
      method: 'POST',
      headers: { 'Content-Type': 'application/x-www-form-urlencoded', 'Accept': 'application/json' },
      credentials: 'same-origin',
      body: body.toString()
    })
      .then(function (res) { return res.json().then(function (j) { return { ok: res.ok, json: j }; }); })
      .then(function (r) {
        state.busy = false;
        if (!r.ok || !r.json.ok) {
          showError((r.json && (r.json.detail || r.json.message)) || tr('load-err'));
          renderSyncPanel();
          return;
        }
        var u = new URL(window.location.href);
        if (r.json.message) u.searchParams.set('message', r.json.message);
        window.location.href = u.toString();
      })
      .catch(function () {
        state.busy = false;
        showError(tr('load-err'));
        renderSyncPanel();
      });
  }

  document.addEventListener('click', function (e) {
    var trigger = e.target.closest('[data-script-history-open]');
    if (!trigger) return;
    e.preventDefault();
    var kind = trigger.getAttribute('data-sh-kind');
    var id = trigger.getAttribute('data-sh-id');
    if (kind && id) openHistory(kind, id);
  });
})();
