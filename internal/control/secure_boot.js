(function () {
  'use strict';

  var setupDialog = document.getElementById('sb-setup-dialog');
  var disableDialog = document.getElementById('sb-disable-dialog');
  var restoreDialog = document.getElementById('sb-archive-restore-dialog');
  var deleteDialog = document.getElementById('sb-archive-delete-dialog');

  function selectTab(tab) {
    if (!setupDialog) return;
    var target = tab || 'gen';
    setupDialog.querySelectorAll('[data-sb-tab]').forEach(function (btn) {
      var active = btn.getAttribute('data-sb-tab') === target;
      btn.classList.toggle('is-active', active);
      btn.setAttribute('aria-selected', active ? 'true' : 'false');
    });
    setupDialog.querySelectorAll('[data-sb-panel]').forEach(function (panel) {
      panel.hidden = panel.getAttribute('data-sb-panel') !== target;
    });
  }

  function resetConfirm(dialog) {
    if (window.OMBAdminConfirm && typeof window.OMBAdminConfirm.reset === 'function') {
      window.OMBAdminConfirm.reset(dialog);
    }
  }

  function openArchiveDialog(dialog, formAttr, subjectAttr, shaAttr, prefixAttr, expectAttr, actionSuffix, trigger) {
    if (!dialog || typeof dialog.showModal !== 'function') return;
    var id = trigger.getAttribute('data-id') || '';
    var subject = trigger.getAttribute('data-subject') || '';
    var sha = trigger.getAttribute('data-sha') || '';
    var prefix = trigger.getAttribute('data-prefix') || '';
    var form = dialog.querySelector('[' + formAttr + ']');
    var subjectEl = dialog.querySelector('[' + subjectAttr + ']');
    var shaEl = dialog.querySelector('[' + shaAttr + ']');
    var prefixEl = dialog.querySelector('[' + prefixAttr + ']');
    var expectEl = dialog.querySelector('[' + expectAttr + ']');
    if (form) {
      form.setAttribute('action', '/certificates/secure-boot/archive/' + encodeURIComponent(id) + '/' + actionSuffix);
    }
    if (subjectEl) {
      subjectEl.textContent = subject;
    }
    if (shaEl) {
      shaEl.textContent = sha ? 'SHA-256: ' + sha : '';
    }
    if (prefixEl) {
      prefixEl.textContent = prefix;
    }
    if (expectEl) {
      expectEl.setAttribute('data-expect', prefix);
      expectEl.setAttribute('placeholder', prefix);
    }
    resetConfirm(dialog);
    dialog.showModal();
  }

  document.addEventListener('click', function (event) {
    var openBtn = event.target.closest('[data-sb-open]');
    if (openBtn && setupDialog && typeof setupDialog.showModal === 'function') {
      event.preventDefault();
      selectTab(openBtn.getAttribute('data-sb-open') || 'gen');
      resetConfirm(setupDialog);
      setupDialog.showModal();
      return;
    }

    var tabBtn = event.target.closest('[data-sb-tab]');
    if (tabBtn && setupDialog) {
      event.preventDefault();
      selectTab(tabBtn.getAttribute('data-sb-tab') || 'gen');
      return;
    }

    var disableBtn = event.target.closest('[data-sb-disable-open]');
    if (disableBtn && disableDialog && typeof disableDialog.showModal === 'function') {
      event.preventDefault();
      resetConfirm(disableDialog);
      disableDialog.showModal();
      return;
    }

    var restoreBtn = event.target.closest('[data-sb-archive-restore]');
    if (restoreBtn) {
      event.preventDefault();
      openArchiveDialog(
        restoreDialog,
        'data-sb-restore-form',
        'data-sb-restore-subject',
        'data-sb-restore-sha',
        'data-sb-restore-prefix',
        'data-sb-restore-expect',
        'activate',
        restoreBtn
      );
      return;
    }

    var deleteBtn = event.target.closest('[data-sb-archive-delete]');
    if (deleteBtn) {
      event.preventDefault();
      openArchiveDialog(
        deleteDialog,
        'data-sb-delete-form',
        'data-sb-delete-subject',
        'data-sb-delete-sha',
        'data-sb-delete-prefix',
        'data-sb-delete-expect',
        'delete',
        deleteBtn
      );
      return;
    }

    var closeBtn = event.target.closest('[data-close-dialog]');
    if (closeBtn) {
      event.preventDefault();
      var dialog = closeBtn.closest('dialog');
      if (dialog && typeof dialog.close === 'function') {
        dialog.close();
      }
      return;
    }
  });
})();
