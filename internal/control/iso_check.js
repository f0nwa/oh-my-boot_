(() => {
  const english = {
    "Проверяется…": "Checking…",
    "Ставим в очередь…": "Queueing…",
    "В очереди": "Queued",
    "Проверить ISO": "Inspect ISO",
    "Не удалось поставить проверку в очередь. Проверьте состояние операции перед повтором.": "Could not queue the inspection. Check its status before retrying.",
  };
  const tr = text => document.documentElement.lang === 'en' ? english[text] : text;
  const pending = new WeakSet();
  let statuses = new Map();

  function setStatus(button, operation) {
    if (!button) return;
    const sending = pending.has(button.form);
    const state = operation?.state;
    button.disabled = sending || state === 'queued' || state === 'running';
    if (button.hasAttribute('data-inspect-key')) {
      const label = sending ? 'Ставим в очередь…'
        : state === 'running' ? 'Проверяется…'
        : state === 'queued' ? 'В очереди'
        : 'Проверить ISO';
      if (button.textContent !== tr(label)) button.textContent = tr(label);
    }
  }

  document.addEventListener('omb:operations', ({ detail }) => {
    statuses = new Map();
    // Active entries precede terminal entries in the snapshot.
    for (const op of detail.items) {
      if (op.kind !== 'image_inspect' || op.stage !== 'iso' || (op.state !== 'queued' && op.state !== 'running')) continue;
      const key = op.meta.storage_id + ':' + op.meta.path;
      if (!statuses.has(key)) statuses.set(key, op);
    }
    for (const button of document.querySelectorAll('button[data-inspect-key]')) {
      setStatus(button, statuses.get(button.dataset.inspectKey));
    }
  });

  document.addEventListener('submit', async event => {
    const form = event.target;
    if (event.defaultPrevented || !form.matches('form[data-ubuntu-inspect]') || !window.OMB?.pollOperations) return;
    event.preventDefault();
    if (pending.has(form)) return;
    const button = event.submitter || form.querySelector('button[type="submit"],button:not([type])');
    const key = button?.dataset.inspectKey;
    const existing = statuses.get(key);
    pending.add(form);
    setStatus(button, existing);
    try {
      const response = await fetch(form.action, {
        method: 'POST',
        headers: { Accept: 'application/json' },
        body: new URLSearchParams(new FormData(form)),
      });
      if (response.redirected) {
        window.location.assign(response.url);
        return;
      }
      const data = response.headers.get('Content-Type')?.includes('application/json') ? await response.json() : {};
      if (!response.ok || !data.ok) throw new Error(data.error);
      if (data.redirect) {
        window.location.assign(data.redirect);
        return;
      }
      const popover = form.closest('[popover]');
      if (popover?.hidePopover) popover.hidePopover();
      await window.OMB.pollOperations({ afterMutation: true });
    } catch (error) {
      alert(error.message || tr('Не удалось поставить проверку в очередь. Проверьте состояние операции перед повтором.'));
    } finally {
      pending.delete(form);
      setStatus(button, statuses.get(key));
    }
  });
})();
