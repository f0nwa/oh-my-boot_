(function () {
  'use strict';

  var uploadDialog = document.getElementById('answer-upload-dialog');
  var winUploadTitle = document.getElementById('answer-upload-title-input');
  var winUploadFile = document.getElementById('answer-upload-file-input');
  var winAutoTitle = '';
  var ubuntuUploadDialog = document.getElementById('ubuntu-upload-dialog');
  var ubuntuUploadTitle = document.getElementById('ubuntu-upload-title-input');
  var ubuntuUploadFile = document.getElementById('ubuntu-upload-file-input');
  var ubuntuAutoTitle = '';
  var metaDialog = document.getElementById('answer-metadata-dialog');
  var metaForm = metaDialog ? metaDialog.querySelector('form') : null;
  var metaTitleInput = document.getElementById('answer-meta-title-input');
  var metaDescInput = document.getElementById('answer-meta-desc-input');
  var metaDescCount = document.getElementById('answer-meta-desc-count');
  var metaSave = metaDialog ? metaDialog.querySelector('[data-answer-metadata-save]') : null;
  var metaKind = document.getElementById('answer-meta-kind');
  var metaID = document.getElementById('answer-meta-id');
  var metaSHA = document.getElementById('answer-meta-sha');
  var metaReturnInput = metaForm ? metaForm.querySelector('input[name="return_to"]') : null;
  var metaInitialTitle = '';
  var metaInitialDesc = '';

  function normalizeDescForCompare(val) {
    return (val || '').replace(/\r\n/g, '\n').replace(/\r/g, '\n').trim();
  }

  function syncMetadataSubmit() {
    if (!metaTitleInput || !metaSave) return;
    var title = metaTitleInput.value.trim();
    var titleLen = Array.from(title).length;
    var rawDesc = metaDescInput ? metaDescInput.value : '';
    var rawDescLen = Array.from(rawDesc).length;
    var desc = normalizeDescForCompare(rawDesc);
    var descLen = Array.from(desc).length;
    if (metaDescCount) {
      metaDescCount.textContent = rawDescLen + ' / 400';
    }
    var unchanged = title === metaInitialTitle && desc === metaInitialDesc;
    metaSave.disabled = !title || titleLen > 80 || descLen > 400 || unchanged;
  }

  if (metaTitleInput) {
    metaTitleInput.addEventListener('input', syncMetadataSubmit);
  }
  if (metaDescInput) {
    metaDescInput.addEventListener('input', syncMetadataSubmit);
  }

  var searchForm = document.querySelector('[data-answers-search]');
  var tableArea = document.getElementById('answers-table-area');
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
        url.search = params.toString();
        searchPending = new AbortController();
        setLoading(true);

        fetch(url, { credentials: 'same-origin', signal: searchPending.signal, headers: { 'Accept': 'text/html' } })
          .then(function (res) {
            if (!res.ok || res.redirected) throw new Error('search failed');
            return res.text();
          })
          .then(function (html) {
            if (current !== searchSeq) return;
            var doc = new DOMParser().parseFromString(html, 'text/html');
            var nextArea = doc.getElementById('answers-table-area');
            if (nextArea && tableArea) {
              tableArea.innerHTML = nextArea.innerHTML;
              document.dispatchEvent(new Event('omb:bulk-sync'));
            }
            if (window.history && window.history.replaceState) {
              window.history.replaceState(null, '', url);
            }
            setLoading(false);
          })
          .catch(function () {
            if (current === searchSeq) setLoading(false);
          });
      }

      if (immediate) exec();
      else searchTimer = setTimeout(exec, 150);
    }

    if (searchInput) {
      searchInput.addEventListener('input', function () { runSearch(false); });
    }
    searchForm.addEventListener('submit', function (ev) {
      ev.preventDefault();
      runSearch(true);
    });
  }

  if (winUploadFile && winUploadTitle) {
    winUploadFile.addEventListener('change', function () {
      var file = winUploadFile.files && winUploadFile.files[0];
      if (!file) return;
      var current = winUploadTitle.value.trim();
      if (current && current !== winAutoTitle) return;
      var base = file.name.replace(/\.xml$/i, '').trim();
      if (!base || /^(auto)?unattend$/i.test(base)) return;
      if (base.length > 80) base = base.slice(0, 80);
      winAutoTitle = base;
      winUploadTitle.value = base;
    });
  }

  if (ubuntuUploadFile && ubuntuUploadTitle) {
    ubuntuUploadFile.addEventListener('change', function () {
      var file = ubuntuUploadFile.files && ubuntuUploadFile.files[0];
      if (!file) return;
      var current = ubuntuUploadTitle.value.trim();
      if (current && current !== ubuntuAutoTitle) return;
      var base = file.name.replace(/\.(ya?ml|txt)$/i, '').trim();
      if (!base || base.toLowerCase() === 'user-data') return;
      if (base.length > 80) base = base.slice(0, 80);
      ubuntuAutoTitle = base;
      ubuntuUploadTitle.value = base;
    });
  }

  document.addEventListener('click', function (event) {
    var copyYamlBtn = event.target.closest('[data-copy-yaml]');
    if (copyYamlBtn) {
      var pre = document.getElementById('autoinstall-yaml');
      if (pre) {
        var text = pre.textContent || '';
        var original = copyYamlBtn.getAttribute('data-orig') || copyYamlBtn.textContent;
        copyYamlBtn.setAttribute('data-orig', original);
        var done = function () {
          copyYamlBtn.textContent = copyYamlBtn.getAttribute('data-copied') || 'Copied';
          setTimeout(function () { copyYamlBtn.textContent = original; }, 1600);
        };
        if (navigator.clipboard && navigator.clipboard.writeText) {
          navigator.clipboard.writeText(text).then(done, function () {});
        }
      }
      return;
    }

    var ubuntuUploadBtn = event.target.closest('[data-ubuntu-upload-open]');
    if (ubuntuUploadBtn && ubuntuUploadDialog && typeof ubuntuUploadDialog.showModal === 'function') {
      event.preventDefault();
      var uForm = ubuntuUploadDialog.querySelector('form');
      if (uForm) uForm.reset();
      ubuntuAutoTitle = '';
      var uPopover = ubuntuUploadBtn.closest('[popover]');
      if (uPopover && typeof uPopover.hidePopover === 'function') uPopover.hidePopover();
      ubuntuUploadDialog.showModal();
      if (ubuntuUploadTitle) ubuntuUploadTitle.focus();
      return;
    }
    var linuxUploadBtn = event.target.closest('[data-linux-upload-open]');
    var linuxUploadDialog = document.getElementById('linux-answer-upload-dialog');
    if (linuxUploadBtn && linuxUploadDialog && typeof linuxUploadDialog.showModal === 'function') {
      event.preventDefault();
      var lForm = linuxUploadDialog.querySelector('form');
      if (lForm) lForm.reset();
      var fmt = linuxUploadBtn.getAttribute('data-linux-format') || 'preseed';
      var fmtInput = linuxUploadDialog.querySelector('#linux-upload-format-input');
      if (fmtInput) fmtInput.value = fmt;
      var dlgTitle = linuxUploadDialog.querySelector('#linux-upload-title');
      if (dlgTitle) {
        if (fmt === 'kickstart') {
          dlgTitle.textContent = linuxUploadDialog.getAttribute('data-title-kickstart') || 'Загрузить Kickstart';
        } else if (fmt === 'alterator') {
          dlgTitle.textContent = linuxUploadDialog.getAttribute('data-title-alterator') || 'Загрузить Alterator';
        } else {
          dlgTitle.textContent = linuxUploadDialog.getAttribute('data-title-preseed') || 'Загрузить Preseed';
        }
      }
      var lPopover = linuxUploadBtn.closest('[popover]');
      if (lPopover && typeof lPopover.hidePopover === 'function') lPopover.hidePopover();
      linuxUploadDialog.showModal();
      var lTitle = linuxUploadDialog.querySelector('#linux-upload-title-input');
      if (lTitle) lTitle.focus();
      return;
    }
    var metaBtn = event.target.closest('[data-answer-metadata-open]');
    if (metaBtn && metaDialog && metaForm && metaTitleInput && typeof metaDialog.showModal === 'function') {
      var metaMenu = metaBtn.closest('[popover]');
      if (metaMenu && typeof metaMenu.hidePopover === 'function') metaMenu.hidePopover();
      var kind = metaBtn.getAttribute('data-meta-kind') || 'windows';
      var id = metaBtn.getAttribute('data-meta-id') || '0';
      var title = (metaBtn.getAttribute('data-meta-title') || '').trim();
      var desc = normalizeDescForCompare(metaBtn.getAttribute('data-meta-description') || '');
      var sha = (metaBtn.getAttribute('data-meta-sha') || '').trim();
      var ret = metaBtn.getAttribute('data-meta-return');
      metaForm.action = '/answers/' + encodeURIComponent(kind) + '/' + encodeURIComponent(id) + '/metadata';
      if (metaReturnInput && ret) metaReturnInput.value = ret;
      if (metaKind) metaKind.textContent = kind === 'ubuntu' ? 'Ubuntu' : 'Windows';
      if (metaID) metaID.textContent = '№ ' + id;
      if (metaSHA) {
        metaSHA.textContent = '';
        if (sha) {
          metaSHA.hidden = false;
          if (typeof window !== 'undefined' && typeof window.ombCreateSHAChip === 'function') {
            metaSHA.appendChild(window.ombCreateSHAChip(sha));
          } else {
            metaSHA.textContent = sha.length > 8 ? sha.slice(0, 4) + '…' + sha.slice(-4) : sha;
            metaSHA.title = sha;
          }
        } else {
          metaSHA.hidden = true;
        }
      }
      metaInitialTitle = title;
      metaInitialDesc = desc;
      metaTitleInput.value = title;
      if (metaDescInput) metaDescInput.value = desc;
      syncMetadataSubmit();
      metaDialog.showModal();
      metaTitleInput.focus();
      metaTitleInput.select();
      return;
    }

    var deleteBtn = event.target.closest('[data-answer-delete-open]');
    if (deleteBtn) {
      var deleteDialog = document.getElementById(deleteBtn.getAttribute('data-answer-delete-open'));
      var menu = deleteBtn.closest('[popover]');
      if (menu && typeof menu.hidePopover === 'function') menu.hidePopover();
      if (deleteDialog && typeof deleteDialog.showModal === 'function') deleteDialog.showModal();
      return;
    }

    var uploadBtn = event.target.closest('[data-answer-upload-open]');
    if (uploadBtn && uploadDialog && typeof uploadDialog.showModal === 'function') {
      event.preventDefault();
      var form = uploadDialog.querySelector('form');
      if (form) {
        form.reset();
      }
      winAutoTitle = '';
      var popover = uploadBtn.closest('[popover]');
      if (popover && typeof popover.hidePopover === 'function') {
        popover.hidePopover();
      }
      uploadDialog.showModal();
      var firstInput = uploadDialog.querySelector('input[name="title"]');
      if (firstInput) {
        firstInput.focus();
      }
      return;
    }

    var closeBtn = event.target.closest('[data-close-dialog]');
    if (closeBtn) {
      var dialog = closeBtn.closest('dialog');
      if (dialog && typeof dialog.close === 'function') {
        event.preventDefault();
        dialog.close();
      }
      return;
    }
  });
})();

