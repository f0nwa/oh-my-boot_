(function () {
  'use strict';

  var uploadDialog = document.getElementById('os-driver-upload-dialog');
  var openUploadBtn = document.getElementById('os-driver-open-upload');
  var uploadForm = document.getElementById('os-driver-upload-form');
  var slugInput = document.getElementById('os-driver-slug');
  var titleInput = document.getElementById('os-driver-title');
  var descInput = document.getElementById('os-driver-desc');
  var commonCheck = document.getElementById('os-driver-common');
  var patternsWrap = document.getElementById('os-driver-patterns-wrap');
  var patternsInput = document.getElementById('os-driver-patterns');
  var zipRadio = document.getElementById('os-driver-kind-zip');
  var folderRadio = document.getElementById('os-driver-kind-folder');
  var zipInput = document.getElementById('os-driver-zip-file');
  var folderInput = document.getElementById('os-driver-folder-files');
  var zipWrap = document.getElementById('os-driver-zip-wrap');
  var folderWrap = document.getElementById('os-driver-folder-wrap');
  var progressWrap = document.getElementById('os-driver-upload-progress');
  var progressBar = document.getElementById('os-driver-upload-bar');
  var progressText = document.getElementById('os-driver-upload-status');
  var errorBox = document.getElementById('os-driver-upload-error');
  var submitBtn = document.getElementById('os-driver-upload-submit');

  function toggleUploadKind() {
    if (!zipWrap || !folderWrap) return;
    var isFolder = folderRadio && folderRadio.checked;
    zipWrap.hidden = isFolder;
    folderWrap.hidden = !isFolder;
  }

  function toggleCommonPatterns(chk, wrap) {
    if (!chk || !wrap) return;
    wrap.hidden = chk.checked;
  }

  function suggestSlugFromName(name) {
    return (name || '')
      .replace(/\.zip$/i, '')
      .trim()
      .replace(/\s+/g, '_')
      .replace(/[^A-Za-z0-9._-]/g, '')
      .replace(/^\.+/, '')
      .slice(0, 120);
  }

  if (openUploadBtn && uploadDialog) {
    openUploadBtn.addEventListener('click', function () {
      if (errorBox) {
        errorBox.hidden = true;
        errorBox.textContent = '';
      }
      if (progressWrap) progressWrap.hidden = true;
      if (submitBtn) submitBtn.disabled = false;
      uploadDialog.showModal();
    });
  }

  if (zipRadio) zipRadio.addEventListener('change', toggleUploadKind);
  if (folderRadio) folderRadio.addEventListener('change', toggleUploadKind);
  if (commonCheck) {
    commonCheck.addEventListener('change', function () {
      toggleCommonPatterns(commonCheck, patternsWrap);
      if (commonCheck.checked && slugInput && !slugInput.value.trim()) {
        slugInput.value = '_common';
      }
    });
  }

  if (zipInput) {
    zipInput.addEventListener('change', function () {
      if (zipInput.files && zipInput.files[0] && slugInput && !slugInput.value.trim()) {
        slugInput.value = suggestSlugFromName(zipInput.files[0].name);
      }
    });
  }
  if (folderInput) {
    folderInput.addEventListener('change', function () {
      if (folderInput.files && folderInput.files[0] && slugInput && !slugInput.value.trim()) {
        var rel = folderInput.files[0].webkitRelativePath || folderInput.files[0].name;
        var top = rel.split('/')[0];
        slugInput.value = suggestSlugFromName(top);
      }
    });
  }

  if (uploadForm) {
    uploadForm.addEventListener('submit', function (ev) {
      ev.preventDefault();
      if (errorBox) {
        errorBox.hidden = true;
        errorBox.textContent = '';
      }
      var slug = (slugInput ? slugInput.value : '').trim();
      if (!slug) {
        if (errorBox) {
          errorBox.textContent = uploadForm.dataset.errSlug || 'Укажите имя папки пакета';
          errorBox.hidden = false;
        }
        return;
      }
      var isFolder = folderRadio && folderRadio.checked;
      var fd = new FormData();
      if (isFolder) {
        var files = folderInput ? folderInput.files : null;
        if (!files || !files.length) {
          if (errorBox) {
            errorBox.textContent = uploadForm.dataset.errFiles || 'Выберите папку с драйверами';
            errorBox.hidden = false;
          }
          return;
        }
        for (var i = 0; i < files.length; i++) {
          var f = files[i];
          fd.append('file', f, f.webkitRelativePath || f.name);
        }
      } else {
        var zip = zipInput && zipInput.files ? zipInput.files[0] : null;
        if (!zip) {
          if (errorBox) {
            errorBox.textContent = uploadForm.dataset.errZip || 'Выберите ZIP-архив с драйверами';
            errorBox.hidden = false;
          }
          return;
        }
        fd.append('archive', zip, zip.name);
      }

      var params = new URLSearchParams();
      params.set('slug', slug);
      if (titleInput && titleInput.value.trim()) params.set('title', titleInput.value.trim());
      if (descInput && descInput.value.trim()) params.set('description', descInput.value.trim());
      if (commonCheck && commonCheck.checked) params.set('is_common', '1');
      if (patternsInput && patternsInput.value.trim()) params.set('model_patterns', patternsInput.value.trim());

      var csrf = uploadForm.dataset.csrf || '';
      var xhr = new XMLHttpRequest();
      xhr.open('POST', '/drivers/os/import?' + params.toString(), true);
      if (csrf) xhr.setRequestHeader('X-CSRF-Token', csrf);

      if (progressWrap) progressWrap.hidden = false;
      if (progressBar) progressBar.style.width = '0%';
      if (progressText) progressText.textContent = uploadForm.dataset.txtUploading || 'Загрузка...';
      if (submitBtn) submitBtn.disabled = true;

      xhr.upload.onprogress = function (e) {
        if (e.lengthComputable && e.total > 0) {
          var pct = Math.min(100, Math.round((e.loaded / e.total) * 100));
          if (progressBar) progressBar.style.width = pct + '%';
          if (progressText) {
            progressText.textContent = pct < 100
              ? (uploadForm.dataset.txtUploading || 'Загрузка...') + ' ' + pct + '%'
              : (uploadForm.dataset.txtUnpacking || 'Распаковка и индексация...');
          }
        }
      };

      xhr.onload = function () {
        if (xhr.status >= 200 && xhr.status < 300) {
          window.location.href = '/drivers?tab=os&message=' + encodeURIComponent(uploadForm.dataset.txtDone || 'Пакет драйверов ОС загружен');
          return;
        }
        if (submitBtn) submitBtn.disabled = false;
        var msg = 'HTTP ' + xhr.status;
        try {
          var parsed = JSON.parse(xhr.responseText);
          if (parsed && parsed.error) msg = parsed.error;
        } catch (_) {}
        if (errorBox) {
          errorBox.textContent = msg;
          errorBox.hidden = false;
        }
      };

      xhr.onerror = function () {
        if (submitBtn) submitBtn.disabled = false;
        if (errorBox) {
          errorBox.textContent = uploadForm.dataset.errNet || 'Ошибка сети при загрузке';
          errorBox.hidden = false;
        }
      };

      xhr.send(fd);
    });
  }

  // Model-binding edit dialog.
  var editDialog = document.getElementById('os-driver-edit-dialog');
  var editForm = document.getElementById('os-driver-edit-form');
  var editSlugLabel = document.getElementById('os-driver-edit-slug');
  var editTitle = document.getElementById('os-driver-edit-title');
  var editDesc = document.getElementById('os-driver-edit-desc');
  var editCommon = document.getElementById('os-driver-edit-common');
  var editPatternsWrap = document.getElementById('os-driver-edit-patterns-wrap');
  var editPatterns = document.getElementById('os-driver-edit-patterns');

  if (editCommon) {
    editCommon.addEventListener('change', function () {
      toggleCommonPatterns(editCommon, editPatternsWrap);
    });
  }

  document.querySelectorAll('.os-driver-edit-btn').forEach(function (btn) {
    btn.addEventListener('click', function () {
      if (!editDialog || !editForm) return;
      editForm.action = '/drivers/os/' + encodeURIComponent(btn.dataset.id) + '/metadata';
      if (editSlugLabel) editSlugLabel.textContent = btn.dataset.slug || '';
      if (editTitle) editTitle.value = btn.dataset.title || '';
      if (editDesc) editDesc.value = btn.dataset.description || '';
      if (editCommon) {
        editCommon.checked = btn.dataset.common === '1';
        toggleCommonPatterns(editCommon, editPatternsWrap);
      }
      if (editPatterns) editPatterns.value = btn.dataset.patterns || '';
      editDialog.showModal();
    });
  });

  // Known machine model suggestion buttons inside both upload and edit dialogs.
  document.querySelectorAll('.os-model-suggest-btn').forEach(function (btn) {
    btn.addEventListener('click', function () {
      var targetId = btn.dataset.target;
      var ta = targetId ? document.getElementById(targetId) : null;
      if (!ta) return;
      var val = (btn.dataset.pattern || '').trim();
      if (!val) return;
      var lines = ta.value.split(/\r?\n/).map(function (s) { return s.trim(); }).filter(Boolean);
      if (lines.indexOf(val) === -1) {
        lines.push(val);
        ta.value = lines.join('\n');
      }
    });
  });

  // Dialog open/close helpers for the OS drivers tab.
  document.addEventListener('click', function (ev) {
    var closeBtn = ev.target.closest('[data-close-dialog]');
    if (closeBtn) {
      var dlg = closeBtn.closest('dialog');
      if (dlg && dlg.open) dlg.close();
      return;
    }
    var openBtn = ev.target.closest('[data-dialog-open]');
    if (openBtn) {
      var target = document.getElementById(openBtn.dataset.dialogOpen);
      if (target && typeof target.showModal === 'function') target.showModal();
    }
  });

  // Client-side multi-token live search for OS driver packs.
  var osSearchForm = document.querySelector('[data-os-driver-search]');
  var osSearchInput = document.getElementById('os-driver-q');
  var osTableWrap = document.querySelector('[data-os-driver-table]');
  var osEmpty = document.getElementById('os-driver-empty');
  if (osSearchForm) {
    osSearchForm.addEventListener('submit', function (ev) { ev.preventDefault(); });
  }
  if (osSearchInput) {
    osSearchInput.addEventListener('input', function () {
      var tokens = osSearchInput.value.trim().toLowerCase().split(/\s+/).filter(Boolean);
      var rows = document.querySelectorAll('[data-os-driver-row]');
      var visible = 0;
      rows.forEach(function (row) {
        var text = (row.textContent || '').toLowerCase();
        var match = tokens.length === 0 || tokens.every(function (tok) { return text.indexOf(tok) !== -1; });
        row.hidden = !match;
        if (match) visible++;
      });
      if (osTableWrap) osTableWrap.hidden = visible === 0 && rows.length > 0;
      if (osEmpty) osEmpty.hidden = visible > 0 || rows.length === 0;
    });
  }

  // Copy SMB/SFTP address buttons.
  document.querySelectorAll('.os-copy-btn').forEach(function (btn) {
    btn.addEventListener('click', function () {
      var text = btn.dataset.copy || '';
      if (!text || !navigator.clipboard) return;
      navigator.clipboard.writeText(text).then(function () {
        var orig = btn.textContent;
        btn.textContent = btn.dataset.copied || 'Скопировано';
        setTimeout(function () { btn.textContent = orig; }, 1500);
      });
    });
  });
})();
