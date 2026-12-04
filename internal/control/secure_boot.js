(function () {
  'use strict';

  var setupDialog = document.getElementById('sb-setup-dialog');
  var disableDialog = document.getElementById('sb-disable-dialog');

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

  document.addEventListener('click', function (event) {
    var openBtn = event.target.closest('[data-sb-open]');
    if (openBtn && setupDialog && typeof setupDialog.showModal === 'function') {
      event.preventDefault();
      selectTab(openBtn.getAttribute('data-sb-open') || 'gen');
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
      disableDialog.showModal();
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
