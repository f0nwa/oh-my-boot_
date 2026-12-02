(function () {
  'use strict';

  if (typeof window.fetch !== 'function') return;

  const pending = new WeakSet();
  const batchAttempts = new WeakMap();
  const { submitError, canceledMessage } = document.currentScript.dataset;
  const statusURL = new URL(window.location.href);
  const operationID = statusURL.searchParams.get('operation');

  if (window.OMB?.watchOperation && operationID && operationID.startsWith('task:') && !document.querySelector('[data-ops-local-status]')) {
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
        const message = operation.error || canceledMessage;
        fail(operation.kind === 'batch_delete' && operation.detail && operation.detail !== message
          ? operation.detail + '. ' + message : message);
        return;
      }
      const count = operation.items_total ? ' · ' + (operation.items_done || 0) + '/' + operation.items_total : '';
      status.textContent = (operation.stage_label || operation.title) + count;
      status.hidden = false;
    }, () => fail(submitError));
  }

  async function recoverBatchSubmission(submissionID) {
    for (let attempt = 0; attempt < 3; attempt++) {
      try {
        const snapshot = await window.OMB.pollOperations();
        if (snapshot) {
          const { items } = snapshot;
          const match = items.find((item) => item.kind === 'batch_delete' && item.meta?.submission_id === submissionID);
          if (match) return match;
        }
      } catch {
        // The original POST may still be reaching the queue.
      }
      if (attempt < 2) await new Promise((resolve) => window.setTimeout(resolve, 400));
    }
    return null;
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

    const menu = form.dataset.opsAsyncForm === 'menu';
    const prepare = form.dataset.opsAsyncForm === 'prepare';
    const batch = form.hasAttribute('data-ops-batch-delete');
    if (!window.OMB?.pollOperations) return;
    const menuStatus = (sending, result) => {
      if (menu) document.dispatchEvent(new CustomEvent('omb:menu-submit', { detail: { sending, result } }));
    };
    if (batch && typeof window.crypto?.randomUUID !== 'function') return;
    const submitter = event.submitter;
    const body = new URLSearchParams(new FormData(form, submitter));
    let submissionID = '';
    if (batch) {
      const payload = body.toString();
      const previous = batchAttempts.get(form);
      submissionID = previous?.payload === payload ? previous.id : window.crypto.randomUUID().replaceAll('-', '');
      batchAttempts.set(form, { payload, id: submissionID });
    }
    event.preventDefault();
    pending.add(form);
    if (submitter) submitter.disabled = true;
    menuStatus(true);

    const errorTarget = form.dataset.opsErrorTarget;
    let error = errorTarget ? document.getElementById(errorTarget) : null;
    error ??= form.querySelector('[data-ops-form-error]');
    if (!error) {
      error = document.createElement('p');
      error.className = 'field-error';
      error.dataset.opsFormError = '';
      error.setAttribute('role', 'alert');
      error.tabIndex = -1;
      form.prepend(error);
    }
    error.hidden = true;
    const accept = (id, target, result) => {
      if (batch) {
        batchAttempts.delete(form);
        form.dispatchEvent(new CustomEvent('omb:batch-accepted', {
          bubbles: true, detail: { items: body.getAll('item') },
        }));
      }
      const dialog = form.closest('dialog');
      if (dialog && dialog.open) dialog.close();
      if (menu) {
        menuStatus(false, result);
        return;
      }
      const nextURL = new URL(target, window.location.href);
      nextURL.searchParams.set('operation', id);
      window.location.assign(nextURL);
    };
    try {
      const headers = { Accept: 'application/json' };
      if (submissionID) headers['X-OMB-Submission-ID'] = submissionID;
      const response = await fetch(form.action, {
        method: 'POST',
        headers,
        mode: 'same-origin',
        body,
      });
      if (response.redirected) {
        window.location.assign(response.url);
        return;
      }
      if (prepare && response.status === 202) {
        const dialog = form.closest('dialog');
        if (dialog?.open) dialog.close();
        if (typeof form.closest('[popover]')?.hidePopover === 'function') form.closest('[popover]').hidePopover();
        await window.OMB.pollOperations({ afterMutation: true });
        return;
      }
      const target = response.headers.get('Location');
      if (response.status === 202 && target) {
        const result = await response.json();
        accept(result.operation.id, target, result);
        return;
      }

      const failure = response.headers.get('Content-Type')?.includes('application/json')
        ? await response.json() : {};
      if (batch && response.status >= 400 && response.status < 500) batchAttempts.delete(form);
      error.textContent = failure.detail || failure.error || submitError;
    } catch {
      if (submissionID) {
        const existing = await recoverBatchSubmission(submissionID);
        if (existing) {
          const current = new URL(window.location.href);
          current.searchParams.delete('message');
          accept(existing.id, current);
          return;
        }
      }
      error.textContent = submitError;
    } finally {
      pending.delete(form);
      if (submitter && !menu) submitter.disabled = false;
      menuStatus(false);
    }

    error.hidden = false;
    error.focus();
  });
})();
