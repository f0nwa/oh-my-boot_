(function () {
  var dlg = document.getElementById('network-history-dialog');
  if (!dlg) return;

  var errEl = document.getElementById('nh-error');
  var bodyEl = document.getElementById('nh-body');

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

  function closeDlg() {
    if (dlg.open) dlg.close();
  }

  var downOutside = false;
  dlg.addEventListener('pointerdown', function (e) {
    var r = dlg.getBoundingClientRect();
    downOutside = e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom;
  });
  dlg.addEventListener('pointerup', function (e) {
    if (!downOutside) return;
    downOutside = false;
    var r = dlg.getBoundingClientRect();
    if (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom) closeDlg();
  });
  dlg.querySelectorAll('[data-close-dialog]').forEach(function (b) {
    b.addEventListener('click', closeDlg);
  });

  var state = { data: null, selVer: 0, askConfirm: false, busy: false };

  function showErr(msg) {
    if (!msg) { errEl.hidden = true; errEl.textContent = ''; return; }
    errEl.textContent = msg;
    errEl.hidden = false;
  }

  function openHistory() {
    state.data = null;
    state.selVer = 0;
    state.askConfirm = false;
    state.busy = false;
    showErr('');
    bodyEl.innerHTML = '<div class="sh-loading muted">' + esc(tr('loading')) + '</div>';
    if (!dlg.open) dlg.showModal();

    fetch('/network/revisions', {
      headers: { 'Accept': 'application/json' },
      credentials: 'same-origin'
    })
      .then(function (res) { return res.json().then(function (j) { return { ok: res.ok, json: j }; }); })
      .then(function (r) {
        if (!r.ok || !r.json.ok) {
          showErr((r.json && r.json.detail) || tr('load-err'));
          bodyEl.innerHTML = '';
          return;
        }
        state.data = r.json;
        var revs = state.data.revisions || [];
        if (revs.length === 0) {
          bodyEl.innerHTML = '<div class="sh-loading muted">' + esc(tr('empty')) + '</div>';
          return;
        }
        state.selVer = revs[0].version;
        render();
      })
      .catch(function () {
        showErr(tr('load-err'));
        bodyEl.innerHTML = '';
      });
  }

  function render() {
    var d = state.data;
    if (!d) return;
    var revs = d.revisions || [];
    var cur = revs.find(function (x) { return x.version === state.selVer; }) || revs[0];
    if (!cur) return;

    var listHTML = revs.map(function (r) {
      var active = r.version === cur.version ? ' active' : '';
      var badge = r.current
        ? '<span class="chip chip-ok">' + esc(tr('cur')) + '</span>'
        : (r.kind === 'restored'
            ? '<span class="chip chip-accent">' + esc(tr('restored')) + ' v' + r.restored_from_version + '</span>'
            : '<span class="chip">' + esc(tr('applied')) + '</span>');
      var meta = (r.applied_at_display ? r.applied_at_display : '') + (r.actor_name ? ' · ' + r.actor_name : '');
      return '<button type="button" class="sh-rev-item' + active + '" data-nh-ver="' + r.version + '">' +
        '<div class="sh-rev-top"><span class="sh-rev-ver mono">v' + r.version + '</span>' + badge + '</div>' +
        (meta ? '<div class="sh-rev-meta">' + esc(meta) + '</div>' : '') +
        (r.summary ? '<div class="sh-rev-note">' + esc(r.summary) + '</div>' : '') +
      '</button>';
    }).join('');

    var rowsHTML = (cur.rows || []).map(function (row) {
      var monoCls = row.mono ? ' class="mono"' : '';
      return '<tr' + (row.changed ? ' class="nh-changed"' : '') + '>' +
        '<td>' + esc(row.label) + (row.changed ? ' <span class="chip chip-accent">' + esc(tr('will-change')) + '</span>' : '') + '</td>' +
        '<td' + monoCls + '>' + esc(row.current) + '</td>' +
        '<td' + monoCls + '>' + esc(row.target) + '</td>' +
      '</tr>';
    }).join('');

    var isKeycloak = d.auth_source === 'keycloak';
    function buildFooterHTML() {
      if (!cur.current && !cur.virtual) {
        if (state.askConfirm) {
          var inputHTML = isKeycloak
            ? '<input type="text" id="nh-confirm-input" class="mono" autocomplete="off" placeholder="RESTORE">'
            : '<input type="password" id="nh-confirm-input" autocomplete="current-password" placeholder="' + esc(tr('pw-placeholder')) + '">';
          var hintText = isKeycloak ? tr('kc-hint') : tr('pw-hint');
          return '<div class="nh-confirm-box">' +
            '<div><strong>' + esc(tr('confirm-title')) + '</strong> ' + esc(hintText) + '</div>' +
            '<div class="nh-confirm-row">' +
              inputHTML +
              '<button type="button" class="btn btn-sm" id="nh-cancel"' + (state.busy ? ' disabled' : '') + '>' + esc(tr('cancel')) + '</button>' +
              '<button type="button" class="btn btn-sm btn-primary" id="nh-apply"' + (state.busy ? ' disabled' : '') + '>' + esc(state.busy ? tr('applying') : tr('apply-btn') + ' v' + cur.version) + '</button>' +
            '</div>' +
          '</div>';
        }
        return '<div class="sh-restore-bar">' +
          '<span class="muted sh-keep-hint">' + esc(tr('keep-hint')) + '</span>' +
          '<button type="button" class="btn btn-primary" id="nh-ask">' + esc(tr('restore-btn')) + ' v' + cur.version + '</button>' +
        '</div>';
      }
      return '<div class="sh-restore-bar">' +
        '<span class="muted sh-keep-hint">' + esc(tr('active-hint')) + '</span>' +
      '</div>';
    }

    function bindFooter() {
      var askBtn = document.getElementById('nh-ask');
      if (askBtn) askBtn.addEventListener('click', function () {
        state.askConfirm = true;
        showErr('');
        updateFooter();
        var inp = document.getElementById('nh-confirm-input');
        if (inp) inp.focus();
      });
      var cancelBtn = document.getElementById('nh-cancel');
      if (cancelBtn) cancelBtn.addEventListener('click', function () {
        state.askConfirm = false;
        showErr('');
        updateFooter();
      });
      var applyBtn = document.getElementById('nh-apply');
      if (applyBtn) applyBtn.addEventListener('click', function () { performRestore(cur.version, isKeycloak); });
      var inp = document.getElementById('nh-confirm-input');
      if (inp) inp.addEventListener('keydown', function (ev) {
        if (ev.key === 'Enter') { ev.preventDefault(); performRestore(cur.version, isKeycloak); }
      });
    }

    function updateFooter() {
      var slot = bodyEl.querySelector('.nh-footer-slot');
      if (!slot) return;
      slot.innerHTML = buildFooterHTML();
      bindFooter();
    }

    var diffBadge = cur.diff_count > 0
      ? '<span class="chip chip-accent">' + esc(tr('diffs')) + ': ' + cur.diff_count + '</span>'
      : '<span class="chip">' + esc(tr('same')) + '</span>';

    bodyEl.innerHTML =
      '<div class="sh-grid">' +
        '<div class="sh-list">' + listHTML + '</div>' +
        '<div class="sh-detail">' +
          '<div class="sh-detail-bar">' +
            '<div><strong class="mono">v' + cur.version + '</strong>' +
              (cur.applied_at_display ? ' <span class="muted sh-sync-meta">' + esc(cur.applied_at_display) + (cur.actor_name ? ' · ' + esc(cur.actor_name) : '') + '</span>' : '') +
            '</div>' +
            diffBadge +
          '</div>' +
          '<div class="nh-cmp-wrap"><table class="nh-cmp-table"><thead><tr>' +
            '<th>' + esc(tr('col-param')) + '</th>' +
            '<th>' + esc(tr('col-now')) + '</th>' +
            '<th>' + esc(tr('col-ver')) + ' v' + cur.version + '</th>' +
          '</tr></thead><tbody>' + rowsHTML + '</tbody></table></div>' +
          '<div class="nh-footer-slot">' + buildFooterHTML() + '</div>' +
        '</div>' +
      '</div>';

    bodyEl.querySelectorAll('[data-nh-ver]').forEach(function (b) {
      b.addEventListener('click', function () {
        state.selVer = Number(b.getAttribute('data-nh-ver'));
        state.askConfirm = false;
        showErr('');
        render();
      });
    });
    bindFooter();
  }

  function performRestore(ver, isKeycloak) {
    if (state.busy) return;
    var inp = document.getElementById('nh-confirm-input');
    var val = inp ? inp.value.trim() : '';
    if (!val) {
      showErr(isKeycloak ? tr('kc-hint') : tr('pw-placeholder'));
      if (inp) inp.focus();
      return;
    }
    state.busy = true;
    showErr('');
    render();

    var body = new URLSearchParams();
    body.set('csrf', dlg.getAttribute('data-csrf') || '');
    if (isKeycloak) body.set('confirm_token', val);
    else body.set('admin_password', val);

    fetch('/network/revisions/' + ver + '/restore', {
      method: 'POST',
      headers: { 'Content-Type': 'application/x-www-form-urlencoded', 'Accept': 'application/json' },
      credentials: 'same-origin',
      body: body.toString()
    })
      .then(function (res) { return res.json().then(function (j) { return { ok: res.ok, json: j }; }); })
      .then(function (r) {
        state.busy = false;
        if (!r.ok || !r.json.ok) {
          showErr((r.json && r.json.detail) || tr('load-err'));
          render();
          return;
        }
        var u = new URL('/network', window.location.origin);
        if (r.json.message) u.searchParams.set('message', r.json.message);
        window.location.href = u.toString();
      })
      .catch(function () {
        state.busy = false;
        showErr(tr('load-err'));
        render();
      });
  }

  document.addEventListener('click', function (e) {
    var btn = e.target.closest('[data-network-history-open]');
    if (!btn) return;
    e.preventDefault();
    openHistory();
  });
})();
