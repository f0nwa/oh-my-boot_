(function () {
  'use strict';

  var createDialog = document.getElementById('machine-create-dialog');
  var importDialog = document.getElementById('machine-import-dialog');
  var editDialog = document.getElementById('machine-edit-dialog');
  var ruleCreateDialog = document.getElementById('rule-create-dialog');
  var ruleEditDialog = document.getElementById('rule-edit-dialog');
  var editMachineInitial = null;
  var editSaveBtn = editDialog ? (editDialog.querySelector('[data-machine-edit-save]') || editDialog.querySelector('button[form="machine-edit-form"]')) : null;

  function syncMachineEditSave() {
    if (!editSaveBtn || !editMachineInitial) return;
    var nameInput = document.getElementById('edit-machine-name');
    var makerInput = document.getElementById('edit-machine-maker');
    var productInput = document.getElementById('edit-machine-product');
    var noteInput = document.getElementById('edit-machine-note');

    var curName = (nameInput ? nameInput.value : '').trim();
    var curMaker = (makerInput ? makerInput.value : '').trim();
    var curProduct = (productInput ? productInput.value : '').trim();
    var curNote = (noteInput ? noteInput.value : '').trim();

    var initName = (editMachineInitial.name || '').trim();
    var initMaker = (editMachineInitial.maker || '').trim();
    var initProduct = (editMachineInitial.product || '').trim();
    var initNote = (editMachineInitial.note || '').trim();

    var isDirty = curName !== initName ||
                  curMaker !== initMaker ||
                  curProduct !== initProduct ||
                  curNote !== initNote;
    editSaveBtn.disabled = !isDirty;
  }

  var editFormEl = document.getElementById('machine-edit-form');
  if (editFormEl) {
    editFormEl.addEventListener('input', syncMachineEditSave);
    editFormEl.addEventListener('change', syncMachineEditSave);
  }

  var ruleEditForm = document.getElementById('rule-edit-form');
  var ruleSaveBtn = ruleEditDialog ? ruleEditDialog.querySelector('button[form="rule-edit-form"]') : null;
  var ruleEditFields = ruleEditForm ? Array.from(ruleEditForm.querySelectorAll('input:not([type="hidden"]), textarea, select')) : [];
  var ruleEditInitial = null;

  function ruleFieldValue(field) {
    return field.type === 'checkbox' ? (field.checked ? '1' : '0') : field.value.trim();
  }

  function syncRuleEditSave() {
    if (!ruleSaveBtn || !ruleEditInitial) return;
    ruleSaveBtn.disabled = ruleEditFields.every(function (field, index) {
      return ruleFieldValue(field) === ruleEditInitial[index];
    });
  }

  if (ruleEditForm) {
    ruleEditForm.addEventListener('input', syncRuleEditSave);
    ruleEditForm.addEventListener('change', syncRuleEditSave);
  }

  // Auto-open dialog on validation error from server
  document.querySelectorAll('dialog[data-auto-open="true"]').forEach(function (dlg) {
    if (typeof dlg.showModal === 'function' && !dlg.open) {
      dlg.showModal();
    }
  });

  document.addEventListener('click', function (ev) {
    var addBtn = ev.target.closest('[data-machine-add-open]');
    if (addBtn && createDialog && typeof createDialog.showModal === 'function') {
      ev.preventDefault();
      createDialog.showModal();
      var macInput = createDialog.querySelector('input[name="mac"]');
      if (macInput) macInput.focus();
      return;
    }

    var importBtn = ev.target.closest('[data-machine-import-open]');
    if (importBtn && importDialog && typeof importDialog.showModal === 'function') {
      ev.preventDefault();
      importDialog.showModal();
      return;
    }

    var ruleAddBtn = ev.target.closest('[data-rule-add-open]');
    if (ruleAddBtn && ruleCreateDialog && typeof ruleCreateDialog.showModal === 'function') {
      ev.preventDefault();
      ruleCreateDialog.showModal();
      var titleField = ruleCreateDialog.querySelector('input[name="title"]') || ruleCreateDialog.querySelector('textarea[name="prefixes"]');
      if (titleField) titleField.focus();
      return;
    }

    var editBtn = ev.target.closest('[data-machine-edit-btn]');
    if (editBtn && editDialog && typeof editDialog.showModal === 'function') {
      ev.preventDefault();
      var machineId = editBtn.getAttribute('data-machine-id') || '';
      var mac = editBtn.getAttribute('data-mac') || '';
      var name = editBtn.getAttribute('data-name') || '';
      var maker = editBtn.getAttribute('data-maker') || '';
      var makerOrig = editBtn.getAttribute('data-maker-orig') || '';
      var product = editBtn.getAttribute('data-product') || '';
      var productOrig = editBtn.getAttribute('data-product-orig') || '';
      var note = editBtn.getAttribute('data-note') || '';

      var macEl = document.getElementById('edit-machine-mac');
      if (macEl) macEl.textContent = mac;

      var editForm = document.getElementById('machine-edit-form');
      if (editForm) {
        editForm.action = '/machines/' + machineId;
        editForm.setAttribute('data-target-row', 'm-' + machineId);
        var status = editForm.querySelector('[data-row-status]');
        if (status) status.hidden = true;
      }

      var deleteForm = document.getElementById('machine-delete-form');
      if (deleteForm) {
        deleteForm.action = '/machines/' + machineId + '/delete';
      }

      var nameInput = document.getElementById('edit-machine-name');
      if (nameInput) nameInput.value = name;

      var makerInput = document.getElementById('edit-machine-maker');
      if (makerInput) {
        makerInput.value = maker;
        makerInput.placeholder = makerOrig;
      }

      var productInput = document.getElementById('edit-machine-product');
      if (productInput) {
        productInput.value = product;
        productInput.placeholder = productOrig;
      }

      var noteInput = document.getElementById('edit-machine-note');
      if (noteInput) noteInput.value = note;

      editMachineInitial = {
        name: name,
        maker: maker,
        product: product,
        note: note
      };
      syncMachineEditSave();

      editDialog.showModal();
      if (nameInput) nameInput.focus();
      return;
    }

    var ruleEditBtn = ev.target.closest('[data-rule-edit-btn]');
    if (ruleEditBtn && ruleEditDialog && typeof ruleEditDialog.showModal === 'function') {
      ev.preventDefault();
      var ruleId = ruleEditBtn.getAttribute('data-id') || '';
      var prefixes = ruleEditBtn.getAttribute('data-prefixes') || '';
      var title = ruleEditBtn.getAttribute('data-title') || '';
      var ruleMaker = ruleEditBtn.getAttribute('data-maker') || '';
      var driver = ruleEditBtn.getAttribute('data-driver') || '';
      var ruleNote = ruleEditBtn.getAttribute('data-note') || '';

      if (ruleEditForm) {
        ruleEditForm.action = '/machine-rules/' + ruleId;
      }

      var ruleDeleteForm = document.getElementById('rule-delete-form');
      if (ruleDeleteForm) {
        ruleDeleteForm.action = '/machine-rules/' + ruleId + '/delete';
      }

      var titleInput = document.getElementById('edit-rule-title');
      if (titleInput) titleInput.value = title;

      var prefixesInput = document.getElementById('edit-rule-prefixes');
      if (prefixesInput) prefixesInput.value = prefixes;

      var ruleMakerInput = document.getElementById('edit-rule-maker');
      if (ruleMakerInput) ruleMakerInput.value = ruleMaker;

      var driverSelect = document.getElementById('edit-rule-driver');
      if (driverSelect) driverSelect.value = driver;

      var ruleNoteInput = document.getElementById('edit-rule-note');
      if (ruleNoteInput) ruleNoteInput.value = ruleNote;

      var sharedAdapterInput = document.getElementById('edit-rule-shared-adapter');
      if (sharedAdapterInput) sharedAdapterInput.checked = (ruleEditBtn.getAttribute('data-shared-adapter') === '1');

      ruleEditInitial = ruleEditFields.map(ruleFieldValue);
      syncRuleEditSave();

      ruleEditDialog.showModal();
      if (titleInput) titleInput.focus();
      return;
    }

    var closeBtn = ev.target.closest('[data-close-dialog]');
    if (closeBtn) {
      ev.preventDefault();
      var dlg = closeBtn.closest('dialog');
      if (dlg && typeof dlg.close === 'function') {
        dlg.close();
      }
      return;
    }
  });

  // Saves a machine row edited via dialog without reloading the page.
  if (!window.fetch || !window.DOMParser || !window.FormData || !window.URLSearchParams) return;
  document.addEventListener('submit', function (ev) {
    var form = ev.target;
    if (!form.matches || !form.matches('form[data-row-save]')) return;
    var rowId = form.getAttribute('data-target-row');
    var row = rowId ? document.getElementById(rowId) : form.closest('tr');
    if (!row || !row.id) return;
    ev.preventDefault();
    var dlg = form.closest('dialog');
    var button = (dlg ? (dlg.querySelector('[data-machine-edit-save]') || dlg.querySelector('button[form="' + form.id + '"]')) : null) || form.querySelector('button');
    if (button && button.disabled) {
      ev.preventDefault();
      return;
    }
    var status = form.querySelector('[data-row-status]');
    function fail(text) {
      if (status) { status.textContent = text || status.getAttribute('data-failed'); status.hidden = false; }
      if (button) button.disabled = false;
      syncMachineEditSave();
    }
    if (button) button.disabled = true;
    fetch(form.action, { method: 'POST', body: new URLSearchParams(new FormData(form)), credentials: 'same-origin', headers: { 'Accept': 'text/html' } })
      .then(function (res) {
        return res.text().then(function (html) {
          var doc = new DOMParser().parseFromString(html, 'text/html');
          if (!res.ok) {
            var err = doc.querySelector('.notice.error');
            return fail(err ? err.textContent : '');
          }
          if (button) button.disabled = false;
          var next = doc.getElementById(row.id);
          if (!next) { location.href = res.url; return; }
          row.replaceWith(next);
          if (dlg && typeof dlg.close === 'function') dlg.close();
          var saved = next.querySelector('[data-row-saved]');
          if (saved) saved.hidden = false;
          var counts = doc.querySelector('.machine-counts'), here = document.querySelector('.machine-counts');
          if (counts && here) here.innerHTML = counts.innerHTML;
          var link = next.querySelector('a');
          if (link) link.focus();
        });
      })
      .catch(function () { fail(''); });
  });

  // Dynamic live search as the user types
  var searchForm = document.querySelector('form.machine-search');
  var tableArea = document.getElementById('machines-table-area');
  var countsArea = document.querySelector('.machine-counts');
  var exportLink = document.querySelector('a.machine-export');

  if (searchForm && tableArea && window.fetch && window.DOMParser && window.AbortController) {
    var searchInput = searchForm.querySelector('input[name="q"]');
    var searchTimer, searchPending, searchSeq = 0;

    function setLoading(on) {
      searchForm.classList.toggle('is-loading', on);
      tableArea.classList.toggle('is-loading', on);
      if (searchInput) searchInput.setAttribute('aria-busy', on ? 'true' : 'false');
    }

    function runSearch(immediate) {
      var current = ++searchSeq;
      clearTimeout(searchTimer);
      if (searchPending) searchPending.abort();

      function exec() {
        var url = new URL(searchForm.action, window.location.href);
        var params = new URLSearchParams(new FormData(searchForm));
        if (!params.get('q')) params.delete('q');
        params.delete('offset');
        params.delete('partial');
        url.search = params.toString();
        searchPending = new AbortController();
        setLoading(true);

        fetch(url, { credentials: 'same-origin', signal: searchPending.signal, headers: { 'Accept': 'text/html' } })
          .then(function (res) {
            if (!res.ok) throw new Error('search failed');
            return res.text();
          })
          .then(function (html) {
            if (current !== searchSeq) return;
            var doc = new DOMParser().parseFromString(html, 'text/html');
            var nextTable = doc.getElementById('machines-table-area');
            var nextCounts = doc.querySelector('.machine-counts');
            var nextExport = doc.querySelector('a.machine-export');

            if (nextTable && tableArea) {
              tableArea.innerHTML = nextTable.innerHTML;
              if (typeof window.initInfiniteScroll === 'function') window.initInfiniteScroll();
              document.dispatchEvent(new Event('omb:bulk-sync'));
            }
            if (nextCounts && countsArea) {
              countsArea.innerHTML = nextCounts.innerHTML;
            }
            if (nextExport && exportLink) {
              exportLink.href = nextExport.href;
            }
            if (window.history && window.history.replaceState) {
              window.history.replaceState(null, '', url);
            }
            setLoading(false);
          })
          .catch(function (err) {
            if (current === searchSeq) {
              setLoading(false);
            }
          });
      }

      if (immediate) {
        exec();
      } else {
        searchTimer = setTimeout(exec, 150);
      }
    }

    if (searchInput) {
      searchInput.addEventListener('input', function () {
        runSearch(false);
      });
    }

    searchForm.addEventListener('submit', function (ev) {
      ev.preventDefault();
      runSearch(true);
    });
  }
})();
