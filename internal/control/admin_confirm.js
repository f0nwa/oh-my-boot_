(function () {
  'use strict';

  function isValid(form) {
    if (!form) return true;
    var check = form.querySelector('[data-admin-confirm-check]');
    var secret = form.querySelector('[data-admin-confirm-secret]');
    var okCheck = !check || check.checked;
    if (!secret) return okCheck;
    var val = secret.value.trim();
    var expect = (secret.getAttribute('data-expect') || '').trim();
    var okSecret = expect ? val.toLowerCase() === expect.toLowerCase() : val.length > 0;
    return okCheck && okSecret;
  }

  function update(form) {
    if (!form) return;
    var submit = form.querySelector('[data-admin-confirm-submit]');
    if (!submit) return;
    submit.disabled = !isValid(form);
  }

  function reset(root) {
    var scope = root || document;
    var forms = scope.matches && scope.matches('[data-admin-confirm-form]')
      ? [scope]
      : Array.prototype.slice.call(scope.querySelectorAll('[data-admin-confirm-form]'));
    forms.forEach(function (form) {
      var check = form.querySelector('[data-admin-confirm-check]');
      var secret = form.querySelector('[data-admin-confirm-secret]');
      if (check) check.checked = false;
      if (secret) secret.value = '';
      update(form);
    });
  }

  function setExpected(root, token) {
    if (!root) return;
    var val = (token || '').trim();
    root.querySelectorAll('[data-admin-confirm-expected-label]').forEach(function (el) {
      el.textContent = val;
    });
    root.querySelectorAll('[data-admin-confirm-secret][data-dynamic-expect]').forEach(function (inp) {
      inp.setAttribute('data-expect', val);
      inp.setAttribute('placeholder', val);
    });
    reset(root);
  }

  document.addEventListener('input', function (event) {
    var form = event.target && event.target.closest ? event.target.closest('[data-admin-confirm-form]') : null;
    if (form) update(form);
  });

  document.addEventListener('change', function (event) {
    var form = event.target && event.target.closest ? event.target.closest('[data-admin-confirm-form]') : null;
    if (form) update(form);
  });

  document.addEventListener('close', function (event) {
    var dialog = event.target;
    if (dialog && dialog.matches && dialog.matches('dialog')) {
      reset(dialog);
    }
  }, true);

  document.querySelectorAll('[data-admin-confirm-form]').forEach(update);

  window.OMBAdminConfirm = {
    isValid: isValid,
    update: update,
    reset: reset,
    setExpected: setExpected
  };
})();
