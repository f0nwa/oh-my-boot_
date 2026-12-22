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
