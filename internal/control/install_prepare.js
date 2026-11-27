(function () {
  var bar = document.getElementById('install-prepare-bar');
  if (!bar) return;

  var isEn = document.documentElement && document.documentElement.lang === 'en';
  var csrf = bar.getAttribute('data-csrf') || '';
  var canManage = bar.getAttribute('data-can-manage') === '1';

  var mainEl = document.getElementById('install-prepare-main');
  var listEl = document.getElementById('install-prepare-list');

  var pollTimer = null;
  var tickTimer = null;
  var hasSignature = bar.hasAttribute('data-initial-sig');
  var lastSignature = bar.getAttribute('data-initial-sig') || '';
  var activeStartedAtMs = 0;
  var activeElapsedBase = 0;
  var activeTimerEl = null;
  var ssrTimer = mainEl ? mainEl.querySelector('[data-prepare-timer]') : null;
  if (ssrTimer) {
    activeTimerEl = ssrTimer;
    activeElapsedBase = parseInt(ssrTimer.getAttribute('data-elapsed-sec'), 10) || 0;
    activeStartedAtMs = Date.now();
  }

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
      parts.push('a:' + snap.active.id + ':' + snap.active.stage);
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

  function render(snap) {
    var active = snap && snap.active ? snap.active : null;
    var queue = (snap && Array.isArray(snap.queue)) ? snap.queue : [];
    var recent = (snap && Array.isArray(snap.recent)) ? snap.recent : [];
    var hasAny = !!(active || queue.length || recent.length);

    var sig = signatureOf(snap);
    if (hasSignature && sig !== lastSignature) {
      document.dispatchEvent(new CustomEvent('omb:refresh'));
    }
    hasSignature = true;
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
        info.appendChild(makeEl('strong', '', isEn ? 'Preparing installations' : 'Подготовка загрузок'));
        info.appendChild(makeEl('span', 'muted', '·'));
        info.appendChild(makeEl('span', 'task-queue-title', active.title || active.key || ''));
        if (active.stage_label) {
          info.appendChild(makeEl('span', 'muted', '·'));
          info.appendChild(makeEl('span', 'task-queue-stage', active.stage_label));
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
          row.appendChild(makeEl('span', 'task-queue-row-title', job.title || job.key || ''));
          row.appendChild(makeEl('span', 'task-queue-row-detail', isEn ? 'Queued' : 'В очереди'));
          if (canManage) {
            var actions = makeEl('div', 'task-queue-row-actions');
            var cancelBtn = makeEl('button', 'btn btn-sm btn-ghost', isEn ? 'Remove' : 'Убрать');
            cancelBtn.type = 'button';
            cancelBtn.addEventListener('click', function () {
              cancelBtn.disabled = true;
              postAction('/installations/prepare/' + encodeURIComponent(job.id) + '/cancel');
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
          row.appendChild(makeEl('span', 'task-queue-row-title', job.title || job.key || ''));
          var detailText = isErr
            ? (job.error || (isEn ? 'Preparation failed' : 'Ошибка подготовки'))
            : ((isEn ? 'Ready' : 'Готово') + (job.elapsed_sec >= 0 ? (' · ' + formatDuration(job.elapsed_sec)) : ''));
          row.appendChild(makeEl('span', 'task-queue-row-detail', detailText));
          if (canManage) {
            var actions = makeEl('div', 'task-queue-row-actions');
            if (isErr && job.installation_id) {
              var retryBtn = makeEl('button', 'btn btn-sm', isEn ? 'Retry' : 'Повторить');
              retryBtn.type = 'button';
              retryBtn.addEventListener('click', function () {
                retryBtn.disabled = true;
                postAction('/installations/' + encodeURIComponent(job.installation_id) + '/prepare');
              });
              actions.appendChild(retryBtn);
            }
            var dismissBtn = makeEl('button', 'btn btn-sm btn-ghost', isEn ? 'Hide' : 'Скрыть');
            dismissBtn.type = 'button';
            dismissBtn.addEventListener('click', function () {
              dismissBtn.disabled = true;
              postAction('/installations/prepare/' + encodeURIComponent(job.id) + '/dismiss');
            });
            actions.appendChild(dismissBtn);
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
    if (document.hidden) return;
    pollTimer = setTimeout(poll, ms);
  }

  function poll() {
    if (document.hidden) return;
    fetch('/installations/prepare/status', { credentials: 'same-origin' })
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

  // Handle SSR action buttons before the first poll replaces DOM.
  bar.addEventListener('click', function (event) {
    var btn = event.target.closest && event.target.closest('[data-prepare-action]');
    if (!btn) return;
    event.preventDefault();
    var url = btn.getAttribute('data-prepare-action');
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
})();
