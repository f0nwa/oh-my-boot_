(function () {
  'use strict';

  function isEnglish() {
    return (document.documentElement.lang || '').toLowerCase().indexOf('en') === 0;
  }

  function isValid(form) {
    if (!form) return true;
    var check = form.querySelector('[data-admin-confirm-check]');
    var anyGroup = form.querySelectorAll('[data-admin-confirm-any]');
    var secret = form.querySelector('[data-admin-confirm-secret]');
    var okCheck = !check || check.checked;
    var okAny = anyGroup.length === 0 || Array.prototype.some.call(anyGroup, function (el) {
      return !el.disabled && el.checked;
    });
    if (!secret) return okCheck && okAny;
    var val = secret.value.trim();
    var expect = (secret.getAttribute('data-expect') || '').trim();
    var okSecret = expect ? val.toLowerCase() === expect.toLowerCase() : val.length > 0;
    return okCheck && okAny && okSecret;
  }

  function update(form) {
    if (!form) return;
    var submit = form.querySelector('[data-admin-confirm-submit]');
    if (!submit) return;
    submit.disabled = form.dataset.adminConfirmBusy === '1' || !isValid(form);
  }

  function clearError(form) {
    if (!form) return;
    form.querySelectorAll('[data-admin-confirm-error]').forEach(function (el) {
      el.remove();
    });
    var secret = form.querySelector('[data-admin-confirm-secret]');
    if (secret) {
      secret.classList.remove('is-invalid');
      secret.removeAttribute('aria-invalid');
    }
  }

  function showError(form, message, focusSecret) {
    if (!form) return;
    var errEl = form.querySelector('[data-admin-confirm-error]');
    if (!errEl) {
      errEl = document.createElement('p');
      errEl.className = 'field-error';
      errEl.setAttribute('data-admin-confirm-error', '');
      errEl.setAttribute('role', 'alert');
      var secret = form.querySelector('[data-admin-confirm-secret]');
      var label = secret && secret.closest ? secret.closest('label') : null;
      var zone = form.querySelector('.sb-danger-zone, .admin-confirm-warn');
      var actions = form.querySelector('.user-dialog-actions');
      if (label && label.parentNode) {
        label.insertAdjacentElement('afterend', errEl);
      } else if (zone) {
        zone.appendChild(errEl);
      } else if (actions && actions.parentNode) {
        actions.insertAdjacentElement('beforebegin', errEl);
      } else {
        form.appendChild(errEl);
      }
    }
    errEl.textContent = message;
    if (focusSecret) {
      var secretInput = form.querySelector('[data-admin-confirm-secret]');
      if (secretInput) {
        secretInput.classList.add('is-invalid');
        secretInput.setAttribute('aria-invalid', 'true');
        secretInput.focus();
      }
    }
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
      form.dataset.adminConfirmBusy = '';
      clearError(form);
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

  function buildBody(form, submitter) {
    var fd;
    try {
      fd = submitter ? new FormData(form, submitter) : new FormData(form);
    } catch (_) {
      fd = new FormData(form);
      if (submitter && submitter.name) {
        fd.append(submitter.name, submitter.value || '');
      }
    }
    var enctype = (form.getAttribute('enctype') || '').toLowerCase();
    if (enctype === 'multipart/form-data') {
      return fd;
    }
    var params = new URLSearchParams();
    fd.forEach(function (val, key) {
      params.append(key, String(val));
    });
    return params;
  }

  function extractError(resp) {
    var fallback = isEnglish() ? 'Operation failed' : 'Ошибка выполнения операции';
    var ct = (resp.headers.get('Content-Type') || '').toLowerCase();
    if (ct.indexOf('application/json') !== -1) {
      return resp.json().then(function (data) {
        return (data && (data.detail || data.error)) || fallback;
      }).catch(function () {
        return fallback;
      });
    }
    if (ct.indexOf('text/plain') !== -1) {
      return resp.text().then(function (txt) {
        return (txt || '').trim() || fallback;
      }).catch(function () {
        return fallback;
      });
    }
    return Promise.resolve(fallback);
  }

  function restoreButtons(form, buttons) {
    form.dataset.adminConfirmBusy = '';
    buttons.forEach(function (item) {
      item.el.disabled = item.wasDisabled;
    });
    update(form);
    var secret = form.querySelector('[data-admin-confirm-secret]');
    if (secret) {
      secret.dispatchEvent(new Event('input', { bubbles: true }));
    }
  }

  document.addEventListener('input', function (event) {
    var form = event.target && event.target.closest ? event.target.closest('[data-admin-confirm-form]') : null;
    if (!form) return;
    if (event.isTrusted) clearError(form);
    update(form);
  });

  document.addEventListener('change', function (event) {
    var form = event.target && event.target.closest ? event.target.closest('[data-admin-confirm-form]') : null;
    if (!form) return;
    if (event.isTrusted) clearError(form);
    update(form);
  });

  document.addEventListener('submit', function (event) {
    if (event.defaultPrevented) return;
    var form = event.target && event.target.matches && event.target.matches('[data-admin-confirm-form]')
      ? event.target
      : null;
    if (!form) return;
    if (!isValid(form)) {
      event.preventDefault();
      update(form);
      return;
    }
    if (form.dataset.adminConfirmBusy === '1') {
      event.preventDefault();
      return;
    }
    event.preventDefault();
    clearError(form);

    var buttons = Array.prototype.slice.call(form.querySelectorAll('button[type="submit"], input[type="submit"]'))
      .map(function (el) {
        var wasDisabled = el.disabled;
        el.disabled = true;
        return { el: el, wasDisabled: wasDisabled };
      });
    form.dataset.adminConfirmBusy = '1';

    var body = buildBody(form, event.submitter || null);
    var action = form.getAttribute('action') || window.location.href;

    fetch(action, {
      method: 'POST',
      body: body,
      credentials: 'same-origin',
      headers: { Accept: 'application/json' }
    })
      .then(function (resp) {
        if (resp.redirected) {
          window.location.assign(resp.url);
          return;
        }
        if (resp.ok) {
          var ct = (resp.headers.get('Content-Type') || '').toLowerCase();
          if (ct.indexOf('application/json') !== -1) {
            return resp.json().then(function (data) {
              if (data && data.redirect) {
                window.location.assign(data.redirect);
              } else {
                window.location.reload();
              }
            }).catch(function () {
              window.location.reload();
            });
          }
          window.location.reload();
          return;
        }
        return extractError(resp).then(function (msg) {
          var isSecretError = resp.status === 403;
          if (isSecretError) {
            var secret = form.querySelector('[data-admin-confirm-secret]');
            if (secret) secret.value = '';
          }
          restoreButtons(form, buttons);
          showError(form, msg, isSecretError);
        });
      })
      .catch(function () {
        restoreButtons(form, buttons);
        showError(
          form,
          isEnglish() ? 'Failed to reach the server' : 'Не удалось связаться с сервером',
          false
        );
      });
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
    setExpected: setExpected,
    clearError: clearError,
    showError: showError
  };
})();
