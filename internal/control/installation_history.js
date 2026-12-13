(function () {
  var dlg = document.getElementById('installation-restore-dialog');
  if (!dlg) return;

  var titleEl = document.getElementById('ir-dlg-title');
  var bodyEl = document.getElementById('ir-dlg-body');
  var errEl = document.getElementById('ir-dlg-error');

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

  function showErr(msg) {
    if (!msg) { errEl.hidden = true; errEl.textContent = ''; return; }
    errEl.textContent = msg;
    errEl.hidden = false;
  }

  function renderChanges(list) {
    if (!Array.isArray(list) || list.length === 0) {
      return '<p class="muted ir-no-changes">' + esc(tr('no-changes')) + '</p>';
    }
    var items = list.map(function (c) {
      var oldVal = c.old_code ? '<code>' + esc(c.old_text) + '</code>' : '«' + esc(c.old_text) + '»';
      var newVal = c.new_code ? '<code>' + esc(c.new_text) + '</code>' : '«' + esc(c.new_text) + '»';
      if (c.op === 'added') return '<li><span class="install-diff-added">' + esc(c.prefix) + '</span> ' + newVal + '</li>';
      if (c.op === 'removed') return '<li><span class="install-diff-removed">' + esc(c.prefix) + '</span> ' + oldVal + '</li>';
      return '<li>' + esc(c.prefix) + ' ' + oldVal + ' ' + esc(c.glue || '') + ' ' + newVal + '</li>';
    }).join('');
    return '<ul class="install-history-diff">' + items + '</ul>';
  }

  function openRestore(instID, ver) {
    showErr('');
    titleEl.textContent = tr('title') + ' v' + ver + '?';
    bodyEl.innerHTML = '<p class="muted">' + esc(tr('checking')) + '</p>';
    if (!dlg.open) dlg.showModal();

    fetch('/installations/' + instID + '/revisions/' + ver + '/restore-check', {
      headers: { 'Accept': 'application/json' },
      credentials: 'same-origin'
    })
      .then(function (res) { return res.json().then(function (j) { return { ok: res.ok, json: j }; }); })
      .then(function (r) {
        if (!r.ok || !r.json.ok) {
          showErr((r.json && r.json.detail) || tr('load-err'));
          bodyEl.innerHTML = '<div class="user-dialog-actions"><button type="button" class="btn" data-ir-cancel>' + esc(tr('cancel')) + '</button></div>';
          var cb = bodyEl.querySelector('[data-ir-cancel]');
          if (cb) cb.addEventListener('click', closeDlg);
          return;
        }
        var d = r.json;
        var missing = Array.isArray(d.missing) ? d.missing : [];
        var statusHTML = missing.length > 0
          ? '<div class="sb-danger-zone"><strong>' + esc(tr('missing-title')) + '</strong><ul>' +
              missing.map(function (m) { return '<li>' + esc(m) + '</li>'; }).join('') +
            '</ul></div>'
          : '<div class="ir-preflight-ok"><span class="dot dot-ok"></span><span>' + esc(tr('preflight-ok')) + '</span></div>';

        var metaText = (d.changed_at_display ? d.changed_at_display : '') + (d.actor_name ? ' · ' + d.actor_name : '');
        bodyEl.innerHTML =
          '<p class="muted ir-lead">' + (metaText ? esc(metaText) + '. ' : '') + esc(tr('lead')) + '</p>' +
          '<div class="ir-diff-box"><div class="ir-diff-title">' + esc(tr('diff-title')) + (d.latest_version ? ' v' + d.latest_version : '') + '</div>' +
            renderChanges(d.changes) +
          '</div>' +
          statusHTML +
          '<div class="user-dialog-actions">' +
            '<button type="button" class="btn" data-ir-cancel>' + esc(tr('cancel')) + '</button>' +
            '<button type="button" class="btn btn-primary" data-ir-confirm' + (d.can_restore ? '' : ' disabled') + '>' + esc(tr('confirm')) + '</button>' +
          '</div>';

        bodyEl.querySelector('[data-ir-cancel]').addEventListener('click', closeDlg);
        var confirmBtn = bodyEl.querySelector('[data-ir-confirm]');
        if (confirmBtn && d.can_restore) {
          confirmBtn.addEventListener('click', function () {
            confirmBtn.disabled = true;
            confirmBtn.textContent = tr('restoring');
            showErr('');
            var body = new URLSearchParams();
            body.set('csrf', dlg.getAttribute('data-csrf') || '');
            fetch('/installations/' + instID + '/revisions/' + ver + '/restore', {
              method: 'POST',
              headers: { 'Content-Type': 'application/x-www-form-urlencoded', 'Accept': 'application/json' },
              credentials: 'same-origin',
              body: body.toString()
            })
              .then(function (res) { return res.json().then(function (j) { return { ok: res.ok, json: j }; }); })
              .then(function (rr) {
                if (!rr.ok || !rr.json.ok) {
                  showErr((rr.json && rr.json.detail) || tr('load-err'));
                  confirmBtn.disabled = false;
                  confirmBtn.textContent = tr('confirm');
                  return;
                }
                var u = new URL('/installations/' + instID + '/edit', window.location.origin);
                if (rr.json.message) u.searchParams.set('message', rr.json.message);
                u.hash = 'installation-history';
                window.location.href = u.toString();
              })
              .catch(function () {
                showErr(tr('load-err'));
                confirmBtn.disabled = false;
                confirmBtn.textContent = tr('confirm');
              });
          });
        }
      })
      .catch(function () {
        showErr(tr('load-err'));
        bodyEl.innerHTML = '';
      });
  }

  document.addEventListener('click', function (e) {
    var btn = e.target.closest('[data-install-restore-open]');
    if (!btn) return;
    e.preventDefault();
    var instID = Number(btn.getAttribute('data-inst-id')) || 0;
    var ver = Number(btn.getAttribute('data-inst-ver')) || 0;
    if (instID > 0 && ver > 0) openRestore(instID, ver);
  });
})();
