(function () {
  'use strict';

  const trigger = document.getElementById('ops-trigger');
  const popover = document.getElementById('ops-popover');
  if (!trigger || !popover || !window.fetch) return;

  const english = {
    "Выполняются сейчас": "Running now",
    "В очереди": "Queued",
    "Недавние": "Recent",
    "Выполняется": "Running",
    "Прошло": "Elapsed",
    "Время завершения по часам сервера": "Completion time in the server time zone",
    "На паузе": "Paused",
    "Завершено": "Completed",
    "Ошибка": "Error",
    "Отменено": "Canceled",
    "Отменить": "Cancel",
    "Скрыть": "Hide",
    "Вернуть": "Restore",
    "Нет операций.": "No operations.",
    "Нет активных операций.": "No active operations.",
    "Нет ошибок.": "No errors.",
    "%n в работе": "%n running",
    "%n в очереди": "%n queued",
    "Ошибки: %n": "Errors: %n",
    "Не удалось обновить операции.": "Could not refresh operations.",
    "Не удалось отменить операцию.": "Could not cancel the operation.",
    "Не удалось повторить подготовку.": "Could not retry preparation.",
  };
  const tr = (value) => document.documentElement.lang === 'en' ? english[value] || value : value;
  const storageKey = 'omb_ops_dismissed_v1';
  const fragmentIDs = ['draftbar-region', 'now-draft-region', 'menu-changes-region', 'menu-version-info', 'menu-version-actions', 'menu-editor-region'];
  const count = document.getElementById('ops-count');
  const triggerStatus = document.getElementById('ops-trigger-status');
  const summary = document.getElementById('ops-summary');
  const list = document.getElementById('ops-list');
  const error = document.getElementById('ops-error');
  const close = document.getElementById('ops-close');
  const hideCompleted = document.getElementById('ops-hide-completed');
  const footer = document.getElementById('ops-footer');
  const restore = document.getElementById('ops-restore');
  const filters = Array.from(popover.querySelectorAll('[data-ops-filter]'));
  const nativePopover = typeof popover.showPopover === 'function';
  const isOpen = () => nativePopover ? popover.matches(':popover-open') : popover.classList.contains('is-open');
  const terminal = (op) => op.state === 'done' || op.state === 'error' || op.state === 'canceled';
  const menuOperation = (op) => op.kind === 'menu_publish' || op.kind === 'menu_rollback';
  const queueCount = (snap) => snap.active_count + snap.queued_count;
  const formatNumber = new Intl.NumberFormat(document.documentElement.lang);
  const counted = (label, number) => tr(label).replace('%n', formatNumber.format(number));
  const nowSeconds = () => Math.floor(Date.now() / 1000);

  let snapshot;
  let snapshotAt = 0;
  let signature = trigger.dataset.opsSig;
  let filter = 'all';
  let timer;
  let request;
  let revision = 0;
  let menuBusy = trigger.dataset.menuPublishing === 'true';
  let menuAuthor = trigger.dataset.menuAuthor;
  let menuSending = false;
  let menuNeedsRefresh = false;
  let menuRefresh;
  let menuEditorDirty = false;
  const pendingActions = new Set();
  const dismissed = readDismissed();

  function readDismissed() {
    try {
      const stored = JSON.parse(localStorage.getItem(storageKey)) || {};
      return new Map(Object.entries(stored).filter(([, value]) => Number.isFinite(value)));
    } catch {
      return new Map();
    }
  }

  function saveDismissed() {
    try {
      localStorage.setItem(storageKey, JSON.stringify(Object.fromEntries(dismissed)));
    } catch {
      // Dismissals still apply for the life of the page.
    }
  }

  function pruneDismissed() {
    const expires = nowSeconds() - 86400;
    let changed = false;
    for (const [id, at] of dismissed) {
      if (at > expires) continue;
      dismissed.delete(id);
      changed = true;
    }
    if (changed) saveDismissed();
  }

  function element(tag, className, value) {
    const node = document.createElement(tag);
    if (className) node.className = className;
    if (value) node.textContent = value;
    return node;
  }

  function button(label, key) {
    const node = element('button', 'btn btn-ghost', label);
    node.type = 'button';
    node.dataset.opsAction = key;
    return node;
  }

  function localURL(value) {
    if (typeof value !== 'string' || !value.startsWith('/')) return null;
    try {
      const url = new URL(value, window.location.origin);
      return url.origin === window.location.origin ? url : null;
    } catch {
      return null;
    }
  }

  function actionLinks(op, actions) {
    const role = trigger.dataset.opsRole;
    for (const action of op.actions || []) {
      if (action.kind === 'retry' && action.method === 'POST' && (role === 'admin' || role === 'operator') &&
          op.kind === 'install_prepare' && action.href === '/installations/' + op.meta.installation_id + '/prepare') {
        const retry = button(action.label, 'retry');
        retry.setAttribute('aria-disabled', String(pendingActions.has(op.id)));
        retry.addEventListener('click', () => mutateOperation(op.id, action.href, tr('Не удалось повторить подготовку.')));
        actions.append(retry);
        continue;
      }
      if (!['download', 'open', 'link'].includes(action.kind)) continue;
      const url = localURL(action.href);
      if (!url || (trigger.dataset.opsRole !== 'admin' && /^\/system(?:\/|$)/.test(url.pathname))) continue;
      const link = element('a', 'btn btn-ghost', action.label);
      link.href = url.href;
      if (action.kind === 'download') link.download = '';
      link.dataset.opsAction = action.kind + ':' + url.href;
      actions.append(link);
    }
    const cancelURL = localURL(op.cancel_url);
    if (op.cancelable && (role === 'admin' || (role === 'operator' && op.kind !== 'batch_delete')) &&
        cancelURL?.pathname.replace(/%3a/gi, ':') === '/api/operations/' + encodeURIComponent(op.id).replace(/%3A/g, ':') + '/cancel') {
      const cancel = button(tr('Отменить'), 'cancel');
      cancel.setAttribute('aria-disabled', String(pendingActions.has(op.id)));
      cancel.addEventListener('click', () => mutateOperation(op.id, cancelURL.href, tr('Не удалось отменить операцию.')));
      actions.append(cancel);
    }
    if (terminal(op)) {
      const hide = button('× ' + tr('Скрыть'), 'hide');
      hide.addEventListener('click', () => dismiss([op]));
      actions.append(hide);
    }
  }

  function elapsedText(seconds) {
    const minutes = Math.floor(seconds / 60);
    const remainder = String(seconds % 60).padStart(2, '0');
    if (minutes < 60) return minutes + ':' + remainder;
    return Math.floor(minutes / 60) + ':' + String(minutes % 60).padStart(2, '0') + ':' + remainder;
  }

  function tickElapsed() {
    if (!isOpen() || document.hidden) return;
    const passed = Math.max(0, nowSeconds() - snapshotAt);
    for (const clock of list.querySelectorAll('[data-ops-elapsed]')) {
      const value = elapsedText(Number(clock.dataset.opsElapsed) + passed);
      if (clock.textContent !== value) clock.textContent = value;
    }
  }

  function formatBytes(bytes) {
    const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
    let unit = 0;
    while (bytes >= 1024 && unit < units.length - 1) {
      bytes /= 1024;
      unit++;
    }
    return formatNumber.format(Math.round(bytes * 10) / 10) + ' ' + units[unit];
  }

  function renderItem(op) {
    const labels = {
      running: tr('Выполняется'), queued: tr('В очереди'), paused: tr('На паузе'),
      done: tr('Завершено'), error: tr('Ошибка'), canceled: tr('Отменено'),
    };
    const row = element('li', 'ops-item');
    row.dataset.opsId = op.id;
    row.dataset.state = op.state;
    const header = element('div', 'ops-item-head');
    header.append(element('strong', '', op.title), element('span', 'ops-state', labels[op.state]));
    row.append(header);
    const meta = [op.object, op.author].filter((value) => value && value !== op.title).join(' · ');
    const finishedAt = terminal(op) && op.finished_at && op.finished_at_display;
    if (meta || finishedAt) {
      const metadata = element('p', 'muted', meta);
      if (finishedAt) {
        const date = element('time', 'ops-finished-at', finishedAt);
        date.dateTime = op.finished_at;
        date.title = tr('Время завершения по часам сервера');
        if (meta) metadata.append(' · ');
        metadata.append(date);
      }
      row.append(metadata);
    }
    const detail = [...new Set([op.stage_label, op.detail].filter((value) => value && value !== op.title && value !== meta))].join(' · ');
    if (detail) row.append(element('p', '', detail));
    if (op.error && ![op.detail, op.stage_label].includes(op.error)) row.append(element('p', 'ops-item-error', op.error));

    if (op.state === 'running') {
      const progress = element('progress', 'ops-progress');
      progress.max = 100;
      if (op.percent >= 0) progress.value = Math.min(100, op.percent);
      progress.setAttribute('aria-label', op.title);
      row.append(progress);
    }
    const stats = element('div', 'ops-stats mono muted');
    if (op.state === 'running' && op.percent >= 0) stats.append(element('span', '', Math.min(100, op.percent) + '%'));
    if (op.items_total > 0) stats.append(element('span', '', (op.items_done || 0) + '/' + op.items_total));
    if (op.bytes_total > 0) stats.append(element('span', '', formatBytes(op.bytes_done || 0) + ' / ' + formatBytes(op.bytes_total)));
    else if (op.bytes_done > 0) stats.append(element('span', '', formatBytes(op.bytes_done)));
    if (op.speed_bps > 0) stats.append(element('span', '', formatBytes(op.speed_bps) + '/s'));
    if (op.state === 'running' && op.started_at) {
      const elapsed = Math.max(0, Number(op.elapsed_sec) || 0);
      const clock = element('span', '', elapsedText(elapsed));
      clock.dataset.opsElapsed = String(elapsed);
      const timer = element('span', 'ops-elapsed', tr('Прошло') + '\u00a0');
      timer.append(clock);
      stats.append(timer);
    }
    if (stats.childElementCount) row.append(stats);

    const actions = element('div', 'ops-actions');
    actionLinks(op, actions);
    if (actions.childElementCount) row.append(actions);
    return row;
  }

  function visibleItems() {
    return snapshot.items.filter((op) => !terminal(op) || !dismissed.has(op.id));
  }

  function render() {
    if (!snapshot) return;
    pruneDismissed();
    const visible = visibleItems();
    const errors = visible.filter((op) => op.state === 'error').length;
    const busy = queueCount(snapshot);
    const badge = busy || errors;
    count.textContent = formatNumber.format(badge);
    count.hidden = badge === 0;
    trigger.classList.toggle('is-running', busy > 0);
    trigger.classList.toggle('is-error', !busy && errors > 0);
    const status = [counted('%n в работе', snapshot.active_count), counted('%n в очереди', snapshot.queued_count)];
    if (errors) status.push(counted('Ошибки: %n', errors));
    const statusText = status.join(' · ');
    if (triggerStatus.textContent !== statusText) triggerStatus.textContent = statusText;
    trigger.setAttribute('aria-describedby', triggerStatus.id);
    if (!isOpen()) return;

    if (summary.textContent !== statusText) summary.textContent = statusText;
    const hiddenCount = snapshot.items.filter((op) => terminal(op) && dismissed.has(op.id)).length;
    const totals = { all: visible.length, active: busy, error: errors };
    const focused = document.activeElement;
    const focusedRow = focused?.closest('[data-ops-id]');
    const scrollTop = list.scrollTop;
    hideCompleted.hidden = !visible.some(terminal);
    footer.hidden = hiddenCount === 0;
    restore.textContent = tr('Вернуть') + ' (' + formatNumber.format(hiddenCount) + ')';
    for (const tab of filters) {
      const key = tab.dataset.opsFilter;
      tab.setAttribute('aria-pressed', String(filter === key));
      tab.querySelector('.ops-count').textContent = formatNumber.format(totals[key]);
    }

    const groups = [
      [tr('Выполняются сейчас'), (op) => op.state === 'running' || op.state === 'paused'],
      [tr('В очереди'), (op) => op.state === 'queued'],
      [tr('Недавние'), terminal],
    ];
    const filtered = visible.filter((op) => filter === 'all' || (filter === 'active' ? !terminal(op) : op.state === 'error'));
    const content = document.createDocumentFragment();
    let focusTarget;
    for (const [label, matches] of groups) {
      const items = filtered.filter(matches);
      if (!items.length) continue;
      const section = element('section', 'ops-group');
      const rows = element('ul', 'ops-items');
      for (const op of items) {
        const row = renderItem(op);
        if (focusedRow?.dataset.opsId === op.id) {
          focusTarget = Array.from(row.querySelectorAll('[data-ops-action]'))
            .find((action) => action.dataset.opsAction === focused.dataset.opsAction);
        }
        rows.append(row);
      }
      section.append(element('h3', '', label), rows);
      content.append(section);
    }
    if (!filtered.length) {
      const empty = { all: tr('Нет операций.'), active: tr('Нет активных операций.'), error: tr('Нет ошибок.') };
      content.append(element('p', 'ops-empty muted', empty[filter]));
    }
    list.replaceChildren(content);
    list.scrollTop = scrollTop;
    if (focusedRow || (focused === restore && footer.hidden) || (focused === hideCompleted && hideCompleted.hidden)) {
      (focusTarget || filters.find((tab) => tab.dataset.opsFilter === filter)).focus({ preventScroll: true });
    }
    tickElapsed();
  }

  function dismiss(items) {
    for (const op of items) if (terminal(op)) dismissed.set(op.id, nowSeconds());
    saveDismissed();
    render();
  }

  function syncPublishing() {
    const busy = menuBusy || menuSending;
    for (const panel of document.querySelectorAll('[data-ops-menu-draft]')) {
      if (panel.hasAttribute('data-ops-draftbar-placeholder')) panel.classList.toggle('draftbar', busy);
      panel.classList.toggle('is-publishing', busy);
      panel.hidden = !busy && panel.dataset.opsMenuDraft !== 'true';
      const author = panel.querySelector('[data-ops-menu-author]');
      if (author) author.textContent = busy && menuAuthor ? ' · ' + menuAuthor : '';
    }
    for (const control of document.querySelectorAll('[data-ops-menu-button]')) control.disabled = busy;
  }

  function refreshMenuFragments() {
    if (!menuNeedsRefresh || menuSending || menuRefresh) return;
    const url = window.location.href;
    menuNeedsRefresh = false;
    menuRefresh = fetch(url, { headers: { Accept: 'text/html' }, cache: 'no-store' })
      .then(async (response) => {
        if (!response.ok || response.redirected) throw new Error();
        const page = new DOMParser().parseFromString(await response.text(), 'text/html');
        if (window.location.href !== url || menuSending || menuNeedsRefresh) {
          menuNeedsRefresh = true;
          return;
        }
        for (const id of fragmentIDs) {
          if (id === 'menu-editor-region' && menuEditorDirty) {
            document.getElementById('menu-editor-stale').hidden = false;
            continue;
          }
          const current = document.getElementById(id);
          const next = page.getElementById(id);
          if (!current || !next) continue;
          current.replaceChildren(...next.childNodes);
          if (id === 'menu-editor-region') document.dispatchEvent(new Event('omb:menu-editor-refresh'));
        }
        const versions = document.getElementById('menu-versions-content');
        const nextVersions = page.getElementById('menu-versions-content');
        if (versions && nextVersions) versions.replaceWith(nextVersions);
        document.dispatchEvent(new CustomEvent('omb:menu-fragments'));
      })
      .catch(() => { menuNeedsRefresh = true; })
      .finally(() => { menuRefresh = null; });
  }

  function acceptSnapshot(next) {
    const changed = signature !== next.signature;
    const seenTerminals = new Set(snapshot?.items.filter((op) => menuOperation(op) && terminal(op)).map((op) => op.id));
    if ((menuBusy && !next.menu_publishing) ||
        (changed && next.items.some((op) => menuOperation(op) && terminal(op) && !seenTerminals.has(op.id)))) {
      menuNeedsRefresh = true;
    }
    snapshot = next;
    snapshotAt = nowSeconds();
    signature = next.signature;
    menuBusy = next.menu_publishing;
    menuAuthor = next.menu_publish_author;
    syncPublishing();
    refreshMenuFragments();
    render();
    document.dispatchEvent(new CustomEvent('omb:operations', { detail: next }));
    if (changed) document.dispatchEvent(new CustomEvent('omb:refresh'));
  }

  function schedulePoll() {
    window.clearTimeout(timer);
    if (!document.hidden) timer = window.setTimeout(pollOperations, snapshot && queueCount(snapshot) ? 2000 : 15000);
  }

  function pollOperations(options) {
    if (options?.afterMutation) return pollAfterMutation();
    if (request) return request;
    window.clearTimeout(timer);
    const currentRevision = revision;
    request = (async () => {
      try {
        const response = await fetch('/api/operations', { headers: { Accept: 'application/json' }, cache: 'no-store' });
        if (!response.ok || response.redirected) throw new Error();
        const next = await response.json();
        if (currentRevision === revision) {
          if (!Array.isArray(next.items)) throw new Error();
          acceptSnapshot(next);
        }
        return snapshot;
      } catch {
        if (!snapshot) summary.textContent = tr('Не удалось обновить операции.');
        return null;
      } finally {
        request = null;
        schedulePoll();
      }
    })();
    return request;
  }

  async function pollAfterMutation() {
    revision++;
    if (request) await request;
    return pollOperations();
  }

  async function mutateOperation(id, url, errorMessage) {
    if (pendingActions.has(id)) return;
    pendingActions.add(id);
    error.hidden = true;
    render();
    try {
      const response = await fetch(url, {
        method: 'POST',
        headers: { Accept: 'application/json', 'X-CSRF-Token': trigger.dataset.opsCsrf },
      });
      if (response.redirected) throw new Error();
      if (!response.ok) {
        const result = await response.json();
        throw new Error(result.error);
      }
      await pollAfterMutation();
    } catch (failure) {
      error.textContent = failure.message || errorMessage;
      error.hidden = false;
    } finally {
      pendingActions.delete(id);
      render();
      if (!error.hidden) pollOperations();
    }
  }

  function watchOperation(id, update, fail) {
    const previous = request;
    let waitingForFresh = Boolean(previous);
    let watching = true;
    function stop() {
      watching = false;
      document.removeEventListener('omb:operations', consume);
    }
    function consume({ detail }) {
      const op = detail.items.find((item) => item.id === id);
      if (!op && waitingForFresh) return;
      waitingForFresh = false;
      if (!op || terminal(op)) stop();
      if (op) update(op);
      else fail();
    }
    async function check() {
      if (!watching) return;
      waitingForFresh = false;
      if (!await pollOperations() && watching) {
        stop();
        fail();
      }
    }
    document.addEventListener('omb:operations', consume);
    if (previous) previous.then(() => { if (waitingForFresh) check(); });
    else check();
  }

  function positionPopover() {
    const anchor = trigger.getBoundingClientRect();
    const viewport = document.documentElement;
    const edge = 16;
    const width = Math.min(480, viewport.clientWidth - edge * 2);
    const below = viewport.clientHeight - anchor.bottom - 8 - edge;
    const above = anchor.top - 8 - edge;
    const flip = below < 280 && above > below;
    const available = flip ? above : below;
    const centered = available < 150;
    popover.style.left = Math.max(edge, Math.min(anchor.right - width, viewport.clientWidth - width - edge)) + 'px';
    popover.style.top = centered ? edge + 'px' : flip ? 'auto' : (anchor.bottom + 8) + 'px';
    popover.style.bottom = flip && !centered ? (viewport.clientHeight - anchor.top + 8) + 'px' : 'auto';
    popover.style.setProperty('--ops-space', (centered ? viewport.clientHeight - edge * 2 : available) + 'px');
  }

  function openPopover() {
    positionPopover();
    render();
    if (!document.hidden) pollOperations();
  }

  close.addEventListener('click', () => trigger.focus());
  if (nativePopover) {
    popover.addEventListener('beforetoggle', (event) => {
      if (event.newState === 'open') positionPopover();
    });
    popover.addEventListener('toggle', () => {
      if (isOpen()) openPopover();
    });
  } else {
    const toggle = (open, returnFocus) => {
      popover.classList.toggle('is-open', open);
      trigger.setAttribute('aria-expanded', String(open));
      if (open) openPopover();
      if (returnFocus) trigger.focus();
    };
    trigger.removeAttribute('popovertarget');
    close.removeAttribute('popovertarget');
    trigger.setAttribute('aria-expanded', 'false');
    trigger.setAttribute('aria-controls', popover.id);
    trigger.addEventListener('click', () => toggle(!isOpen()));
    close.addEventListener('click', () => toggle(false, true));
    document.addEventListener('click', (event) => {
      if (isOpen() && !popover.contains(event.target) && !trigger.contains(event.target)) toggle(false);
    });
    document.addEventListener('keydown', (event) => {
      if (event.key === 'Escape' && isOpen()) {
        event.preventDefault();
        toggle(false, true);
      }
    });
  }
  window.addEventListener('resize', () => { if (isOpen()) positionPopover(); });
  document.getElementById('nav-toggle')?.addEventListener('change', () => { if (isOpen()) positionPopover(); });
  for (const tab of filters) {
    tab.addEventListener('click', () => {
      filter = tab.dataset.opsFilter;
      render();
    });
  }
  hideCompleted.addEventListener('click', () => dismiss(visibleItems()));
  restore.addEventListener('click', () => {
    dismissed.clear();
    saveDismissed();
    render();
  });

  document.addEventListener('omb:menu-submit', ({ detail }) => {
    menuSending = detail.sending;
    if (detail.result) {
      const { operation, snapshot: accepted } = detail.result;
      if (Array.isArray(accepted?.items) && !snapshot?.items.some((op) => op.id === operation.id)) {
        acceptSnapshot(accepted);
      }
      pollAfterMutation();
    }
    syncPublishing();
  });
  for (const name of ['input', 'change']) {
    document.getElementById('menu-editor-region')?.addEventListener(name, () => { menuEditorDirty = true; });
  }
  document.addEventListener('omb:menu-fragments', syncPublishing);
  document.addEventListener('visibilitychange', () => {
    if (document.hidden) window.clearTimeout(timer);
    else pollOperations();
  });
  window.setInterval(tickElapsed, 1000);
  window.OMB = Object.assign(window.OMB || {}, { pollOperations, watchOperation });
  if (!document.hidden) pollOperations();
})();
