(function () {
  var dlg = document.getElementById('entity-history-dialog');
  if (!dlg) return;

  var titleEl = document.getElementById('eh-title');
  var searchEl = document.getElementById('eh-search');
  var errEl = document.getElementById('eh-error');
  var listEl = document.getElementById('eh-list');
  var moreBtn = document.getElementById('eh-more');

  function tr(key) { return dlg.getAttribute('data-t-' + key) || ''; }
  function esc(s) {
    return String(s == null ? '' : s)
      .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
  }
  function closeDlg() { if (dlg.open) dlg.close(); }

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
  dlg.querySelectorAll('[data-close-dialog]').forEach(function (b) { b.addEventListener('click', closeDlg); });

  var state = { scope: '', entity: '', heading: '', nextBefore: 0, hasMore: false, timer: 0 };

  function showErr(msg) {
    if (!msg) { errEl.hidden = true; errEl.textContent = ''; return; }
    errEl.textContent = msg;
    errEl.hidden = false;
  }

  function renderItems(items, append) {
    if (!append) listEl.innerHTML = '';
    if ((!items || items.length === 0) && !append) {
      listEl.innerHTML = '<li class="eh-item muted">' + esc(tr('empty')) + '</li>';
      return;
    }
    var html = items.map(function (it) {
      var badge = it.ok
        ? '<span class="chip chip-ok">OK</span>'
        : '<span class="chip chip-bad">' + esc(it.result || tr('err')) + '</span>';
      var actor = it.actor_name || tr('system');
      return '<li class="eh-item">' +
        '<div class="eh-top">' +
          '<div class="eh-action"><span>' + esc(it.label) + '</span>' + badge + '</div>' +
          '<div class="eh-meta">' + esc(it.occurred_at_display) + ' · ' + esc(actor) + '</div>' +
        '</div>' +
        (it.detail ? '<div class="eh-detail mono">' + esc(it.detail) + '</div>' : '') +
      '</li>';
    }).join('');
    listEl.insertAdjacentHTML('beforeend', html);
  }

  function load(append) {
    showErr('');
    if (!append) {
      listEl.innerHTML = '<li class="eh-item muted">' + esc(tr('loading')) + '</li>';
      moreBtn.hidden = true;
    } else {
      moreBtn.disabled = true;
    }
    var params = new URLSearchParams();
    if (state.entity) params.set('entity', state.entity);
    if (searchEl && searchEl.value.trim()) params.set('q', searchEl.value.trim());
    if (append && state.nextBefore > 0) params.set('before_id', String(state.nextBefore));

    var url = '/history/' + encodeURIComponent(state.scope) + (params.toString() ? '?' + params.toString() : '');
    fetch(url, { headers: { 'Accept': 'application/json' }, credentials: 'same-origin' })
      .then(function (res) { return res.json().then(function (j) { return { ok: res.ok, json: j }; }); })
      .then(function (r) {
        moreBtn.disabled = false;
        if (!r.ok || !r.json.ok) {
          showErr((r.json && r.json.detail) || tr('load-err'));
          if (!append) listEl.innerHTML = '';
          moreBtn.hidden = true;
          return;
        }
        var d = r.json;
        if (!append) {
          var head = state.heading ? (tr('title') + ' · ' + state.heading) : tr('title');
          titleEl.innerHTML = esc(head) + (d.badge ? ' <span class="chip">' + esc(d.badge) + '</span>' : '');
        }
        renderItems(d.items || [], append);
        state.hasMore = !!d.has_more;
        state.nextBefore = Number(d.next_before_id) || 0;
        moreBtn.hidden = !state.hasMore;
      })
      .catch(function () {
        moreBtn.disabled = false;
        showErr(tr('load-err'));
        if (!append) listEl.innerHTML = '';
      });
  }

  if (searchEl) {
    searchEl.addEventListener('input', function () {
      clearTimeout(state.timer);
      state.timer = setTimeout(function () {
        state.nextBefore = 0;
        load(false);
      }, 220);
    });
  }
  if (moreBtn) {
    moreBtn.addEventListener('click', function () { load(true); });
  }

  document.addEventListener('click', function (e) {
    var btn = e.target.closest('[data-entity-history-open]');
    if (!btn) return;
    e.preventDefault();
    state.scope = btn.getAttribute('data-eh-scope') || '';
    state.entity = btn.getAttribute('data-eh-entity') || '';
    state.heading = btn.getAttribute('data-eh-title') || '';
    state.nextBefore = 0;
    if (!state.scope) return;
    if (searchEl) searchEl.value = '';
    if (!dlg.open) dlg.showModal();
    load(false);
  });
})();
