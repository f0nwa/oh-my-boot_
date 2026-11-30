(function () {
  'use strict';

  if (typeof window.fetch !== 'function') return;

  window.OMB = window.OMB || {};
  window.OMB.watchOperation = (id, update, fail) => {
    const poll = async () => {
      try {
        const response = await fetch('/api/operations', { headers: { Accept: 'application/json' } });
        if (!response.ok || response.redirected) {
          fail();
          return;
        }
        const { items } = await response.json();
        const operation = items.find((item) => item.id === id);
        if (!operation) {
          fail();
          return;
        }
        update(operation);
        if (operation.state === 'running' || operation.state === 'queued') window.setTimeout(poll, 2000);
      } catch {
        fail();
      }
    };
    poll();
  };

  const pending = new WeakSet();
  const { submitError, canceledMessage } = document.currentScript.dataset;
  const statusURL = new URL(window.location.href);
  const operationID = statusURL.searchParams.get('operation');

  if (operationID && operationID.startsWith('task:') && !document.querySelector('[data-ops-local-status]')) {
    const status = document.createElement('p');
    status.className = 'notice';
    status.setAttribute('role', 'status');
    status.hidden = true;
    document.querySelector('main').prepend(status);

    const fail = (message) => {
      status.classList.add('error');
      status.textContent = message;
      status.hidden = false;
      statusURL.searchParams.delete('operation');
      window.history.replaceState(null, '', statusURL);
    };
    window.OMB.watchOperation(operationID, (operation) => {
      if (operation.state === 'done') {
        statusURL.searchParams.delete('operation');
        statusURL.searchParams.set('message', operation.detail || operation.title);
        window.location.replace(statusURL);
        return;
      }
      if (operation.state === 'error' || operation.state === 'canceled') {
        fail(operation.error || canceledMessage);
        return;
      }
      status.textContent = operation.stage_label || operation.title;
      status.hidden = false;
    }, () => fail(submitError));
  }

  document.addEventListener('close', (event) => {
    const error = event.target.querySelector('[data-ops-form-error]');
    if (error) error.hidden = true;
  }, true);

  document.addEventListener('submit', async (event) => {
    const form = event.target;
    if (event.defaultPrevented || !form.matches('form[data-ops-async-form]')) return;
    if (pending.has(form)) {
      event.preventDefault();
      return;
    }

    const submitter = event.submitter;
    const body = new URLSearchParams(new FormData(form, submitter));
    event.preventDefault();
    pending.add(form);
    if (submitter) submitter.disabled = true;

    let error = form.querySelector('[data-ops-form-error]');
    if (!error) {
      error = document.createElement('p');
      error.className = 'field-error';
      error.dataset.opsFormError = '';
      error.setAttribute('role', 'alert');
      error.tabIndex = -1;
      form.prepend(error);
    }
    error.hidden = true;
    try {
      const response = await fetch(form.action, {
        method: 'POST',
        headers: { Accept: 'application/json' },
        mode: 'same-origin',
        body,
      });
      if (response.redirected) {
        window.location.assign(response.url);
        return;
      }
      const target = response.headers.get('Location');
      if (response.status === 202 && target) {
        const { operation } = await response.json();
        const nextURL = new URL(target, window.location.href);
        nextURL.searchParams.set('operation', operation.id);
        const dialog = form.closest('dialog');
        if (dialog && dialog.open) dialog.close();
        window.location.assign(nextURL);
        return;
      }

      const failure = await response.json();
      error.textContent = failure.detail || failure.error || submitError;
    } catch {
      error.textContent = submitError;
    } finally {
      pending.delete(form);
      if (submitter) submitter.disabled = false;
    }

    error.hidden = false;
    error.focus();
  });
})();
