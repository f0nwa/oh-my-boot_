// Background ISO/WIM inspection queue and live top bar (#image-inspect-bar).
(function () {
  var isEn = document.documentElement && document.documentElement.lang === 'en';
  var bar = document.getElementById('image-inspect-bar');
  var mainEl = document.getElementById('image-inspect-main');
  var listEl = document.getElementById('image-inspect-list');
  var csrf = bar ? (bar.getAttribute('data-csrf') || '') : '';
  var canManage = bar ? (bar.getAttribute('data-can-manage') === '1') : false;
  var pageContext = bar ? (bar.getAttribute('data-context') || 'images') : 'images';

  var pollTimer = null;
  var tickTimer = null;
  var lastSignature = bar ? (bar.getAttribute('data-initial-sig') || '') : '';
  var activeStartedAtMs = 0;
  var activeElapsedBase = 0;
  var activeTimerEl = null;

  function formatDuration(sec) {
    sec = Math.max(0, Math.floor(sec || 0));
    if (sec < 60) return sec + (isEn ? 's' : ' с');
    var m = Math.floor(sec / 60);
    var s = sec % 60;
    return isEn ? (m + 'm ' + s + 's') : (m + ' мин ' + s + ' с');
  }

  function makeEl(tag, className, text) {
    var el = document.createElement(tag);
    if (className) el.className = className;
    if (text !== undefined && text !== null) el.textContent = text;
    return el;
  }

  function postAction(url) {
    var body = new URLSearchParams();
    body.set('csrf', csrf);
    return fetch(url, {
      method: 'POST',
      credentials: 'same-origin',
      headers: {
        'Accept': 'application/json',
        'Content-Type': 'application/x-www-form-urlencoded;charset=UTF-8'
      },
      body: body.toString()
    }).then(function () {
      poll();
    }).catch(function () {
      poll();
    });
  }

  function signatureOf(snap) {
    var parts = [];
    if (snap && snap.active) {
      parts.push('a:' + snap.active.id);
    }
    var q = (snap && snap.queue) || [];
    for (var i = 0; i < q.length; i++) {
      parts.push('q:' + q[i].id);
    }
    var r = (snap && snap.recent) || [];
    for (var j = 0; j < r.length; j++) {
      parts.push('r:' + r[j].id + ':' + r[j].state);
    }
    return parts.join('|');
  }

  function updateChoiceCards(snap) {
    if (pageContext !== 'installations_new') return;
    var activeKey = snap && snap.active && snap.active.kind === 'iso'
      ? (snap.active.storage_id + ':' + snap.active.path)
      : '';
    var queuedKeys = {};
    var q = (snap && snap.queue) || [];
    for (var i = 0; i < q.length; i++) {
      if (q[i].kind === 'iso') {
        queuedKeys[q[i].storage_id + ':' + q[i].path] = true;
      }
    }
    var buttons = document.querySelectorAll('button[data-inspect-key]');
    for (var k = 0; k < buttons.length; k++) {
      var btn = buttons[k];
      var key = btn.getAttribute('data-inspect-key');
      if (key === activeKey) {
        btn.disabled = true;
        btn.textContent = isEn ? 'Checking…' : 'Проверяется…';
      } else if (queuedKeys[key]) {
        btn.disabled = true;
        btn.textContent = isEn ? 'Queued' : 'В очереди';
      }
    }
  }

  function render(snap) {
    updateChoiceCards(snap);
    if (!bar) return false;
    var active = snap && snap.active ? snap.active : null;
    var queue = (snap && Array.isArray(snap.queue)) ? snap.queue : [];
    var recent = (snap && Array.isArray(snap.recent)) ? snap.recent : [];
    var hasAny = !!(active || queue.length || recent.length);

    var sig = signatureOf(snap);
    if (lastSignature && sig !== lastSignature) {
      document.dispatchEvent(new CustomEvent('omb:refresh'));
    }
    lastSignature = sig;

    bar.hidden = !hasAny;
    activeTimerEl = null;
    if (!hasAny) {
      if (mainEl) {
        mainEl.hidden = true;
        mainEl.textContent = '';
      }
      if (listEl) {
        listEl.hidden = true;
        listEl.textContent = '';
      }
      return false;
    }

    if (mainEl) {
      mainEl.textContent = '';
      if (active) {
        mainEl.hidden = false;
        mainEl.appendChild(makeEl('span', 'dot dot-accent dot-pulse'));
        var info = makeEl('div', 'task-queue-info');
        info.appendChild(makeEl('strong', '', isEn ? 'Checking images' : 'Проверка образов'));
        info.appendChild(makeEl('span', 'muted', '·'));
        info.appendChild(makeEl('span', 'task-queue-title', active.title || active.path || ''));
        if (active.kind_label) {
          info.appendChild(makeEl('span', 'muted', '·'));
          info.appendChild(makeEl('span', 'task-queue-stage', active.kind_label));
        }
        mainEl.appendChild(info);

        var right = makeEl('div', 'task-queue-right');
        activeElapsedBase = active.elapsed_sec || 0;
        activeStartedAtMs = Date.now();
        activeTimerEl = makeEl('span', 'mono muted', formatDuration(activeElapsedBase));
        right.appendChild(activeTimerEl);
        if (queue.length > 0) {
          right.appendChild(makeEl('span', 'task-queue-count mono', (isEn ? 'Queued: ' : 'В очереди: ') + queue.length));
        }
        mainEl.appendChild(right);

        var track = makeEl('div', 'task-queue-track');
        track.setAttribute('aria-hidden', 'true');
        track.appendChild(makeEl('div', 'task-queue-fill'));
        mainEl.appendChild(track);
      } else {
        mainEl.hidden = true;
      }
    }

    if (listEl) {
      listEl.textContent = '';
      var rows = [];
      for (var i = 0; i < queue.length; i++) {
        (function (job, idx) {
          var row = makeEl('div', 'task-queue-row');
          row.appendChild(makeEl('span', 'dot dot-muted'));
          row.appendChild(makeEl('span', 'mono muted', '#' + (idx + 1)));
          row.appendChild(makeEl('span', 'task-queue-row-title', job.title || job.path || ''));
          row.appendChild(makeEl('span', 'task-queue-row-detail', (isEn ? 'Queued' : 'В очереди') + (job.kind_label ? (' · ' + job.kind_label) : '')));
          if (canManage) {
            var actions = makeEl('div', 'task-queue-row-actions');
            var cancelBtn = makeEl('button', 'btn btn-sm btn-ghost', isEn ? 'Remove' : 'Убрать');
            cancelBtn.type = 'button';
            cancelBtn.addEventListener('click', function () {
              cancelBtn.disabled = true;
              postAction('/images/inspect/' + encodeURIComponent(job.id) + '/cancel');
            });
            actions.appendChild(cancelBtn);
            row.appendChild(actions);
          }
          rows.push(row);
        })(queue[i], i);
      }
      for (var j = 0; j < recent.length; j++) {
        (function (job) {
          var isErr = job.state === 'error';
          var row = makeEl('div', 'task-queue-row ' + (isErr ? 'is-error' : 'is-done'));
          row.appendChild(makeEl('span', 'dot ' + (isErr ? 'dot-error' : 'dot-ok')));
          row.appendChild(makeEl('span', 'task-queue-row-title', job.title || job.path || ''));
          var detailText = isErr
            ? (job.error || (isEn ? 'Inspection failed' : 'Ошибка проверки'))
            : ((job.summary || (isEn ? 'Checked' : 'Проверено')) + (job.elapsed_sec >= 0 ? (' · ' + formatDuration(job.elapsed_sec)) : ''));
          row.appendChild(makeEl('span', 'task-queue-row-detail', detailText));
          var actions = makeEl('div', 'task-queue-row-actions');
          if (!isErr && job.result_url && job.kind === 'iso') {
            var openLink = makeEl('a', 'btn btn-sm', pageContext === 'installations_new' ? (isEn ? 'Select image' : 'Выбрать образ') : (isEn ? 'Create installation' : 'Создать загрузку'));
            openLink.href = job.result_url;
            actions.appendChild(openLink);
          }
          if (canManage) {
            var dismissBtn = makeEl('button', 'btn btn-sm btn-ghost', isEn ? 'Hide' : 'Скрыть');
            dismissBtn.type = 'button';
            dismissBtn.addEventListener('click', function () {
              dismissBtn.disabled = true;
              postAction('/images/inspect/' + encodeURIComponent(job.id) + '/dismiss');
            });
            actions.appendChild(dismissBtn);
          }
          if (actions.childNodes.length > 0) {
            row.appendChild(actions);
          }
          rows.push(row);
        })(recent[j]);
      }
      if (rows.length > 0) {
        listEl.hidden = false;
        for (var k = 0; k < rows.length; k++) {
          listEl.appendChild(rows[k]);
        }
      } else {
        listEl.hidden = true;
      }
    }

    return !!(active || queue.length > 0);
  }

  function schedule(ms) {
    clearTimeout(pollTimer);
    if (document.hidden || !bar) return;
    pollTimer = setTimeout(poll, ms);
  }

  function poll() {
    if (document.hidden || !bar) return;
    fetch('/images/inspect/status', { credentials: 'same-origin' })
      .then(function (r) {
        if (!r.ok) throw new Error('status');
        return r.json();
      })
      .then(function (data) {
        var busy = render(data);
        schedule(busy ? 2000 : 15000);
      })
      .catch(function () {
        schedule(15000);
      });
  }

  document.addEventListener('submit', function (event) {
    var form = event.target.closest && event.target.closest('form[data-ubuntu-inspect]');
    if (!form) return;
    if (typeof window.fetch !== 'function') return;
    event.preventDefault();
    var button = event.submitter;
    var origText = button ? button.textContent : '';
    if (button) {
      button.disabled = true;
      button.setAttribute('aria-live', 'polite');
      button.textContent = isEn ? 'Queueing…' : 'Ставим в очередь…';
    }
    var pop = form.closest && form.closest('[popover]');
    if (pop && typeof pop.hidePopover === 'function') {
      try { pop.hidePopover(); } catch (_) {}
    }
    var body = new URLSearchParams(new FormData(form));
    fetch(form.action, {
      method: 'POST',
      credentials: 'same-origin',
      headers: {
        'Accept': 'application/json',
        'Content-Type': 'application/x-www-form-urlencoded;charset=UTF-8'
      },
      body: body.toString()
    }).then(function (r) {
      if (!r.ok) throw new Error('status ' + r.status);
      return r.json();
    }).then(function (data) {
      if (data && data.redirect) {
        window.location.href = data.redirect;
        return;
      }
      if (button) {
        button.textContent = isEn ? 'Queued' : 'В очереди';
      }
      poll();
    }).catch(function () {
      if (button) {
        button.disabled = false;
        button.textContent = origText;
      }
      // Fallback to native submit on unexpected error so server renders the error message.
      form.removeAttribute('data-ubuntu-inspect');
      form.submit();
    });
  });

  if (bar) {
    bar.addEventListener('click', function (event) {
      var btn = event.target.closest && event.target.closest('[data-inspect-action]');
      if (!btn) return;
      event.preventDefault();
      var url = btn.getAttribute('data-inspect-action');
      if (!url) return;
      btn.disabled = true;
      postAction(url);
    });

    tickTimer = setInterval(function () {
      if (!activeTimerEl || document.hidden) return;
      var delta = Math.floor((Date.now() - activeStartedAtMs) / 1000);
      activeTimerEl.textContent = formatDuration(activeElapsedBase + Math.max(0, delta));
    }, 1000);

    document.addEventListener('visibilitychange', function () {
      if (!document.hidden) poll();
      else clearTimeout(pollTimer);
    });

    window.addEventListener('pagehide', function () {
      clearTimeout(pollTimer);
      clearInterval(tickTimer);
    });

    var initBusy = bar.getAttribute('data-initial-busy') === '1';
    schedule(initBusy ? 2000 : 15000);
  }
})();