(function () {
  'use strict';
  var dialog = document.getElementById('answer-check-dialog');
  if (!dialog) return;
  var form = document.getElementById('answer-check-form');
  var error = dialog.querySelector('[data-check-error]');
  var list = dialog.querySelector('[data-check-history-list]');
  var more = dialog.querySelector('[data-check-more]');
  var submit = dialog.querySelector('[data-check-submit]');
  var viewClose = dialog.querySelector('[data-check-view-close]');
  var profileWrap = dialog.querySelector('[data-check-profile-wrap]');
  var profileSelect = form ? form.querySelector('select[name="windows_profile_id"]') : null;
  var editBanner = dialog.querySelector('[data-check-edit-banner]');
  var editBannerText = dialog.querySelector('[data-check-edit-banner-text]');
  var editCancelBtn = dialog.querySelector('[data-check-edit-cancel]');
  var formCancelBtn = dialog.querySelector('[data-check-form-cancel]');
  var formHint = dialog.querySelector('[data-check-form-hint]');
  var endpoint = '', digest = '', next = 0, serial = 0, saving = false;
  var isWindows = false, canRecord = false, openedForRecord = false;
  var editingCheckID = 0, openMenuID = 0, deletingCheckID = 0, mutated = false;
  var checksByID = {};
  var historyRequest;

  function showError(message) {
    error.textContent = message;
    error.hidden = !message;
  }

  function formatStamp(iso) {
    if (!iso) return '';
    return new Date(iso).toLocaleString(document.documentElement.lang || 'ru');
  }

  function clearTempProfileOption() {
    if (!profileSelect) return;
    var temp = profileSelect.querySelector('option[data-temp-profile]');
    if (temp) temp.remove();
  }

  function syncFormMode() {
    if (editingCheckID > 0) {
      var check = checksByID[editingCheckID];
      form.hidden = false;
      viewClose.hidden = true;
      if (editBanner) editBanner.hidden = false;
      if (editBannerText && check) {
        editBannerText.textContent = dialog.dataset.editBanner + ' · ' + check.author + ' · ' + formatStamp(check.created_at);
      }
      if (submit) submit.textContent = dialog.dataset.editSubmit;
      if (formHint) formHint.textContent = dialog.dataset.editHint;
    } else {
      if (editBanner) editBanner.hidden = true;
      form.hidden = !(openedForRecord && canRecord);
      viewClose.hidden = !form.hidden;
      if (submit) submit.textContent = dialog.dataset.recordSubmit;
      if (formHint) formHint.textContent = dialog.dataset.recordHint;
    }
    var entries = list.querySelectorAll('.answer-check-entry');
    entries.forEach(function (el) {
      el.classList.toggle('is-editing', Number(el.dataset.checkEntryId) === editingCheckID);
    });
  }

  function startEditCheck(checkID) {
    var check = checksByID[checkID];
    if (!check || !check.can_manage) return;
    openMenuID = 0;
    deletingCheckID = 0;
    editingCheckID = check.id;
    showError('');
    form.reset();
    clearTempProfileOption();
    if (isWindows && profileSelect) {
      var pid = check.windows_profile_id ? String(check.windows_profile_id) : '';
      if (pid && !profileSelect.querySelector('option[value="' + pid + '"]')) {
        var opt = document.createElement('option');
        opt.value = pid;
        opt.textContent = check.profile_title || ('#' + pid);
        opt.setAttribute('data-temp-profile', '1');
        profileSelect.appendChild(opt);
      }
      profileSelect.value = pid;
    }
    var radio = form.querySelector('input[name="result"][value="' + check.result + '"]');
    if (radio) radio.checked = true;
    form.elements.machine.value = check.machine || '';
    form.elements.comment.value = check.comment || '';
    form.elements.sha256.value = check.sha256 || digest;
    renderEntriesMenusAndConfirms();
    syncFormMode();
    dialog.scrollTop = 0;
    if (form.elements.comment) form.elements.comment.focus();
  }

  function cancelEditMode() {
    editingCheckID = 0;
    clearTempProfileOption();
    form.reset();
    form.elements.sha256.value = digest;
    showError('');
    syncFormMode();
  }

  function buildEntry(check) {
    checksByID[check.id] = check;
    var entry = document.createElement('article');
    entry.className = 'answer-check-entry';
    entry.dataset.checkEntryId = String(check.id);
    if (editingCheckID === check.id) entry.classList.add('is-editing');

    var top = document.createElement('div');
    top.className = 'answer-check-top';

    var result = document.createElement('span');
    result.textContent = check.result === 'success' ? dialog.dataset.success : dialog.dataset.failure;
    if (check.result === 'failure') result.className = 'check-failure';
    top.appendChild(result);

    if (check.can_manage) {
      var wrap = document.createElement('div');
      wrap.className = 'answer-check-menu-wrap';

      var menuBtn = document.createElement('button');
      menuBtn.type = 'button';
      menuBtn.className = 'answer-check-menu-btn';
      menuBtn.textContent = '☰';
      menuBtn.setAttribute('aria-label', dialog.dataset.actionsLabel);
      menuBtn.setAttribute('aria-expanded', openMenuID === check.id ? 'true' : 'false');
      menuBtn.dataset.checkMenuToggle = String(check.id);
      wrap.appendChild(menuBtn);

      var pop = document.createElement('div');
      pop.className = 'answer-check-menu-pop';
      pop.hidden = openMenuID !== check.id;
      pop.dataset.checkMenuPop = String(check.id);

      var editBtn = document.createElement('button');
      editBtn.type = 'button';
      editBtn.className = 'row-menu-item';
      editBtn.textContent = dialog.dataset.editLabel;
      editBtn.dataset.checkEntryEdit = String(check.id);
      pop.appendChild(editBtn);

      var delBtn = document.createElement('button');
      delBtn.type = 'button';
      delBtn.className = 'row-menu-item row-menu-danger';
      delBtn.textContent = dialog.dataset.deleteLabel;
      delBtn.dataset.checkEntryDelete = String(check.id);
      pop.appendChild(delBtn);

      wrap.appendChild(pop);
      top.appendChild(wrap);
    }

    entry.appendChild(top);

    if (check.profile_title) {
      var profile = document.createElement('small');
      profile.className = 'answer-check-image';
      profile.textContent = check.profile_title;
      entry.appendChild(profile);
    }
    var meta = document.createElement('small');
    meta.textContent = check.author + ' · ' + formatStamp(check.created_at);
    if (check.updated_at) {
      var editedSpan = document.createElement('span');
      editedSpan.className = 'answer-check-edited';
      editedSpan.textContent = ' · ' + dialog.dataset.editedPrefix + ' ' + formatStamp(check.updated_at);
      meta.appendChild(editedSpan);
    }
    entry.appendChild(meta);
    if (check.sha256 !== digest) {
      var old = document.createElement('small');
      old.textContent = dialog.dataset.old;
      entry.appendChild(old);
    }
    [check.machine, check.comment].forEach(function (text) {
      if (!text) return;
      var p = document.createElement('p');
      p.textContent = text;
      entry.appendChild(p);
    });

    if (check.can_manage) {
      var confirmBox = document.createElement('div');
      confirmBox.className = 'answer-check-delete-confirm';
      confirmBox.hidden = deletingCheckID !== check.id;
      confirmBox.dataset.checkDeleteConfirm = String(check.id);

      var confirmText = document.createElement('span');
      confirmText.textContent = dialog.dataset.deleteConfirm;
      confirmBox.appendChild(confirmText);

      var btns = document.createElement('div');
      btns.className = 'answer-check-delete-btns';

      var cancelDel = document.createElement('button');
      cancelDel.type = 'button';
      cancelDel.className = 'btn';
      cancelDel.textContent = dialog.dataset.cancelLabel;
      cancelDel.dataset.checkDeleteCancel = String(check.id);
      btns.appendChild(cancelDel);

      var okDel = document.createElement('button');
      okDel.type = 'button';
      okDel.className = 'btn btn-danger';
      okDel.textContent = dialog.dataset.deleteLabel;
      okDel.dataset.checkDeleteSubmit = String(check.id);
      btns.appendChild(okDel);

      confirmBox.appendChild(btns);
      entry.appendChild(confirmBox);
    }

    return entry;
  }

  function appendCheck(check) {
    list.appendChild(buildEntry(check));
  }

  function renderEntriesMenusAndConfirms() {
    list.querySelectorAll('[data-check-menu-pop]').forEach(function (pop) {
      var id = Number(pop.dataset.checkMenuPop);
      pop.hidden = openMenuID !== id;
    });
    list.querySelectorAll('[data-check-menu-toggle]').forEach(function (btn) {
      var id = Number(btn.dataset.checkMenuToggle);
      btn.setAttribute('aria-expanded', openMenuID === id ? 'true' : 'false');
    });
    list.querySelectorAll('[data-check-delete-confirm]').forEach(function (box) {
      var id = Number(box.dataset.checkDeleteConfirm);
      box.hidden = deletingCheckID !== id;
    });
  }

  async function readHistory(append, editing) {
    var current = serial;
    if (historyRequest) historyRequest.abort();
    historyRequest = new AbortController();
    more.disabled = true;
    if (!append) {
      checksByID = {};
      list.textContent = dialog.dataset.loading;
    }
    try {
      var response = await fetch(endpoint + (append ? '?before=' + next : ''), {
        credentials: 'same-origin', signal: historyRequest.signal, headers: {'Accept': 'application/json'}
      });
      if (!response.ok) throw new Error(await response.text());
      var data = await response.json();
      if (current !== serial || !dialog.open) return;
      if (!append) list.textContent = '';
      (data.checks || []).forEach(appendCheck);
      if (!list.childNodes.length) list.textContent = dialog.dataset.empty;
      next = data.next || 0;
      more.hidden = !next;
      if (!append) {
        canRecord = !!data.can_record;
        openedForRecord = !!editing;
        form.elements.sha256.value = digest;
        syncFormMode();
        if (!form.hidden && editingCheckID === 0) {
          var firstRadio = form.querySelector('input[type=radio]');
          if (firstRadio) firstRadio.focus();
        }
      }
    } catch (failure) {
      if (failure.name === 'AbortError' || current !== serial) return;
      if (!append) list.textContent = '';
      showError(dialog.dataset.loadError);
    } finally {
      if (current === serial) more.disabled = false;
    }
  }

  async function deleteCheck(checkID) {
    if (saving) return;
    saving = true;
    showError('');
    try {
      var body = new URLSearchParams();
      body.set('csrf', form.elements.csrf.value);
      var response = await fetch(endpoint + '/' + encodeURIComponent(checkID) + '/delete', {
        method: 'POST',
        credentials: 'same-origin',
        headers: {'Accept': 'application/json'},
        body: body
      });
      if (!response.ok) {
        var rejected = new Error();
        rejected.userMessage = (await response.text()).trim() || dialog.dataset.deleteError;
        throw rejected;
      }
      var data = await response.json();
      if (!data.ok) throw new Error(dialog.dataset.deleteError);
      mutated = true;
      deletingCheckID = 0;
      openMenuID = 0;
      if (editingCheckID === checkID) cancelEditMode();
      delete checksByID[checkID];
      var node = list.querySelector('[data-check-entry-id="' + checkID + '"]');
      if (node) node.remove();
      if (!list.querySelector('.answer-check-entry')) {
        list.textContent = dialog.dataset.empty;
      }
    } catch (failure) {
      showError(failure.userMessage || dialog.dataset.deleteError);
    } finally {
      saving = false;
    }
  }

  document.addEventListener('click', function (event) {
    var trigger = event.target.closest('[data-answer-check-open], [data-answer-history]');
    if (trigger) {
      if (saving) return;
      var menu = trigger.closest('[popover]');
      if (menu && typeof menu.hidePopover === 'function') menu.hidePopover();
      serial++;
      endpoint = '/answers/' + encodeURIComponent(trigger.dataset.checkKind) + '/' + encodeURIComponent(trigger.dataset.checkId) + '/checks';
      digest = trigger.dataset.checkSha;
      next = 0;
      editingCheckID = 0;
      openMenuID = 0;
      deletingCheckID = 0;
      mutated = false;
      isWindows = trigger.dataset.checkKind === 'windows';
      if (profileWrap) profileWrap.hidden = !isWindows;
      if (profileSelect) profileSelect.disabled = !isWindows;
      clearTempProfileOption();
      form.reset();
      form.hidden = true;
      if (editBanner) editBanner.hidden = true;
      viewClose.hidden = false;
      more.hidden = true;
      showError('');
      dialog.querySelector('.answer-check-title').textContent = trigger.dataset.checkTitle;
      dialog.showModal();
      readHistory(false, trigger.hasAttribute('data-answer-check-open'));
      return;
    }

    if (!dialog.open) return;

    var menuToggle = event.target.closest('[data-check-menu-toggle]');
    if (menuToggle) {
      var mid = Number(menuToggle.dataset.checkMenuToggle);
      openMenuID = openMenuID === mid ? 0 : mid;
      renderEntriesMenusAndConfirms();
      return;
    }

    var editEntryBtn = event.target.closest('[data-check-entry-edit]');
    if (editEntryBtn) {
      startEditCheck(Number(editEntryBtn.dataset.checkEntryEdit));
      return;
    }

    var delEntryBtn = event.target.closest('[data-check-entry-delete]');
    if (delEntryBtn) {
      var did = Number(delEntryBtn.dataset.checkEntryDelete);
      openMenuID = 0;
      if (editingCheckID > 0) cancelEditMode();
      deletingCheckID = did;
      renderEntriesMenusAndConfirms();
      return;
    }

    var delCancelBtn = event.target.closest('[data-check-delete-cancel]');
    if (delCancelBtn) {
      deletingCheckID = 0;
      renderEntriesMenusAndConfirms();
      return;
    }

    var delSubmitBtn = event.target.closest('[data-check-delete-submit]');
    if (delSubmitBtn) {
      deleteCheck(Number(delSubmitBtn.dataset.checkDeleteSubmit));
      return;
    }

    if (event.target.closest('[data-check-edit-cancel]')) {
      cancelEditMode();
      return;
    }

    if (event.target.closest('[data-check-form-cancel]')) {
      if (editingCheckID > 0) {
        cancelEditMode();
      } else {
        dialog.close();
      }
      return;
    }

    if (openMenuID !== 0 && !event.target.closest('.answer-check-menu-wrap')) {
      openMenuID = 0;
      renderEntriesMenusAndConfirms();
    }
  });

  more.addEventListener('click', function () { showError(''); readHistory(true, openedForRecord); });
  dialog.addEventListener('close', function () {
    serial++;
    if (historyRequest) historyRequest.abort();
    openMenuID = 0;
    deletingCheckID = 0;
    editingCheckID = 0;
    if (mutated) {
      mutated = false;
      window.location.reload();
    }
  });

  form.addEventListener('submit', async function (event) {
    event.preventDefault();
    if (saving || !form.reportValidity()) return;
    saving = true;
    submit.disabled = true;
    showError('');
    try {
      var targetURL = editingCheckID > 0
        ? endpoint + '/' + encodeURIComponent(editingCheckID) + '/edit'
        : endpoint;
      var response = await fetch(targetURL, {
        method: 'POST',
        credentials: 'same-origin',
        headers: {'Accept': 'application/json'},
        body: new URLSearchParams(new FormData(form))
      });
      if (!response.ok) {
        var rejected = new Error();
        rejected.userMessage = (await response.text()).trim() || dialog.dataset.saveError;
        throw rejected;
      }
      // Require the JSON acknowledgement, including when a login redirect returned HTML.
      var data = await response.json();
      if (!data.ok) throw new Error(dialog.dataset.saveError);
      if (editingCheckID > 0 && data.check) {
        mutated = true;
        var updatedID = editingCheckID;
        cancelEditMode();
        var oldNode = list.querySelector('[data-check-entry-id="' + updatedID + '"]');
        if (oldNode) {
          oldNode.replaceWith(buildEntry(data.check));
        }
      } else {
        window.location.reload();
      }
    } catch (failure) {
      showError(failure.userMessage || dialog.dataset.saveError);
    } finally {
      saving = false;
      submit.disabled = false;
    }
  });
})();
