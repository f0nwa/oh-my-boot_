// oh my boot_ — клиентский модуль асинхронных блоков
(function () {
  'use strict';

  var activeControllers = new Set();
  var blockControllers = new WeakMap();

  var english = {
    'Загрузка…': 'Loading…',
    'Не удалось загрузить данные': 'Failed to load data',
    'Повторить': 'Retry'
  };

  function tr(text) {
    return (document.documentElement && document.documentElement.lang === 'en')
      ? (english[text] || text)
      : text;
  }

  function loadAsyncBlock(el) {
    if (!el || !el.getAttribute) return;
    var url = el.getAttribute('data-async-url');
    if (!url) return;

    var prev = blockControllers.get(el);
    if (prev) {
      prev.abort();
      activeControllers.delete(prev);
      blockControllers.delete(el);
    }

    var controller = new AbortController();
    activeControllers.add(controller);
    blockControllers.set(el, controller);

    function renderLoading(target) {
      var wrap = document.createElement('div');
      wrap.className = 'async-block-loading';
      var spin = document.createElement('span');
      spin.className = 'search-spinner';
      spin.setAttribute('aria-hidden', 'true');
      wrap.append(spin, document.createTextNode(' ' + tr('Загрузка…')));
      target.replaceChildren(wrap);
    }

    function renderError(target) {
      var wrap = document.createElement('div');
      wrap.className = 'async-block-error';
      var msg = document.createElement('span');
      msg.className = 'error';
      msg.textContent = tr('Не удалось загрузить данные');
      var btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'btn';
      btn.setAttribute('data-async-retry', '');
      btn.textContent = '↻ ' + tr('Повторить');
      wrap.append(msg, document.createTextNode(' '), btn);
      target.replaceChildren(wrap);
    }

    el.setAttribute('aria-busy', 'true');
    el.dataset.loading = 'true';
    renderLoading(el);

    fetch(url, {
      credentials: 'same-origin',
      headers: { 'Accept': 'text/html' },
      signal: controller.signal
    })
      .then(function (res) {
        if (!res.ok) throw new Error('HTTP ' + res.status);
        return res.text();
      })
      .then(function (html) {
        if (!el.isConnected) return;
        el.removeAttribute('aria-busy');
        el.removeAttribute('data-loading');
        el.dataset.loaded = 'true';
        el.innerHTML = html;
        if (el.id === 'menu-versions-content') {
          var tableWrap = el.querySelector('[data-can-clear]');
          var clearOpenBtn = document.querySelector('[data-menu-history-clear-open]');
          if (tableWrap && clearOpenBtn) {
            clearOpenBtn.hidden = tableWrap.getAttribute('data-can-clear') !== '1';
          }
          var sha = tableWrap ? tableWrap.getAttribute('data-clear-sha') : '';
          if (sha) {
            var clearDlg = document.getElementById('menu-history-clear-dialog');
            if (clearDlg && window.OMBAdminConfirm && typeof window.OMBAdminConfirm.setExpected === 'function') {
              window.OMBAdminConfirm.setExpected(clearDlg, sha);
            } else {
              var shaEl = document.querySelector('[data-menu-clear-sha]');
              if (shaEl) shaEl.textContent = sha;
              var shaInput = document.querySelector('#menu-history-clear-dialog [name="confirm_sha256"]');
              if (shaInput) shaInput.placeholder = sha;
            }
          }
        }
        if (typeof window.initInfiniteScroll === 'function') {
          window.initInfiniteScroll();
        }
      })
      .catch(function (err) {
        if (err && err.name === 'AbortError') return;
        if (!el.isConnected) return;
        el.removeAttribute('aria-busy');
        el.removeAttribute('data-loading');
        renderError(el);
      })
      .finally(function () {
        activeControllers.delete(controller);
        if (blockControllers.get(el) === controller) {
          blockControllers.delete(el);
        }
      });
  }

  function cancelAsyncBlock(el) {
    if (!el) return;
    var controller = blockControllers.get(el);
    if (controller) {
      controller.abort();
      activeControllers.delete(controller);
      blockControllers.delete(el);
    }
    el.removeAttribute('aria-busy');
    el.removeAttribute('data-loading');
  }

  function isInsideClosedDialog(el) {
    var dlg = el.closest('dialog');
    return dlg !== null && !dlg.open;
  }

  function onDialogOpen(dlg) {
    if (!dlg) return;
    enableLightDismiss(dlg);
    captureDialogSnapshot(dlg);
    var blocks = dlg.querySelectorAll('[data-async-url]');
    blocks.forEach(function (el) {
      if (el.dataset.loaded !== 'true' && el.dataset.loading !== 'true') {
        loadAsyncBlock(el);
      }
    });
  }

  var supportsClosedBy = typeof HTMLDialogElement !== 'undefined' && 'closedBy' in HTMLDialogElement.prototype;
  var backdropDownDialog = null;
  var dialogSnapshots = typeof WeakMap === 'function' ? new WeakMap() : null;

  function getEditableFields(dlg) {
    if (!dlg || typeof dlg.querySelectorAll !== 'function') return [];
    var nodes = dlg.querySelectorAll('input, select, textarea');
    var fields = [];
    for (var i = 0; i < nodes.length; i++) {
      var el = nodes[i];
      var type = (el.type || '').toLowerCase();
      if (type === 'hidden' || type === 'search' || type === 'submit' || type === 'button' || type === 'reset') continue;
      if (el.disabled) continue;
      fields.push(el);
    }
    return fields;
  }

  function hasEditableFields(dlg) {
    if (!dlg || dlg.tagName !== 'DIALOG') return false;
    if (typeof dlg.getAttribute === 'function' && dlg.getAttribute('data-light-dismiss') === 'always') return false;
    return getEditableFields(dlg).length > 0;
  }

  function captureDialogSnapshot(dlg) {
    if (!dialogSnapshots || !dlg) return;
    var fields = getEditableFields(dlg);
    if (!fields.length) {
      dialogSnapshots.delete(dlg);
      return;
    }
    var snap = [];
    for (var i = 0; i < fields.length; i++) {
      var el = fields[i];
      var type = (el.type || '').toLowerCase();
      snap.push({
        el: el,
        isToggle: type === 'checkbox' || type === 'radio',
        isFile: type === 'file',
        checked: !!el.checked,
        value: el.value || '',
        fileCount: (type === 'file' && el.files) ? el.files.length : 0
      });
    }
    dialogSnapshots.set(dlg, snap);
  }

  function isDialogDirty(dlg) {
    if (!dlg) return false;
    if (typeof dlg._ombIsDirty === 'function' && dlg._ombIsDirty()) return true;
    if (!dialogSnapshots) return false;
    var snap = dialogSnapshots.get(dlg);
    if (!snap) return false;
    for (var i = 0; i < snap.length; i++) {
      var item = snap[i];
      if (item.isToggle) {
        if (!!item.el.checked !== item.checked) return true;
      } else if (item.isFile) {
        var curFiles = item.el.files ? item.el.files.length : 0;
        if (curFiles !== item.fileCount || (item.el.value || '') !== item.value) return true;
      } else {
        if ((item.el.value || '') !== item.value) return true;
      }
    }
    return false;
  }

  function enableLightDismiss(dlg) {
    if (!dlg || dlg.tagName !== 'DIALOG') return;
    if (supportsClosedBy && typeof dlg.hasAttribute === 'function' && !dlg.hasAttribute('closedby')) {
      dlg.setAttribute('closedby', hasEditableFields(dlg) ? 'closerequest' : 'any');
    }
  }

  function isBackdropPoint(dlg, ev) {
    if (!dlg || ev.target !== dlg || !dlg.open) return false;
    if (typeof dlg.getBoundingClientRect !== 'function') return false;
    var rect = dlg.getBoundingClientRect();
    if (rect.width === 0 && rect.height === 0) return false;
    return (
      ev.clientX < rect.left ||
      ev.clientX > rect.right ||
      ev.clientY < rect.top ||
      ev.clientY > rect.bottom
    );
  }

  function onBackdropPointerDown(ev) {
    if (typeof ev.button === 'number' && ev.button !== 0) {
      backdropDownDialog = null;
      return;
    }
    if (ev.target && ev.target.tagName === 'DIALOG' && isBackdropPoint(ev.target, ev)) {
      backdropDownDialog = ev.target;
    } else {
      backdropDownDialog = null;
    }
  }

  var backdropDownEvent = (typeof window !== 'undefined' && 'PointerEvent' in window) ? 'pointerdown' : 'mousedown';
  document.addEventListener(backdropDownEvent, onBackdropPointerDown, true);
  window.addEventListener('blur', function () {
    backdropDownDialog = null;
  });

  function onDialogClose(dlg) {
    if (!dlg) return;
    if (dialogSnapshots) dialogSnapshots.delete(dlg);
    var blocks = dlg.querySelectorAll('[data-async-url]');
    blocks.forEach(function (el) {
      cancelAsyncBlock(el);
    });
  }

  function initAsyncBlocks(root) {
    var scope = root || document;
    var blocks = scope.querySelectorAll('[data-async-url]');
    blocks.forEach(function (el) {
      if (!isInsideClosedDialog(el) && el.dataset.loaded !== 'true' && el.dataset.loading !== 'true') {
        loadAsyncBlock(el);
      }
    });
  }

  document.addEventListener('omb:menu-fragments', function () {
    var dialog = document.getElementById('menu-versions-dialog');
    if (dialog && dialog.open) onDialogOpen(dialog);
  });

  // Делегированный обработчик клика на [data-async-retry]
  document.addEventListener('click', function (ev) {
    var retryBtn = ev.target.closest('[data-async-retry]');
    if (!retryBtn) return;
    var el = retryBtn.closest('[data-async-url]');
    if (!el) return;
    ev.preventDefault();
    loadAsyncBlock(el);
  });

  // Делегированный обработчик открытия диалога версий меню и закрытия диалогов
  document.addEventListener('click', function (ev) {
    var downDlg = backdropDownDialog;
    backdropDownDialog = null;

    var rollbackBtn = ev.target.closest('[data-menu-rollback-open]');
    if (rollbackBtn) {
      var rollbackDialog = document.getElementById('menu-rollback-dialog');
      if (rollbackDialog) {
        var version = rollbackBtn.getAttribute('data-menu-rollback-open');
        rollbackDialog.querySelector('[name="id"]').value = version;
        rollbackDialog.querySelector('[data-rollback-version]').textContent = '#' + version;
        if (!rollbackDialog.open) {
          if (typeof rollbackDialog.showModal === 'function') rollbackDialog.showModal();
          else rollbackDialog.setAttribute('open', '');
        }
      }
      return;
    }

    var clearBtn = ev.target.closest('[data-menu-history-clear-open]');
    if (clearBtn) {
      var clearDialog = document.getElementById('menu-history-clear-dialog');
      if (clearDialog) {
        if (window.OMBAdminConfirm && typeof window.OMBAdminConfirm.reset === 'function') {
          window.OMBAdminConfirm.reset(clearDialog);
        }
        enableLightDismiss(clearDialog);
        if (!clearDialog.open) {
          if (typeof clearDialog.showModal === 'function') clearDialog.showModal();
          else clearDialog.setAttribute('open', '');
        }
      }
      return;
    }

    var menuVersionsBtn = ev.target.closest('[data-menu-versions-open]');
    if (menuVersionsBtn) {
      var dlg = document.getElementById('menu-versions-dialog');
      if (dlg) {
        if (!dlg.open) {
          if (typeof dlg.showModal === 'function') dlg.showModal();
          else dlg.setAttribute('open', '');
        }
        onDialogOpen(dlg);
      }
      return;
    }

    var closeBtn = ev.target.closest('[data-close-dialog]');
    if (closeBtn) {
      var d = closeBtn.closest('dialog');
      if (d) {
        if (typeof d.close === 'function') d.close();
        else d.removeAttribute('open');
        onDialogClose(d);
      }
      return;
    }

    if (ev.target && ev.target.tagName === 'DIALOG' && ev.target.open) {
      if (supportsClosedBy && ev.target.closedBy === 'any') return;
      if (typeof ev.target.getAttribute === 'function' && ev.target.getAttribute('closedby') === 'none') return;
      if (ev.target === downDlg && isBackdropPoint(ev.target, ev)) {
        if (isDialogDirty(ev.target)) return;
        var cancelEv = typeof Event === 'function' ? new Event('cancel', { cancelable: true }) : null;
        if (!cancelEv || ev.target.dispatchEvent(cancelEv)) {
          if (typeof ev.target.close === 'function') ev.target.close();
          else ev.target.removeAttribute('open');
          onDialogClose(ev.target);
        }
      }
    }
  });

  // Перехват вызовов showModal и close у диалогов
  if (typeof HTMLDialogElement !== 'undefined') {
    var origShowModal = HTMLDialogElement.prototype.showModal;
    if (origShowModal) {
      HTMLDialogElement.prototype.showModal = function () {
        enableLightDismiss(this);
        origShowModal.apply(this, arguments);
        onDialogOpen(this);
      };
    }
    var origClose = HTMLDialogElement.prototype.close;
    if (origClose) {
      HTMLDialogElement.prototype.close = function () {
        origClose.apply(this, arguments);
        onDialogClose(this);
      };
    }
  }

  // Событие close у нативных диалогов
  document.addEventListener('close', function (ev) {
    backdropDownDialog = null;
    if (ev.target && ev.target.tagName === 'DIALOG') {
      onDialogClose(ev.target);
    }
  }, true);

  // MutationObserver для отслеживания открытия/закрытия диалогов
  if (typeof MutationObserver !== 'undefined') {
    var dialogObserver = new MutationObserver(function (mutations) {
      mutations.forEach(function (m) {
        if (m.type === 'attributes' && m.attributeName === 'open') {
          var target = m.target;
          if (target && target.tagName === 'DIALOG') {
            if (target.open) {
              onDialogOpen(target);
            } else {
              onDialogClose(target);
            }
          }
        }
      });
    });

    var startObserving = function () {
      if (document.body) {
        dialogObserver.observe(document.body, {
          attributes: true,
          subtree: true,
          attributeFilter: ['open']
        });
      }
    };

    if (document.readyState === 'loading') {
      document.addEventListener('DOMContentLoaded', startObserving);
    } else {
      startObserving();
    }
  }

  // Отмена активных запросов при уходе со страницы
  window.addEventListener('pagehide', function () {
    activeControllers.forEach(function (c) {
      c.abort();
    });
    activeControllers.clear();
  });

  // Экспорт функций в глобальную область
  window.loadAsyncBlock = loadAsyncBlock;
  window.cancelAsyncBlock = cancelAsyncBlock;
  window.initAsyncBlocks = initAsyncBlocks;

  // Инициализация при загрузке документа
  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', function () {
      initAsyncBlocks();
    });
  } else {
    initAsyncBlocks();
  }
})();
