(function () {
  'use strict';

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

  function formatSize(bytes) {
    var n = Number(bytes) || 0;
    if (n <= 0) return '—';
    var isEn = (document.documentElement.lang || '').toLowerCase().indexOf('en') === 0;
    var units = isEn ? ['B', 'KB', 'MB', 'GB', 'TB'] : ['Б', 'КБ', 'МБ', 'ГБ', 'ТБ'];
    var idx = 0;
    var val = n;
    while (val >= 1024 && idx < units.length - 1) {
      val /= 1024;
      idx++;
    }
    var txt = idx === 0 ? String(Math.round(val)) : val.toFixed(val >= 10 ? 1 : 2).replace(/\.0+$/, '').replace(/(\.\d*[1-9])0+$/, '$1');
    if (!isEn) txt = txt.replace('.', ',');
    return txt + ' ' + units[idx];
  }

  function appendPatternLine(ta, pattern) {
    if (!ta || !pattern) return;
    var val = pattern.trim();
    if (!val) return;
    var lines = ta.value.split(/\r?\n/).map(function (s) { return s.trim(); }).filter(Boolean);
    var lower = val.toLowerCase();
    var exists = lines.some(function (l) { return l.toLowerCase() === lower; });
    if (!exists) {
      lines.push(val);
      ta.value = lines.join('\n');
      ta.dispatchEvent(new Event('input', { bubbles: true }));
    }
  }

  function uploadSingleSubdir(packID, subdir, fd, csrf, onProgress, txtNet, parent) {
    return new Promise(function (resolve, reject) {
      var xhr = new XMLHttpRequest();
      var qs = [];
      if (parent) qs.push('parent=' + encodeURIComponent(parent));
      if (subdir) qs.push('subdir=' + encodeURIComponent(subdir));
      var url = '/drivers/os/' + encodeURIComponent(packID) + '/items/add' + (qs.length ? '?' + qs.join('&') : '');
      xhr.open('POST', url, true);
      if (csrf) xhr.setRequestHeader('X-CSRF-Token', csrf);
      xhr.upload.onprogress = function (e) {
        if (onProgress && e.lengthComputable && e.total > 0) {
          onProgress(Math.min(100, Math.round((e.loaded / e.total) * 100)));
        }
      };
      xhr.onload = function () {
        if (xhr.status >= 200 && xhr.status < 300) {
          var parsed = null;
          try { parsed = JSON.parse(xhr.responseText); } catch (_) {}
          resolve(parsed);
          return;
        }
        var msg = 'HTTP ' + xhr.status;
        try {
          var errObj = JSON.parse(xhr.responseText);
          if (errObj && errObj.error) msg = errObj.error;
        } catch (_) {}
        reject(new Error(msg));
      };
      xhr.onerror = function () {
        reject(new Error(txtNet || 'Network error'));
      };
      xhr.send(fd);
    });
  }

  function uploadSubdirQueue(packID, items, csrf, progressBar, progressText, txtUploading, txtUnpacking, txtNet) {
    var total = items.length;
    var lastResp = null;
    var chain = Promise.resolve();
    items.forEach(function (item, idx) {
      chain = chain.then(function () {
        var label = item.parent ? (item.subdir ? item.parent + '/' + item.subdir : item.parent) : item.subdir;
        var prefix = total > 1 ? '(' + (idx + 1) + '/' + total + ') ' + label + ': ' : '';
        if (progressText) progressText.textContent = prefix + (txtUploading || 'Uploading...');
        return uploadSingleSubdir(packID, item.subdir, item.fd, csrf, function (pct) {
          var overall = Math.round(((idx + pct / 100) / total) * 100);
          if (progressBar) progressBar.style.width = overall + '%';
          if (progressText) {
            progressText.textContent = pct < 100
              ? prefix + (txtUploading || 'Uploading...') + ' ' + pct + '%'
              : prefix + (txtUnpacking || 'Unpacking...');
          }
        }, txtNet, item.parent || '').then(function (resp) {
          lastResp = resp;
        });
      });
    });
    return chain.then(function () { return lastResp; });
  }

  function renderMultiZipPreview(previewEl, files, parentPrefix) {
    if (!previewEl) return;
    if (!files || files.length < 2) {
      previewEl.hidden = true;
      previewEl.innerHTML = '';
      return;
    }
    var pfx = parentPrefix ? parentPrefix + '/' : '';
    previewEl.innerHTML = '';
    for (var i = 0; i < files.length; i++) {
      var chip = document.createElement('span');
      chip.className = 'chip mono';
      chip.textContent = files[i].name + ' → ' + pfx + (suggestSlugFromName(files[i].name) || 'drivers') + '/';
      previewEl.appendChild(chip);
    }
    previewEl.hidden = false;
  }

  function renderRawFilesPreview(previewEl, files, moreLabel) {
    if (!previewEl) return;
    if (!files || files.length === 0) {
      previewEl.hidden = true;
      previewEl.innerHTML = '';
      return;
    }
    previewEl.innerHTML = '';
    var limit = 6;
    var count = Math.min(files.length, limit);
    for (var i = 0; i < count; i++) {
      var chip = document.createElement('span');
      chip.className = 'chip mono';
      chip.textContent = files[i].name;
      previewEl.appendChild(chip);
    }
    if (files.length > limit) {
      var more = document.createElement('span');
      more.className = 'chip';
      more.textContent = '+' + (files.length - limit) + ' ' + (moreLabel || 'more');
      previewEl.appendChild(more);
    }
    previewEl.hidden = false;
  }

  function suggestSlugFromRawFiles(files) {
    if (!files || !files.length) return 'drivers';
    for (var i = 0; i < files.length; i++) {
      var nm = files[i].name || '';
      if (/\.inf$/i.test(nm)) {
        var infSlug = suggestSlugFromName(nm.replace(/\.inf$/i, ''));
        if (infSlug) return infSlug;
      }
    }
    return 'drivers';
  }

  function findOversizedRawFilesBytes(rawFilesInput, maxBytes) {
    if (!maxBytes || maxBytes <= 0) return 0;
    var files = rawFilesInput ? rawFilesInput.files : null;
    if (!files || !files.length) return 0;
    var total = 0;
    for (var i = 0; i < files.length; i++) {
      total += Number(files[i].size) || 0;
    }
    return total > maxBytes ? total : 0;
  }

  function findOversizedUploadBytes(isFolder, zipInput, folderInput, maxBytes) {
    if (!maxBytes || maxBytes <= 0) return 0;
    if (isFolder) {
      var files = folderInput ? folderInput.files : null;
      if (!files || !files.length) return 0;
      var total = 0;
      for (var i = 0; i < files.length; i++) {
        total += Number(files[i].size) || 0;
      }
      return total > maxBytes ? total : 0;
    }
    var zips = zipInput ? zipInput.files : null;
    if (!zips || !zips.length) return 0;
    for (var j = 0; j < zips.length; j++) {
      var sz = Number(zips[j].size) || 0;
      if (sz > maxBytes) return sz;
    }
    return 0;
  }

  function formatTooLargeMessage(template, bytes) {
    var fallback = 'Selected files (' + formatSize(bytes) + ') exceed the web upload limit (4 GB). Copy large folders via SMB [os-drivers] or SFTP /os-drivers and click "Rescan".';
    if (!template) return fallback;
    return template.replace('{size}', formatSize(bytes));
  }

  function buildQueueFromInputs(isFolder, zipInput, folderInput, singleSubdir) {
    var items = [];
    if (isFolder) {
      var files = folderInput ? folderInput.files : null;
      if (!files || !files.length) return items;
      var fd = new FormData();
      for (var i = 0; i < files.length; i++) {
        fd.append('file', files[i], files[i].webkitRelativePath || files[i].name);
      }
      var rel = files[0].webkitRelativePath || files[0].name;
      var sub = (singleSubdir || '').trim() || suggestSlugFromName(rel.split('/')[0]) || 'drivers';
      items.push({ subdir: sub, fd: fd });
      return items;
    }
    var zips = zipInput ? zipInput.files : null;
    if (!zips || !zips.length) return items;
    if (zips.length === 1) {
      var fd1 = new FormData();
      fd1.append('archive', zips[0], zips[0].name);
      var sub1 = (singleSubdir || '').trim() || suggestSlugFromName(zips[0].name) || 'drivers';
      items.push({ subdir: sub1, fd: fd1 });
      return items;
    }
    for (var j = 0; j < zips.length; j++) {
      var fdN = new FormData();
      fdN.append('archive', zips[j], zips[j].name);
      var subN = suggestSlugFromName(zips[j].name) || ('pack_' + (j + 1));
      items.push({ subdir: subN, fd: fdN });
    }
    return items;
  }

  // ===================== UPLOAD / CREATE PACK DIALOG (/drivers?tab=os) =====================
  var uploadDialog = document.getElementById('os-driver-upload-dialog');
  var openUploadBtn = document.getElementById('os-driver-open-upload');
  var uploadForm = document.getElementById('os-driver-upload-form');
  var uploadTabs = document.querySelectorAll('[data-os-upload-tab]');
  var paneExisting = document.getElementById('os-upload-pane-existing');
  var paneNew = document.getElementById('os-upload-pane-new');
  var existingSourceSlot = document.getElementById('os-existing-source-slot');
  var newSourceSlot = document.getElementById('os-new-source-slot');
  var uploadSourceBox = document.getElementById('os-upload-source-box');
  var newFilesHint = document.getElementById('os-new-files-hint');
  var existingPackSelect = document.getElementById('os-existing-pack');
  var existingSubdirWrap = document.getElementById('os-existing-subdir-wrap');
  var existingSubdirInput = document.getElementById('os-existing-subdir');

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
  var newZipPreview = document.getElementById('os-driver-zip-preview');
  var progressWrap = document.getElementById('os-driver-upload-progress');
  var progressBar = document.getElementById('os-driver-upload-bar');
  var progressText = document.getElementById('os-driver-upload-status');
  var errorBox = document.getElementById('os-driver-upload-error');
  var submitBtn = document.getElementById('os-driver-upload-submit');

  var activeUploadTab = uploadForm ? (uploadForm.dataset.defaultTab || 'new') : 'new';
  var slugManuallyEdited = false;

  function moveNodeTo(parent, node) {
    if (!parent || !node || node.parentNode === parent) return;
    if (typeof parent.moveBefore === 'function') {
      parent.moveBefore(node, null);
    } else {
      parent.insertBefore(node, null);
    }
  }

  function suggestedNameFromSelectedFiles() {
    var isFolder = !!(folderRadio && folderRadio.checked);
    if (isFolder) {
      if (folderInput && folderInput.files && folderInput.files[0]) {
        var rel = folderInput.files[0].webkitRelativePath || folderInput.files[0].name;
        return suggestSlugFromName(rel.split('/')[0]);
      }
      return '';
    }
    if (zipInput && zipInput.files && zipInput.files.length === 1) {
      return suggestSlugFromName(zipInput.files[0].name);
    }
    return '';
  }

  function updateExistingSubdirVisibility() {
    if (!existingSubdirWrap) return;
    var isFolder = !!(folderRadio && folderRadio.checked);
    existingSubdirWrap.hidden = !isFolder && !!(zipInput && zipInput.files && zipInput.files.length > 1);
  }

  function updateUploadSubmitState() {
    if (!submitBtn || !uploadForm) return;
    var isFolder = !!(folderRadio && folderRadio.checked);
    var activeInput = isFolder ? folderInput : zipInput;
    var hasFiles = !!(activeInput && activeInput.files && activeInput.files.length > 0);
    var maxBytes = Number(uploadForm.dataset.maxBytes) || 0;
    var oversized = findOversizedUploadBytes(isFolder, zipInput, folderInput, maxBytes);
    if (oversized > 0) {
      if (errorBox) {
        errorBox.textContent = formatTooLargeMessage(uploadForm.dataset.errTooLarge, oversized);
        errorBox.hidden = false;
        errorBox.dataset.sizeError = '1';
      }
      submitBtn.textContent = activeUploadTab === 'existing'
        ? (uploadForm.dataset.txtSubmitExisting || 'Upload to pack')
        : (uploadForm.dataset.txtSubmitNewFiles || 'Create & upload');
      submitBtn.disabled = true;
      return;
    }
    if (errorBox && errorBox.dataset.sizeError === '1') {
      errorBox.hidden = true;
      errorBox.textContent = '';
      delete errorBox.dataset.sizeError;
    }
    if (activeUploadTab === 'existing') {
      submitBtn.textContent = uploadForm.dataset.txtSubmitExisting || 'Upload to pack';
      var hasPack = !existingPackSelect || !!existingPackSelect.value;
      submitBtn.disabled = !(hasPack && hasFiles);
      return;
    }
    submitBtn.textContent = hasFiles
      ? (uploadForm.dataset.txtSubmitNewFiles || 'Create & upload')
      : (uploadForm.dataset.txtSubmitNew || 'Create pack');
    submitBtn.disabled = !(slugInput && slugInput.value.trim());
  }

  function setUploadTab(tab) {
    activeUploadTab = tab;
    uploadTabs.forEach(function (btn) {
      var isAct = btn.dataset.osUploadTab === tab;
      btn.classList.toggle('is-active', isAct);
      btn.setAttribute('aria-selected', isAct ? 'true' : 'false');
    });
    if (paneExisting) paneExisting.hidden = tab !== 'existing';
    if (paneNew) paneNew.hidden = tab !== 'new';
    moveNodeTo(tab === 'existing' ? existingSourceSlot : newSourceSlot, uploadSourceBox);
    if (newFilesHint) newFilesHint.hidden = tab !== 'new';
    var suggested = suggestedNameFromSelectedFiles();
    if (suggested) {
      if (tab === 'existing' && existingSubdirInput && !existingSubdirInput.value.trim()) {
        existingSubdirInput.value = suggested;
      }
      if (tab === 'new' && slugInput && !slugInput.value.trim()) {
        slugInput.value = suggested;
      }
    }
    updateExistingSubdirVisibility();
    if (errorBox) { errorBox.hidden = true; errorBox.textContent = ''; }
    updateUploadSubmitState();
  }

  uploadTabs.forEach(function (btn) {
    btn.addEventListener('click', function () { setUploadTab(btn.dataset.osUploadTab); });
  });

  function toggleUploadKind() {
    if (!zipWrap || !folderWrap) return;
    var isFolder = !!(folderRadio && folderRadio.checked);
    zipWrap.hidden = isFolder;
    folderWrap.hidden = !isFolder;
    renderMultiZipPreview(newZipPreview, isFolder ? null : (zipInput ? zipInput.files : null));
    updateExistingSubdirVisibility();
    updateUploadSubmitState();
  }

  if (openUploadBtn && uploadDialog) {
    openUploadBtn.addEventListener('click', function () {
      if (errorBox) { errorBox.hidden = true; errorBox.textContent = ''; }
      if (progressWrap) progressWrap.hidden = true;
      slugManuallyEdited = false;
      setUploadTab(uploadForm ? (uploadForm.dataset.defaultTab || 'new') : 'new');
      uploadDialog.showModal();
    });
  }

  if (existingPackSelect) existingPackSelect.addEventListener('change', updateUploadSubmitState);
  if (zipRadio) zipRadio.addEventListener('change', toggleUploadKind);
  if (folderRadio) folderRadio.addEventListener('change', toggleUploadKind);
  if (slugInput) {
    slugInput.addEventListener('input', function () {
      slugManuallyEdited = slugInput.value.trim() !== '';
      updateUploadSubmitState();
    });
  }
  if (titleInput) {
    titleInput.addEventListener('input', function () {
      if (!slugManuallyEdited && slugInput) {
        slugInput.value = suggestSlugFromName(titleInput.value);
      }
      updateUploadSubmitState();
    });
  }
  if (commonCheck) {
    commonCheck.addEventListener('change', function () {
      toggleCommonPatterns(commonCheck, patternsWrap);
      if (commonCheck.checked && slugInput && !slugInput.value.trim()) {
        slugInput.value = '_common';
      }
      updateUploadSubmitState();
    });
  }

  if (zipInput) {
    zipInput.addEventListener('change', function () {
      var files = zipInput.files;
      renderMultiZipPreview(newZipPreview, files);
      updateExistingSubdirVisibility();
      if (files && files.length === 1) {
        var suggested = suggestSlugFromName(files[0].name);
        if (existingSubdirInput) existingSubdirInput.value = suggested;
        if (slugInput && !slugInput.value.trim()) slugInput.value = suggested;
      }
      updateUploadSubmitState();
    });
  }
  if (folderInput) {
    folderInput.addEventListener('change', function () {
      if (folderInput.files && folderInput.files[0]) {
        var rel = folderInput.files[0].webkitRelativePath || folderInput.files[0].name;
        var suggested = suggestSlugFromName(rel.split('/')[0]);
        if (existingSubdirInput) existingSubdirInput.value = suggested;
        if (slugInput && !slugInput.value.trim()) slugInput.value = suggested;
      }
      updateUploadSubmitState();
    });
  }

  if (uploadForm) {
    updateUploadSubmitState();
    uploadForm.addEventListener('submit', function (ev) {
      ev.preventDefault();
      if (errorBox) { errorBox.hidden = true; errorBox.textContent = ''; }
      var csrf = uploadForm.dataset.csrf || '';

      function showErr(msg) {
        updateUploadSubmitState();
        if (errorBox) { errorBox.textContent = msg; errorBox.hidden = false; }
      }

      if (activeUploadTab === 'existing') {
        var targetID = existingPackSelect ? existingPackSelect.value : '';
        if (!targetID) { showErr(uploadForm.dataset.errPack || 'Select a target pack'); return; }
        var isExFolder = !!(folderRadio && folderRadio.checked);
        var exOversized = findOversizedUploadBytes(isExFolder, zipInput, folderInput, Number(uploadForm.dataset.maxBytes) || 0);
        if (exOversized > 0) {
          showErr(formatTooLargeMessage(uploadForm.dataset.errTooLarge, exOversized));
          return;
        }
        var exQueue = buildQueueFromInputs(isExFolder, zipInput, folderInput, existingSubdirInput ? existingSubdirInput.value : '');
        if (exQueue.length === 0) {
          showErr(isExFolder ? (uploadForm.dataset.errFiles || 'Choose folder') : (uploadForm.dataset.errZip || 'Choose ZIP archive'));
          return;
        }
        if (progressWrap) progressWrap.hidden = false;
        if (progressBar) progressBar.style.width = '0%';
        if (submitBtn) submitBtn.disabled = true;

        uploadSubdirQueue(
          targetID, exQueue, csrf, progressBar, progressText,
          uploadForm.dataset.txtUploading, uploadForm.dataset.txtUnpacking, uploadForm.dataset.errNet
        ).then(function () {
          window.location.href = '/drivers/os/' + encodeURIComponent(targetID) + '?message=' + encodeURIComponent(uploadForm.dataset.txtDone || 'Uploaded');
        }).catch(function (err) {
          showErr(err.message || (uploadForm.dataset.errNet || 'Network error'));
        });
        return;
      }

      // Tab: New pack (optional files).
      var slug = (slugInput ? slugInput.value : '').trim();
      if (!slug) { showErr(uploadForm.dataset.errSlug || 'Enter folder slug'); return; }
      var isNewFolder = folderRadio && folderRadio.checked;
      var newOversized = findOversizedUploadBytes(isNewFolder, zipInput, folderInput, Number(uploadForm.dataset.maxBytes) || 0);
      if (newOversized > 0) {
        showErr(formatTooLargeMessage(uploadForm.dataset.errTooLarge, newOversized));
        return;
      }
      var newQueue = buildQueueFromInputs(isNewFolder, zipInput, folderInput, '');

      if (progressWrap) progressWrap.hidden = false;
      if (progressBar) progressBar.style.width = '0%';
      if (progressText) progressText.textContent = uploadForm.dataset.txtCreating || 'Creating pack...';
      if (submitBtn) submitBtn.disabled = true;

      var body = new URLSearchParams();
      body.set('csrf', csrf);
      body.set('slug', slug);
      if (titleInput && titleInput.value.trim()) body.set('title', titleInput.value.trim());
      if (descInput && descInput.value.trim()) body.set('description', descInput.value.trim());
      if (commonCheck && commonCheck.checked) body.set('is_common', '1');
      if (patternsInput && patternsInput.value.trim()) body.set('model_patterns', patternsInput.value.trim());

      fetch('/drivers/os/create', {
        method: 'POST',
        headers: { 'Content-Type': 'application/x-www-form-urlencoded;charset=UTF-8' },
        body: body.toString()
      })
        .then(function (resp) {
          return resp.json().then(function (data) {
            if (!resp.ok || !data || !data.ok || !data.pack) {
              throw new Error((data && data.error) || ('HTTP ' + resp.status));
            }
            return data.pack;
          });
        })
        .then(function (pack) {
          var newID = pack.ID || pack.id;
          if (newQueue.length === 0) {
            window.location.href = '/drivers/os/' + encodeURIComponent(newID) + '?message=' + encodeURIComponent(uploadForm.dataset.txtCreated || 'Created');
            return;
          }
          return uploadSubdirQueue(
            newID, newQueue, csrf, progressBar, progressText,
            uploadForm.dataset.txtUploading, uploadForm.dataset.txtUnpacking, uploadForm.dataset.errNet
          ).then(function () {
            window.location.href = '/drivers/os/' + encodeURIComponent(newID) + '?message=' + encodeURIComponent(uploadForm.dataset.txtDone || 'Uploaded');
          });
        })
        .catch(function (err) {
          showErr(err.message || (uploadForm.dataset.errNet || 'Network error'));
        });
    });
  }

  // Static model suggestion buttons (in upload dialog on /drivers?tab=os).
  document.querySelectorAll('.os-model-suggest-btn').forEach(function (btn) {
    btn.addEventListener('click', function () {
      var targetId = btn.dataset.target;
      var ta = targetId ? document.getElementById(targetId) : null;
      appendPatternLine(ta, btn.dataset.pattern || '');
    });
  });

  // Dialog open/close helpers.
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

  // Client-side multi-token live search for OS driver packs table (/drivers?tab=os).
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

  // ===================== PACK DETAIL PAGE (/drivers/os/{id}) =====================
  var metaForm = document.getElementById('os-pack-meta-form');
  var metaActions = document.getElementById('os-pack-meta-actions');
  var metaSaveBtn = document.getElementById('os-pack-meta-save');
  var metaResetBtn = document.getElementById('os-pack-meta-reset');
  var metaDirtyHint = document.getElementById('os-pack-meta-dirty');
  if (metaForm && metaSaveBtn) {
    var metaTitleEl = document.getElementById('os-driver-edit-title');
    var metaDescEl = document.getElementById('os-driver-edit-desc');
    var metaPatEl = document.getElementById('os-driver-edit-patterns');
    var initialTitle = metaTitleEl ? metaTitleEl.value : '';
    var initialDesc = metaDescEl ? metaDescEl.value : '';
    var initialPat = metaPatEl ? metaPatEl.value : '';
    var metaSnapshot = function () {
      return [
        metaTitleEl ? metaTitleEl.value.trim() : '',
        metaDescEl ? metaDescEl.value.trim() : '',
        metaPatEl ? metaPatEl.value.replace(/\r\n/g, '\n').trim() : ''
      ].join('\x00');
    };
    var initialMetaSnap = metaSnapshot();
    var syncMetaDirty = function () {
      var dirty = metaSnapshot() !== initialMetaSnap;
      metaSaveBtn.disabled = !dirty;
      metaSaveBtn.classList.toggle('btn-primary', dirty);
      if (metaActions) metaActions.hidden = !dirty;
      if (metaDirtyHint) metaDirtyHint.hidden = !dirty;
    };
    syncMetaDirty();
    metaForm.addEventListener('input', syncMetaDirty);
    metaForm.addEventListener('change', syncMetaDirty);
    if (metaResetBtn) {
      metaResetBtn.addEventListener('click', function () {
        if (metaTitleEl) metaTitleEl.value = initialTitle;
        if (metaDescEl) metaDescEl.value = initialDesc;
        if (metaPatEl) {
          metaPatEl.value = initialPat;
          metaPatEl.dispatchEvent(new Event('input', { bubbles: true }));
        }
        syncMetaDirty();
      });
    }
  }

  // Smart SMBIOS model matching + common prefix grouping.
  var smartSuggestEl = document.getElementById('os-model-smart-suggest');
  var matchSummaryEl = document.getElementById('os-model-match-summary');
  var pickerDialog = document.getElementById('os-model-picker-dialog');
  var pickerSearch = document.getElementById('os-model-picker-q');
  var pickerBody = document.getElementById('os-model-picker-body');

  function wildcardMatch(pattern, value) {
    var p = (pattern || '').trim().toLowerCase();
    var v = (value || '').trim().toLowerCase();
    if (!p || !v) return false;
    var escaped = p.replace(/[.+?^${}()|[\]\\]/g, '\\$&').replace(/\*/g, '.*');
    try {
      return new RegExp('^' + escaped + '$', 'i').test(v);
    } catch (_) {
      return false;
    }
  }

  function computePrefixGroups(models) {
    var map = Object.create(null);
    function addCandidate(prefix, m) {
      var clean = prefix.trim();
      if (clean.length < 4) return;
      var key = clean.toLowerCase();
      if (!map[key]) {
        map[key] = { prefix: clean, pattern: clean + '*', products: Object.create(null), modelCount: 0, machineCount: 0, manufacturer: m.manufacturer || '' };
      }
      var pKey = (m.product || '').toLowerCase();
      if (!map[key].products[pKey]) {
        map[key].products[pKey] = true;
        map[key].modelCount++;
        map[key].machineCount += (m.count || 0);
      }
    }

    models.forEach(function (m) {
      var prod = (m.product || '').trim();
      if (prod.length < 5) return;
      // 1) Multi-word prefixes (e.g. "ThinkPad E14", "Latitude 5440").
      var words = prod.split(/\s+/);
      if (words.length >= 2) {
        var acc = words[0];
        for (var i = 1; i < words.length; i++) {
          if (acc.length >= 4) addCandidate(acc, m);
          acc += ' ' + words[i];
        }
      }
      // 2) Leading 4-char alphanumeric code prefix (e.g. Lenovo "21HD", Dell "0B8A").
      var lead = prod.slice(0, 4);
      if (/^[A-Za-z0-9]{4}$/.test(lead) && prod.length > 4 && prod.charAt(4) !== ' ') {
        addCandidate(lead, m);
      }
    });

    var groups = Object.keys(map).map(function (k) { return map[k]; }).filter(function (g) {
      return g.modelCount >= 2;
    });
    // Sort by modelCount desc, then prefix length desc (prefer more specific group when counts tie).
    groups.sort(function (a, b) {
      if (b.modelCount !== a.modelCount) return b.modelCount - a.modelCount;
      if (b.prefix.length !== a.prefix.length) return b.prefix.length - a.prefix.length;
      return b.machineCount - a.machineCount;
    });
    // Drop shorter redundant prefix if a longer prefix covers the exact same set of models.
    var kept = [];
    groups.forEach(function (g) {
      var redundant = kept.some(function (k) {
        return k.modelCount === g.modelCount && k.prefix.toLowerCase().indexOf(g.prefix.toLowerCase()) === 0;
      });
      if (!redundant) kept.push(g);
    });
    return kept;
  }

  if (smartSuggestEl) {
    var knownModels = [];
    try {
      knownModels = JSON.parse(smartSuggestEl.dataset.models || '[]') || [];
    } catch (_) {
      knownModels = [];
    }
    var targetTa = document.getElementById(smartSuggestEl.dataset.target || '');
    var isReadonly = smartSuggestEl.dataset.readonly === '1';
    var packTokens = ((smartSuggestEl.dataset.packTitle || '') + ' ' + (smartSuggestEl.dataset.packSlug || ''))
      .toLowerCase().split(/[^a-z0-9а-яё]+/i).filter(function (t) { return t.length >= 2; });
    var prefixGroups = computePrefixGroups(knownModels);

    function scoreText(text) {
      var lower = (text || '').toLowerCase();
      var s = 0;
      packTokens.forEach(function (tok) {
        if (lower.indexOf(tok) !== -1) s += 3;
      });
      return s;
    }

    function currentPatterns() {
      if (!targetTa) return [];
      return targetTa.value.split(/[\r\n,;]+/).map(function (s) { return s.trim(); }).filter(Boolean);
    }

    function renderMatchSummary() {
      if (!matchSummaryEl || !targetTa) return;
      var pats = currentPatterns();
      if (pats.length === 0) {
        matchSummaryEl.hidden = true;
        return;
      }
      var matchedModels = 0;
      var matchedMachines = 0;
      knownModels.forEach(function (m) {
        var prod = m.product || '';
        var mfgProd = m.manufacturer ? (m.manufacturer + ' ' + prod) : prod;
        if (pats.some(function (p) { return wildcardMatch(p, prod) || wildcardMatch(p, mfgProd); })) {
          matchedModels++;
          matchedMachines += (m.count || 0);
        }
      });
      matchSummaryEl.hidden = false;
      if (matchedModels > 0) {
        matchSummaryEl.textContent = (smartSuggestEl.dataset.lblMatched || 'Matches:') + ' ' +
          matchedModels + ' ' + (smartSuggestEl.dataset.lblModels || 'models') +
          ' (' + matchedMachines + ' ' + (smartSuggestEl.dataset.lblMachines || 'machines') + ')';
      } else {
        matchSummaryEl.textContent = smartSuggestEl.dataset.lblNoMatch || 'No matches';
      }
    }

    function makeSuggestChip(pattern, label, added) {
      var btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'chip os-model-suggest-btn' + (added ? ' is-added' : '');
      btn.textContent = label;
      btn.disabled = isReadonly;
      btn.addEventListener('click', function () {
        appendPatternLine(targetTa, pattern);
        renderSmartSuggest();
        if (pickerDialog && pickerDialog.open) renderPicker();
      });
      return btn;
    }

    function renderSmartSuggest() {
      var pats = currentPatterns();
      var patSet = Object.create(null);
      pats.forEach(function (p) { patSet[p.toLowerCase()] = true; });

      smartSuggestEl.innerHTML = '';
      var lbl = document.createElement('span');
      lbl.className = 'hint';
      lbl.textContent = smartSuggestEl.dataset.lblFrom || 'From Machines:';
      smartSuggestEl.appendChild(lbl);

      // Combine top prefix groups + top relevant individual models.
      var candidates = [];
      prefixGroups.forEach(function (g) {
        candidates.push({
          pattern: g.pattern,
          label: g.pattern + ' · ' + g.modelCount + ' ' + (smartSuggestEl.dataset.lblModels || 'models'),
          score: scoreText(g.prefix + ' ' + g.manufacturer) + 2,
          count: g.machineCount
        });
      });
      knownModels.forEach(function (m) {
        var label = (m.manufacturer ? m.manufacturer + ' · ' : '') + m.product;
        candidates.push({
          pattern: m.product,
          label: label,
          score: scoreText(label),
          count: m.count || 0
        });
      });
      candidates.sort(function (a, b) {
        if (b.score !== a.score) return b.score - a.score;
        return b.count - a.count;
      });

      var limit = knownModels.length <= 6 && prefixGroups.length === 0 ? 6 : 4;
      var shown = 0;
      var seenPat = Object.create(null);
      for (var i = 0; i < candidates.length && shown < limit; i++) {
        var c = candidates[i];
        var k = c.pattern.toLowerCase();
        if (seenPat[k]) continue;
        seenPat[k] = true;
        smartSuggestEl.appendChild(makeSuggestChip(c.pattern, c.label, !!patSet[k]));
        shown++;
      }

      if ((knownModels.length > 4 || prefixGroups.length > 0) && pickerDialog) {
        var moreBtn = document.createElement('button');
        moreBtn.type = 'button';
        moreBtn.className = 'btn btn-sm';
        moreBtn.textContent = (smartSuggestEl.dataset.lblAll || 'All models') + ' (' + knownModels.length + ')…';
        moreBtn.addEventListener('click', function () {
          if (pickerSearch) pickerSearch.value = '';
          renderPicker();
          pickerDialog.showModal();
        });
        smartSuggestEl.appendChild(moreBtn);
      }

      renderMatchSummary();
    }

    function renderPicker() {
      if (!pickerBody) return;
      var q = (pickerSearch ? pickerSearch.value : '').trim().toLowerCase();
      var tokens = q ? q.split(/\s+/).filter(Boolean) : [];
      var pats = currentPatterns();
      var patSet = Object.create(null);
      pats.forEach(function (p) { patSet[p.toLowerCase()] = true; });

      pickerBody.innerHTML = '';
      var hasAny = false;

      var matchedGroups = prefixGroups.filter(function (g) {
        var hay = (g.pattern + ' ' + g.manufacturer).toLowerCase();
        return tokens.length === 0 || tokens.every(function (t) { return hay.indexOf(t) !== -1; });
      });
      if (matchedGroups.length > 0) {
        hasAny = true;
        var gWrap = document.createElement('div');
        var gTitle = document.createElement('p');
        gTitle.className = 'os-model-picker-group-title';
        gTitle.textContent = smartSuggestEl.dataset.lblGroup || 'Common prefix';
        gWrap.appendChild(gTitle);
        var gList = document.createElement('div');
        gList.className = 'os-model-picker-list';
        matchedGroups.forEach(function (g) {
          var txt = g.pattern + ' · ' + g.modelCount + ' ' + (smartSuggestEl.dataset.lblModels || 'models') +
            ' (' + g.machineCount + ' ' + (smartSuggestEl.dataset.lblMachines || 'machines') + ')';
          gList.appendChild(makeSuggestChip(g.pattern, txt, !!patSet[g.pattern.toLowerCase()]));
        });
        gWrap.appendChild(gList);
        pickerBody.appendChild(gWrap);
      }

      var matchedModels = knownModels.filter(function (m) {
        var hay = ((m.manufacturer || '') + ' ' + (m.product || '')).toLowerCase();
        return tokens.length === 0 || tokens.every(function (t) { return hay.indexOf(t) !== -1; });
      });
      if (matchedModels.length > 0) {
        hasAny = true;
        var mWrap = document.createElement('div');
        var mTitle = document.createElement('p');
        mTitle.className = 'os-model-picker-group-title';
        mTitle.textContent = smartSuggestEl.dataset.lblAll || 'All models';
        mWrap.appendChild(mTitle);
        var mList = document.createElement('div');
        mList.className = 'os-model-picker-list';
        matchedModels.forEach(function (m) {
          var txt = (m.manufacturer ? m.manufacturer + ' · ' : '') + m.product +
            (m.count ? ' (' + m.count + ')' : '');
          mList.appendChild(makeSuggestChip(m.product, txt, !!patSet[(m.product || '').toLowerCase()]));
        });
        mWrap.appendChild(mList);
        pickerBody.appendChild(mWrap);
      }

      if (!hasAny) {
        var empty = document.createElement('p');
        empty.className = 'muted';
        empty.textContent = smartSuggestEl.dataset.lblEmpty || 'Nothing found.';
        pickerBody.appendChild(empty);
      }
    }

    if (targetTa) {
      targetTa.addEventListener('input', function () {
        renderSmartSuggest();
      });
    }
    if (pickerSearch) {
      pickerSearch.addEventListener('input', renderPicker);
    }
    renderSmartSuggest();
  }

  // ===================== PACK CONTENTS MASTER-DETAIL (2A) =====================
  var contentsRoot = document.getElementById('os-pack-contents-root');
  if (contentsRoot) {
    var packID = contentsRoot.dataset.packId;
    var packSlug = contentsRoot.dataset.packSlug || '';
    var canExport = contentsRoot.dataset.canExport === '1';
    var canRename = contentsRoot.dataset.canRename === '1';
    var canToggle = contentsRoot.dataset.canToggle === '1';
    var canDelete = contentsRoot.dataset.canDelete === '1';
    var csrfToken = contentsRoot.dataset.csrf || '';
    var packDownloadBtn = document.getElementById('os-pack-download-btn');
    var packToggleInput = document.getElementById('os-pack-toggle-input');
    var packToggleWrap = document.getElementById('os-pack-toggle-wrap');
    var packToggleLabel = document.getElementById('os-pack-toggle-label');
    var packDisabledChip = document.getElementById('os-pack-disabled-chip');
    var packDisabledBanner = document.getElementById('os-pack-disabled-banner');
    var packDisabledBannerText = document.getElementById('os-pack-disabled-banner-text');
    var packReenableBtn = document.getElementById('os-pack-reenable-btn');
    var packMenuToggleBtn = document.getElementById('os-pack-menu-toggle');
    var activeBadgeEl = document.getElementById('os-contents-active-badge');
    var nonASCIIWarnEl = document.getElementById('os-contents-nonascii-warn');
    var statusEl = document.getElementById('os-contents-status');
    var splitEl = document.getElementById('os-contents-split');
    var listEl = document.getElementById('os-contents-list');
    var detailEl = document.getElementById('os-contents-detail');
    var infBadgeEl = document.getElementById('os-contents-inf-badge');
    var summaryEl = document.getElementById('os-contents-summary');
    var filterForm = document.querySelector('[data-os-contents-search]');
    var filterInput = document.getElementById('os-contents-q');

    var contentsState = null;
    var selectedEntryName = null;
    var highlightINFTarget = null;
    var confirmDeleteEntry = null;
    var deletingEntry = false;
    var togglingPack = false;
    var selectedINFPaths = Object.create(null);
    var infSelectMode = false;
    var pendingDeleteINFs = [];
    var deletingINFs = false;
    var canMove = canRename;
    var draggingINFPaths = [];
    var movingINFs = false;
    var selectedMoveTarget = '';
    var moveNotice = null; // { kind: 'ok'|'error', text: string }

    function moveINFsToDir(paths, targetDir) {
      if (!canMove || movingINFs || !paths || !paths.length || !targetDir) return;
      movingINFs = true;
      moveNotice = null;
      var body = new URLSearchParams();
      body.set('csrf', csrfToken);
      body.set('target_dir', targetDir);
      paths.forEach(function (p) { body.append('path', p); });

      fetch('/drivers/os/' + encodeURIComponent(packID) + '/infs/move', {
        method: 'POST',
        headers: { 'Content-Type': 'application/x-www-form-urlencoded;charset=UTF-8' },
        body: body.toString()
      })
        .then(function (resp) {
          return resp.json().then(function (data) {
            if (!resp.ok || !data || !data.ok) {
              throw new Error((data && data.error) || ('HTTP ' + resp.status));
            }
            return data;
          });
        })
        .then(function (data) {
          movingINFs = false;
          selectedINFPaths = Object.create(null);
          infSelectMode = false;
          draggingINFPaths = [];
          var count = (data.moved && data.moved.length) ? data.moved.length : paths.length;
          moveNotice = {
            kind: 'ok',
            text: (contentsRoot.dataset.txtMoved || 'Moved') + ' (' + count + ') → ' + targetDir + '/'
          };
          if (data.contents) {
            contentsState = data.contents;
            renderContents();
          } else {
            loadContents();
          }
        })
        .catch(function (err) {
          movingINFs = false;
          draggingINFPaths = [];
          moveNotice = {
            kind: 'error',
            text: err.message || (contentsRoot.dataset.txtMoveErr || 'Failed to move drivers')
          };
          renderContents();
        });
    }

    var infMoveDialog = document.getElementById('os-driver-inf-move-dialog');
    var infMoveForm = document.getElementById('os-driver-inf-move-form');
    var infMoveSrcPath = document.getElementById('os-inf-move-src-path');
    var infMoveSrcMeta = document.getElementById('os-inf-move-src-meta');
    var infMoveTarget = document.getElementById('os-inf-move-target');
    var infMovePreview = document.getElementById('os-inf-move-preview');
    var infMoveErr = document.getElementById('os-inf-move-error');
    var infMoveSubmit = document.getElementById('os-inf-move-submit');
    var pendingMoveINF = null;

    function infMoveSubdirName(inf) {
      if (!inf) return '';
      var rel = (inf.delete_target || '').replace(/\/+$/, '');
      if (rel) {
        var parts = rel.split('/').filter(Boolean);
        if (parts.length) return parts[parts.length - 1];
      }
      var pParts = (inf.path || '').split('/').filter(Boolean);
      if (pParts.length >= 2) return pParts[pParts.length - 2];
      return pParts[0] || '';
    }

    function updateINFMovePreview() {
      if (!infMovePreview || !pendingMoveINF || !infMoveTarget) return;
      var tgt = infMoveTarget.value || '';
      var sub = infMoveSubdirName(pendingMoveINF);
      infMovePreview.innerHTML = '';
      if (!tgt || !sub) {
        infMovePreview.hidden = true;
        return;
      }
      infMovePreview.hidden = false;
      infMovePreview.appendChild(document.createTextNode((contentsRoot.dataset.txtMovePreview || 'Path after move:') + ' '));
      var st = document.createElement('strong');
      st.textContent = 'Y:\\os-drivers\\' + packSlug + '\\' + tgt + '\\' + sub + '\\';
      infMovePreview.appendChild(st);
    }

    function openINFMoveDialog(inf, dirs) {
      if (!canMove || !inf || !dirs || !dirs.length || !infMoveDialog) return;
      pendingMoveINF = inf;
      if (infMoveErr) { infMoveErr.hidden = true; infMoveErr.textContent = ''; }
      if (infMoveSrcPath) infMoveSrcPath.textContent = inf.path || '';
      if (infMoveSrcMeta) {
        var parts = [contentsRoot.dataset.txtDelKindDir || 'folder'];
        var fCount = Number(inf.delete_file_count) || 0;
        var szBytes = Number(inf.delete_size_bytes) || Number(inf.size_bytes) || 0;
        if (fCount > 0) parts.push(fCount + ' ' + (contentsRoot.dataset.txtFiles || 'files'));
        if (szBytes > 0) parts.push(formatSize(szBytes));
        infMoveSrcMeta.textContent = parts.join(' · ');
        infMoveSrcMeta.hidden = false;
      }
      if (infMoveTarget) {
        infMoveTarget.innerHTML = '';
        var hasSaved = dirs.some(function (d) { return d.name === selectedMoveTarget; });
        if (!hasSaved) selectedMoveTarget = dirs[0].name;
        dirs.forEach(function (d) {
          var opt = document.createElement('option');
          opt.value = d.name;
          var isEmptyDir = (d.inf_count || 0) === 0 && (d.file_count || 0) === 0;
          var suffix = isEmptyDir
            ? (' (' + (contentsRoot.dataset.txtEmptyShort || 'empty') + ')')
            : (d.disabled ? (' (' + (contentsRoot.dataset.txtDisabledShort || 'disabled') + ')') : '');
          opt.textContent = d.name + '/' + suffix;
          if (d.name === selectedMoveTarget) opt.selected = true;
          infMoveTarget.appendChild(opt);
        });
        infMoveTarget.value = selectedMoveTarget;
      }
      if (infMoveSubmit) {
        infMoveSubmit.disabled = false;
        infMoveSubmit.textContent = contentsRoot.dataset.txtMoveInfSubmit || 'Move';
      }
      updateINFMovePreview();
      if (typeof infMoveDialog.showModal === 'function') infMoveDialog.showModal();
    }

    if (infMoveTarget) {
      infMoveTarget.addEventListener('change', function () {
        selectedMoveTarget = infMoveTarget.value;
        if (infMoveErr) { infMoveErr.hidden = true; infMoveErr.textContent = ''; }
        updateINFMovePreview();
      });
    }

    if (infMoveForm) {
      infMoveForm.addEventListener('submit', function (ev) {
        ev.preventDefault();
        if (movingINFs || !pendingMoveINF || !infMoveTarget || !infMoveTarget.value) return;
        var targetDir = infMoveTarget.value;
        selectedMoveTarget = targetDir;
        movingINFs = true;
        moveNotice = null;
        if (infMoveErr) { infMoveErr.hidden = true; infMoveErr.textContent = ''; }
        if (infMoveSubmit) {
          infMoveSubmit.disabled = true;
          infMoveSubmit.textContent = contentsRoot.dataset.txtMoving || 'Moving...';
        }

        var body = new URLSearchParams();
        body.set('csrf', csrfToken);
        body.set('target_dir', targetDir);
        body.append('path', pendingMoveINF.path);

        fetch('/drivers/os/' + encodeURIComponent(packID) + '/infs/move', {
          method: 'POST',
          headers: { 'Content-Type': 'application/x-www-form-urlencoded;charset=UTF-8' },
          body: body.toString()
        })
          .then(function (resp) {
            return resp.json().then(function (data) {
              if (!resp.ok || !data || !data.ok) {
                throw new Error((data && data.error) || ('HTTP ' + resp.status));
              }
              return data;
            });
          })
          .then(function (data) {
            movingINFs = false;
            pendingMoveINF = null;
            selectedINFPaths = Object.create(null);
            infSelectMode = false;
            if (infMoveDialog && infMoveDialog.open) infMoveDialog.close();
            var count = (data.moved && data.moved.length) ? data.moved.length : 1;
            moveNotice = {
              kind: 'ok',
              text: (contentsRoot.dataset.txtMoved || 'Moved') + ' (' + count + ') → ' + targetDir + '/'
            };
            if (data.contents) {
              contentsState = data.contents;
              renderContents();
            } else {
              loadContents();
            }
          })
          .catch(function (err) {
            movingINFs = false;
            if (infMoveSubmit) {
              infMoveSubmit.disabled = false;
              infMoveSubmit.textContent = contentsRoot.dataset.txtMoveInfSubmit || 'Move';
            }
            if (infMoveErr) {
              infMoveErr.textContent = err.message || (contentsRoot.dataset.txtMoveErr || 'Failed to move drivers');
              infMoveErr.hidden = false;
            }
          });
      });
    }

    var infDelDialog = document.getElementById('os-driver-inf-delete-dialog');
    var infDelTitle = document.getElementById('os-inf-del-title');
    var infDelLead = document.getElementById('os-inf-del-lead');
    var infDelList = document.getElementById('os-inf-del-list');
    var infDelErr = document.getElementById('os-inf-del-error');
    var infDelConfirmBtn = document.getElementById('os-inf-del-confirm');

    function openINFDeleteDialog(items) {
      if (!canDelete || !items || !items.length) return;
      pendingDeleteINFs = items.slice();
      deletingINFs = false;
      if (!infDelDialog) return;
      if (infDelErr) { infDelErr.hidden = true; infDelErr.textContent = ''; }
      if (infDelConfirmBtn) {
        infDelConfirmBtn.disabled = false;
        infDelConfirmBtn.textContent = contentsRoot.dataset.txtConfirmBtn || 'Confirm delete';
      }
      var isMulti = items.length > 1;
      if (infDelTitle) {
        infDelTitle.textContent = isMulti
          ? (contentsRoot.dataset.txtDelInfs || 'Delete drivers')
          : (contentsRoot.dataset.txtDelInf || 'Delete driver');
      }
      if (infDelLead) {
        if (isMulti) {
          infDelLead.textContent = contentsRoot.dataset.txtDelMultiWarn || 'The following items will be deleted from disk:';
        } else if (items[0].delete_kind === 'dir') {
          infDelLead.textContent = contentsRoot.dataset.txtDelDirWarn || 'This folder will be deleted from disk';
        } else {
          infDelLead.textContent = contentsRoot.dataset.txtDelFileWarn || 'Only this file will be deleted; the folder will be kept';
        }
      }
      if (infDelList) {
        infDelList.innerHTML = '';
        var seenTgt = Object.create(null);
        items.forEach(function (inf) {
          var isDirTgt = inf.delete_kind === 'dir';
          var tgtRel = inf.delete_target || inf.path || '';
          var tk = tgtRel.toLowerCase();
          if (seenTgt[tk]) return;
          seenTgt[tk] = true;
          var li = document.createElement('li');
          var pathSpan = document.createElement('span');
          pathSpan.textContent = 'Y:\\os-drivers\\' + packSlug + '\\' + tgtRel.replace(/\//g, '\\') + (isDirTgt ? '\\' : '');
          var metaSpan = document.createElement('span');
          metaSpan.className = 'os-inf-del-meta';
          var kindChip = document.createElement('span');
          kindChip.className = 'chip' + (isDirTgt ? ' chip-bad' : '');
          kindChip.textContent = isDirTgt
            ? (contentsRoot.dataset.txtDelKindDir || 'folder')
            : (contentsRoot.dataset.txtDelKindFile || 'file only');
          metaSpan.appendChild(kindChip);
          var fCount = Number(inf.delete_file_count) || 1;
          var szBytes = Number(inf.delete_size_bytes) || Number(inf.size_bytes) || 0;
          var detParts = [];
          if (isDirTgt) detParts.push(fCount + ' ' + (contentsRoot.dataset.txtFiles || 'files'));
          if (szBytes > 0) detParts.push(formatSize(szBytes));
          if (detParts.length) {
            var detTxt = document.createElement('span');
            detTxt.textContent = detParts.join(' · ');
            metaSpan.appendChild(detTxt);
          }
          li.appendChild(pathSpan);
          li.appendChild(metaSpan);
          infDelList.appendChild(li);
        });
      }
      if (typeof infDelDialog.showModal === 'function') infDelDialog.showModal();
    }

    if (infDelConfirmBtn) {
      infDelConfirmBtn.addEventListener('click', function () {
        if (deletingINFs || !pendingDeleteINFs.length) return;
        deletingINFs = true;
        infDelConfirmBtn.disabled = true;
        infDelConfirmBtn.textContent = contentsRoot.dataset.txtDeleting || 'Deleting...';
        if (infDelErr) { infDelErr.hidden = true; infDelErr.textContent = ''; }

        var body = new URLSearchParams();
        body.set('csrf', csrfToken);
        pendingDeleteINFs.forEach(function (inf) {
          body.append('path', inf.path);
        });

        fetch('/drivers/os/' + encodeURIComponent(packID) + '/infs/delete', {
          method: 'POST',
          headers: { 'Content-Type': 'application/x-www-form-urlencoded;charset=UTF-8' },
          body: body.toString()
        })
          .then(function (resp) {
            return resp.json().then(function (data) {
              if (!resp.ok || !data || !data.ok) {
                throw new Error((data && data.error) || ('HTTP ' + resp.status));
              }
              return data;
            });
          })
          .then(function (data) {
            deletingINFs = false;
            pendingDeleteINFs = [];
            selectedINFPaths = Object.create(null);
            infSelectMode = false;
            if (infDelDialog && infDelDialog.open) infDelDialog.close();
            if (data.contents) {
              contentsState = data.contents;
              renderContents();
            } else {
              loadContents();
            }
          })
          .catch(function (err) {
            deletingINFs = false;
            infDelConfirmBtn.disabled = false;
            infDelConfirmBtn.textContent = contentsRoot.dataset.txtConfirmBtn || 'Confirm delete';
            if (infDelErr) {
              infDelErr.textContent = err.message || (contentsRoot.dataset.txtDelInfErr || 'Failed to delete drivers');
              infDelErr.hidden = false;
            }
          });
      });
    }

    function applyPackEnabledUI(enabled, isEmpty) {
      var empty = !!isEmpty;
      var active = !!enabled && !empty;
      if (packToggleInput) {
        packToggleInput.checked = active;
        packToggleInput.disabled = empty;
      }
      if (packToggleWrap) {
        if (empty) packToggleWrap.title = packToggleWrap.dataset.txtEmptyTip || 'Add drivers (.inf) first';
        else packToggleWrap.title = '';
      }
      if (packToggleLabel && packToggleWrap) {
        packToggleLabel.textContent = active
          ? (packToggleWrap.dataset.txtOn || 'Pack enabled')
          : (packToggleWrap.dataset.txtOff || 'Pack disabled');
      }
      if (packDisabledChip) packDisabledChip.hidden = active;
      if (packDisabledBanner) packDisabledBanner.hidden = active;
      if (packDisabledBannerText && packDisabledBanner) {
        packDisabledBannerText.textContent = empty
          ? (packDisabledBanner.dataset.txtEmpty || 'This pack is empty and stays disabled until drivers (.inf) are added.')
          : (packDisabledBanner.dataset.txtOff || 'This pack is disabled and skipped during Windows setup.');
      }
      if (packReenableBtn) packReenableBtn.hidden = empty;
      if (packMenuToggleBtn) {
        packMenuToggleBtn.disabled = empty;
        packMenuToggleBtn.textContent = active
          ? (packMenuToggleBtn.dataset.txtDisable || 'Disable pack')
          : (packMenuToggleBtn.dataset.txtEnable || 'Enable pack');
        packMenuToggleBtn.title = empty
          ? (packMenuToggleBtn.dataset.txtEmptyTip || 'Add drivers (.inf) first')
          : '';
      }
    }

    function setPackEnabled(enabled) {
      if (togglingPack || !canToggle) return;
      if (enabled && contentsState && (contentsState.inf_count || 0) === 0) {
        applyPackEnabledUI(false, true);
        return;
      }
      togglingPack = true;
      if (packToggleInput) packToggleInput.disabled = true;
      if (packReenableBtn) packReenableBtn.disabled = true;
      if (packMenuToggleBtn) packMenuToggleBtn.disabled = true;
      var body = new URLSearchParams();
      body.set('csrf', csrfToken);
      body.set('enabled', enabled ? '1' : '0');
      fetch('/drivers/os/' + encodeURIComponent(packID) + '/toggle', {
        method: 'POST',
        headers: {
          'Content-Type': 'application/x-www-form-urlencoded;charset=UTF-8',
          'Accept': 'application/json'
        },
        body: body.toString(),
        credentials: 'same-origin'
      }).then(function (r) {
        return r.json().then(function (d) { return { ok: r.ok, data: d }; });
      }).then(function (res) {
        togglingPack = false;
        var isEmpty = !!(contentsState && (contentsState.inf_count || 0) === 0);
        if (packToggleInput) packToggleInput.disabled = isEmpty;
        if (packReenableBtn) packReenableBtn.disabled = false;
        if (packMenuToggleBtn) packMenuToggleBtn.disabled = isEmpty;
        if (res.ok && res.data && res.data.ok) {
          applyPackEnabledUI(!!res.data.enabled, isEmpty);
        } else {
          applyPackEnabledUI(!enabled, isEmpty);
        }
      }).catch(function () {
        togglingPack = false;
        var isEmpty = !!(contentsState && (contentsState.inf_count || 0) === 0);
        if (packToggleInput) packToggleInput.disabled = isEmpty;
        if (packReenableBtn) packReenableBtn.disabled = false;
        if (packMenuToggleBtn) packMenuToggleBtn.disabled = isEmpty;
        applyPackEnabledUI(!enabled, isEmpty);
      });
    }

    if (packToggleInput && canToggle) {
      packToggleInput.addEventListener('change', function () {
        setPackEnabled(packToggleInput.checked);
      });
    }
    if (packReenableBtn && canToggle) {
      packReenableBtn.addEventListener('click', function () {
        setPackEnabled(true);
      });
    }
    if (packMenuToggleBtn && canToggle) {
      packMenuToggleBtn.addEventListener('click', function () {
        var curActive = packToggleInput ? packToggleInput.checked : false;
        setPackEnabled(!curActive);
      });
    }

    function toggleDirEntry(entryName, enabled, checkboxEl) {
      if (!canToggle) return;
      if (checkboxEl) checkboxEl.disabled = true;
      var body = new URLSearchParams();
      body.set('csrf', csrfToken);
      body.set('name', entryName);
      body.set('enabled', enabled ? '1' : '0');
      fetch('/drivers/os/' + encodeURIComponent(packID) + '/items/toggle', {
        method: 'POST',
        headers: {
          'Content-Type': 'application/x-www-form-urlencoded;charset=UTF-8',
          'Accept': 'application/json'
        },
        body: body.toString(),
        credentials: 'same-origin'
      }).then(function (r) {
        return r.json().then(function (d) { return { ok: r.ok, data: d }; });
      }).then(function (res) {
        if (res.ok && res.data && res.data.ok && res.data.contents) {
          contentsState = res.data.contents;
          renderContents();
          return;
        }
        if (checkboxEl) {
          checkboxEl.disabled = false;
          checkboxEl.checked = !enabled;
        }
      }).catch(function () {
        if (checkboxEl) {
          checkboxEl.disabled = false;
          checkboxEl.checked = !enabled;
        }
      });
    }

    if (filterForm) {
      filterForm.addEventListener('submit', function (ev) { ev.preventDefault(); });
    }
    if (filterInput) {
      filterInput.addEventListener('input', renderContents);
      filterInput.addEventListener('search', renderContents);
    }

    function infMatchesTokens(inf, tokens) {
      if (!tokens || tokens.length === 0) return true;
      var hay = [
        inf.path || '',
        inf.sha256 || '',
        inf.driver_date || '',
        inf.driver_version || '',
        inf.class || '',
        inf.provider || '',
        (inf.hardware_ids || []).join(' ')
      ].join(' ').toLowerCase();
      return tokens.every(function (t) { return hay.indexOf(t) !== -1; });
    }

    function updateHeaderSummary(data) {
      if (!data) return;
      if (packDownloadBtn) packDownloadBtn.hidden = !(data.file_count > 0);
      if (nonASCIIWarnEl) {
        var nonASCII = data.non_ascii_count || 0;
        if (nonASCII > 0) {
          nonASCIIWarnEl.hidden = false;
          nonASCIIWarnEl.textContent = (contentsRoot.dataset.txtNonascii || 'Non-ASCII paths detected:') + ' ' + nonASCII + '. ' + (contentsRoot.dataset.txtNonasciiHint || '');
        } else {
          nonASCIIWarnEl.hidden = true;
          nonASCIIWarnEl.textContent = '';
        }
      }
      if (infBadgeEl) infBadgeEl.textContent = String(data.inf_count || 0);
      if (typeof data.pack_enabled === 'boolean') {
        applyPackEnabledUI(data.pack_enabled, (data.inf_count || 0) === 0);
      }
      if (activeBadgeEl) {
        var totalDirs = typeof data.total_dirs === 'number' ? data.total_dirs : (data.entries || []).filter(function (e) { return e.kind === 'dir'; }).length;
        var activeDirs = typeof data.active_dirs === 'number' ? data.active_dirs : totalDirs;
        if (totalDirs > 0) {
          activeBadgeEl.hidden = false;
          activeBadgeEl.textContent = activeDirs + ' ' + (contentsRoot.dataset.txtDirsOf || 'of') + ' ' + totalDirs + ' ' + (contentsRoot.dataset.txtDirsActiveFmt || 'on');
        } else {
          activeBadgeEl.hidden = true;
          activeBadgeEl.textContent = '';
        }
      }
      if (summaryEl) {
        var dirCount = (data.entries || []).filter(function (e) { return e.kind === 'dir'; }).length;
        var parts = [];
        if (dirCount > 0) parts.push(dirCount + ' ' + (contentsRoot.dataset.txtFolders || 'folders'));
        parts.push((data.file_count || 0) + ' ' + (contentsRoot.dataset.txtFiles || 'files'));
        parts.push(formatSize(data.size_bytes || 0));
        summaryEl.textContent = parts.join(' · ');
      }
    }

    function analyzePackDuplicates(entries, versionGroups) {
      var byContent = {};
      var byInfSha = {};
      var byPath = Object.create(null);
      entries.forEach(function (e) {
        if (e.content_sha256) {
          if (!byContent[e.content_sha256]) byContent[e.content_sha256] = [];
          byContent[e.content_sha256].push(e.name);
        }
        (e.infs || []).forEach(function (inf) {
          if (inf.sha256) {
            if (!byInfSha[inf.sha256]) byInfSha[inf.sha256] = [];
            if (byInfSha[inf.sha256].indexOf(e.name) === -1) byInfSha[inf.sha256].push(e.name);
          }
          byPath[inf.path] = { name: e.name, path: inf.path, version: inf.driver_version };
        });
      });
      var entryDups = {};
      var infDups = {};
      var groupSigs = {};
      function addEntryDup(name, kind, others) {
        if (!entryDups[name]) entryDups[name] = { kind: kind, others: [] };
        if (kind === 'exact') entryDups[name].kind = 'exact';
        others.forEach(function (o) {
          if (o !== name && entryDups[name].others.indexOf(o) === -1) entryDups[name].others.push(o);
        });
      }
      Object.keys(byContent).forEach(function (sha) {
        var list = byContent[sha];
        if (list.length < 2) return;
        groupSigs['c:' + list.slice().sort().join(',')] = true;
        list.forEach(function (n) { addEntryDup(n, 'exact', list); });
      });
      entries.forEach(function (e) {
        (e.infs || []).forEach(function (inf) {
          var key = e.name + '|' + inf.path;
          var shaList = inf.sha256 ? (byInfSha[inf.sha256] || []) : [];
          if (shaList.length >= 2) {
            var others = shaList.filter(function (x) { return x !== e.name; });
            if (others.length) {
              infDups[key] = { kind: 'exact', others: others };
              addEntryDup(e.name, 'exact', shaList);
              var sig = shaList.slice().sort().join(',');
              if (!groupSigs['c:' + sig]) groupSigs['s:' + sig] = true;
              return;
            }
          }
        });
      });
      // The server groups related INFs. Only link different versions across folders.
      (versionGroups || []).forEach(function (paths) {
        var members = paths.map(function (path) { return byPath[path]; }).filter(Boolean);
        // Match Go's numeric comparison for padded components and trailing zeros.
        members.forEach(function (member) {
          member.version = member.version.split('.').map(Number).join('.').replace(/(\.0)+$/, '');
        });
        var folders = new Set();
        members.forEach(function (source) {
          var key = source.name + '|' + source.path;
          if (infDups[key] && infDups[key].kind === 'exact') return;
          members.forEach(function (target) {
            if (source.name === target.name || source.version === target.version) return;
            folders.add(source.name);
            folders.add(target.name);
            if (!infDups[key]) infDups[key] = { kind: 'overlap', others: [], targetPath: target.path };
            if (infDups[key].others.indexOf(target.name) === -1) infDups[key].others.push(target.name);
            addEntryDup(source.name, 'overlap', [target.name]);
          });
        });
        if (folders.size > 1) {
          var sig = Array.from(folders).sort().join(',');
          if (!groupSigs['c:' + sig] && !groupSigs['s:' + sig]) groupSigs['h:' + sig] = true;
        }
      });
      return { entryDups: entryDups, infDups: infDups, groupCount: Object.keys(groupSigs).length };
    }

    function renderContents() {
      if (!contentsState) return;
      var entries = contentsState.entries || [];
      updateHeaderSummary(contentsState);
      var dupInfo = analyzePackDuplicates(entries, contentsState.version_groups);
      var cmpBtn = contentsRoot.querySelector('[data-driver-compare-open]');
      var dupBadge = document.getElementById('os-contents-dup-badge');
      if (cmpBtn) {
        cmpBtn.classList.toggle('btn-has-dups', dupInfo.groupCount > 0);
        if (dupBadge) {
          dupBadge.hidden = dupInfo.groupCount === 0;
          dupBadge.textContent = String(dupInfo.groupCount);
        } else {
          if (!cmpBtn.dataset.baseLabel) cmpBtn.dataset.baseLabel = cmpBtn.textContent.trim();
          cmpBtn.textContent = dupInfo.groupCount > 0
            ? (cmpBtn.dataset.baseLabel + ' · ' + dupInfo.groupCount)
            : cmpBtn.dataset.baseLabel;
        }
      }

      if (entries.length === 0) {
        if (splitEl) splitEl.hidden = true;
        if (statusEl) {
          statusEl.hidden = false;
          statusEl.innerHTML = '';
          var emptyTxt = document.createElement('span');
          emptyTxt.textContent = contentsRoot.dataset.txtEmpty || 'No files yet.';
          statusEl.appendChild(emptyTxt);
          if (canRename) {
            var emptyNewBtn = document.createElement('button');
            emptyNewBtn.type = 'button';
            emptyNewBtn.className = 'btn btn-sm os-contents-empty-new-btn';
            emptyNewBtn.textContent = contentsRoot.dataset.txtNewFolder || 'New folder…';
            emptyNewBtn.addEventListener('click', function () {
              if (typeof openCreateFolderDialog === 'function') openCreateFolderDialog();
            });
            statusEl.appendChild(emptyNewBtn);
          }
        }
        return;
      }

      var tokens = (filterInput ? filterInput.value : '').trim().toLowerCase().split(/\s+/).filter(Boolean);
      var visible = entries.filter(function (e) {
        if (tokens.length === 0) return true;
        var entryHay = [
          e.name || '',
          e.content_sha256 || '',
          e.driver_date || '',
          e.driver_version || ''
        ].join(' ').toLowerCase();
        var infsHay = (e.infs || []).map(function (inf) {
          return [inf.path || '', inf.sha256 || '', inf.driver_date || '', inf.driver_version || '', inf.class || '', inf.provider || '', (inf.hardware_ids || []).join(' ')].join(' ');
        }).join(' ').toLowerCase();
        var hay = entryHay + ' ' + infsHay;
        return tokens.every(function (t) { return hay.indexOf(t) !== -1; });
      });

      if (statusEl) statusEl.hidden = true;
      if (splitEl) splitEl.hidden = false;

      if (!visible.some(function (e) { return e.name === selectedEntryName; })) {
        selectedEntryName = visible.length ? visible[0].name : null;
        confirmDeleteEntry = null;
        selectedINFPaths = Object.create(null);
        infSelectMode = false;
      }

      listEl.innerHTML = '';
      if (visible.length === 0) {
        var noMatch = document.createElement('p');
        noMatch.className = 'muted';
        noMatch.textContent = contentsRoot.dataset.txtNothing || 'Nothing found.';
        listEl.appendChild(noMatch);
        detailEl.innerHTML = '';
        var selMsg = document.createElement('p');
        selMsg.className = 'muted';
        selMsg.textContent = contentsRoot.dataset.txtSelect || 'Select a subfolder.';
        detailEl.appendChild(selMsg);
        return;
      }

      visible.forEach(function (entry) {
        var isDir = entry.kind === 'dir';
        var hasNoINF = isDir && (entry.inf_count || 0) === 0;
        var isDisabled = isDir && (!!entry.disabled || hasNoINF);
        var eDup = dupInfo.entryDups[entry.name];
        var isEmptyDir = isDir && (entry.file_count || 0) === 0 && (entry.inf_count || 0) === 0;
        var row = document.createElement('div');
        row.className = 'os-contents-row' +
          (entry.name === selectedEntryName ? ' is-active' : '') +
          (isDisabled ? ' is-off' : '') +
          (eDup ? ' is-dup' : '') +
          (isEmptyDir ? ' is-empty' : '');

        var btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'os-contents-item';

        var main = document.createElement('span');
        main.className = 'os-contents-item-main';
        var nm = document.createElement('span');
        nm.className = 'os-contents-item-name';
        if ((entry.non_ascii_count || 0) > 0) {
          var warnDot = document.createElement('span');
          warnDot.className = 'dot dot-accent os-contents-item-dot';
          warnDot.title = contentsRoot.dataset.txtNonasciiBadge || 'Non-ASCII';
          nm.appendChild(warnDot);
        }
        var nmText = document.createElement('span');
        nmText.className = 'os-contents-item-label';
        nmText.textContent = isDir ? entry.name + '/' : entry.name;
        nm.appendChild(nmText);
        var sub = document.createElement('span');
        sub.className = 'os-contents-item-sub';
        if (isDir) {
          if (isEmptyDir) {
            sub.textContent = (contentsRoot.dataset.txtEmptyFolder || 'empty folder') +
              (isDisabled ? ' · ' + (contentsRoot.dataset.txtDisabledShort || 'disabled') : '');
          } else {
            var infLabel = (entry.inf_count || 0) + ' INF';
            if (tokens.length > 0 && entry.infs && entry.infs.length > 0) {
              var entryMatches = entry.infs.filter(function (inf) { return infMatchesTokens(inf, tokens); }).length;
              if (entryMatches > 0 && entryMatches < entry.infs.length) {
                infLabel = entryMatches + ' / ' + entry.infs.length + ' INF';
              }
            }
            sub.textContent = infLabel + ' · ' + (entry.file_count || 0) + ' ' + (contentsRoot.dataset.txtFiles || 'files') +
              ' · ' + formatSize(entry.size_bytes || 0) +
              (isDisabled ? ' · ' + (contentsRoot.dataset.txtDisabledShort || 'disabled') : '');
          }
        } else {
          sub.textContent = (contentsRoot.dataset.txtRootFile || 'Root file') + ' · ' + formatSize(entry.size_bytes || 0);
        }
        main.appendChild(nm);
        main.appendChild(sub);
        if (eDup) {
          var tags = document.createElement('span');
          tags.className = 'os-contents-item-tags';
          var dupChip = document.createElement('span');
          dupChip.className = 'chip chip-accent os-contents-dup-chip';
          var enLang = (document.documentElement.lang || '').toLowerCase().indexOf('en') === 0;
          dupChip.textContent = eDup.kind === 'exact'
            ? (enLang ? 'duplicate' : 'дубликат')
            : (enLang ? 'overlap' : 'версии');
          dupChip.title = (enLang ? 'Matches: ' : 'Совпадает с: ') + eDup.others.join(', ');
          tags.appendChild(dupChip);
          main.appendChild(tags);
        }

        btn.appendChild(main);
        btn.addEventListener('click', function () {
          if (selectedEntryName !== entry.name) {
            selectedINFPaths = Object.create(null);
            infSelectMode = false;
            moveNotice = null;
          }
          selectedEntryName = entry.name;
          highlightINFTarget = null;
          confirmDeleteEntry = null;
          renderContents();
        });
        row.appendChild(btn);

        if (isDir && canMove && entry.name !== selectedEntryName) {
          var dropPill = document.createElement('span');
          dropPill.className = 'os-drop-pill';
          dropPill.textContent = contentsRoot.dataset.txtDropHere || '→ here';
          row.appendChild(dropPill);

          row.addEventListener('dragover', function (ev) {
            if (!draggingINFPaths.length) return;
            ev.preventDefault();
            if (ev.dataTransfer) ev.dataTransfer.dropEffect = 'move';
            row.classList.add('is-drop-target');
          });
          row.addEventListener('dragleave', function () {
            row.classList.remove('is-drop-target');
          });
          row.addEventListener('drop', function (ev) {
            ev.preventDefault();
            row.classList.remove('is-drop-target');
            if (!draggingINFPaths.length) return;
            var toMove = draggingINFPaths.slice();
            draggingINFPaths = [];
            moveINFsToDir(toMove, entry.name);
          });
        }

        if (isDir && canToggle) {
          var swLbl = document.createElement('label');
          swLbl.className = 'omb-switch os-contents-row-switch';
          swLbl.title = hasNoINF
            ? (contentsRoot.dataset.txtNeedInf || 'Add drivers (.inf) first')
            : (contentsRoot.dataset.txtDirToggleTitle || 'Enable or disable subfolder');
          var swInp = document.createElement('input');
          swInp.type = 'checkbox';
          swInp.checked = !isDisabled;
          swInp.disabled = hasNoINF;
          swInp.setAttribute('aria-label', swLbl.title + ': ' + entry.name);
          swInp.addEventListener('change', function (ev) {
            ev.stopPropagation();
            if (hasNoINF) {
              swInp.checked = false;
              return;
            }
            toggleDirEntry(entry.name, swInp.checked, swInp);
          });
          var swTrack = document.createElement('span');
          swTrack.className = 'omb-switch-track';
          swTrack.setAttribute('aria-hidden', 'true');
          swLbl.appendChild(swInp);
          swLbl.appendChild(swTrack);
          row.appendChild(swLbl);
        }

        listEl.appendChild(row);
      });

      var cur = visible.find(function (e) { return e.name === selectedEntryName; });
      detailEl.innerHTML = '';
      if (!cur) return;

      var head = document.createElement('div');
      head.className = 'os-contents-detail-head';
      var hLeft = document.createElement('div');
      var h3 = document.createElement('h3');
      h3.className = 'os-contents-detail-title';
      var h3Name = document.createElement('span');
      h3Name.className = 'mono';
      h3Name.textContent = cur.kind === 'dir' ? cur.name + '/' : cur.name;
      h3.appendChild(h3Name);
      if (cur.kind === 'dir') {
        var curDisabled = !!cur.disabled || (cur.inf_count || 0) === 0;
        var curEmpty = (cur.file_count || 0) === 0 && (cur.inf_count || 0) === 0;
        if (curDisabled) {
          var stChip = document.createElement('span');
          stChip.className = 'chip';
          stChip.textContent = contentsRoot.dataset.txtDirDisabled || 'Disabled';
          h3.appendChild(stChip);
        }
        if (curEmpty) {
          var emptyChip = document.createElement('span');
          emptyChip.className = 'chip';
          emptyChip.textContent = contentsRoot.dataset.txtEmptyBadge || 'Empty';
          h3.appendChild(emptyChip);
        }
      }
      var allInfs = cur.infs || [];
      var matchedInfs = tokens.length > 0
        ? allInfs.filter(function (inf) { return infMatchesTokens(inf, tokens); })
        : allInfs;
      var infs = (tokens.length > 0 && matchedInfs.length > 0) ? matchedInfs : allInfs;
      var meta = document.createElement('p');
      meta.className = 'hint mono os-contents-detail-path';
      var detailPath = 'Y:\\os-drivers\\' + packSlug + '\\' + cur.name + (cur.kind === 'dir' ? '\\' : '');
      if (tokens.length > 0 && matchedInfs.length > 0 && matchedInfs.length < allInfs.length) {
        detailPath += ' · ' + matchedInfs.length + ' / ' + allInfs.length + ' INF';
      }
      meta.textContent = detailPath;
      hLeft.appendChild(h3);
      hLeft.appendChild(meta);
      head.appendChild(hLeft);

      var canSelect = canDelete || canMove;
      var showSelect = canSelect && infs.length > 0;
      var showAddHere = canRename && cur.kind === 'dir';
      var showToggleDir = canToggle && cur.kind === 'dir';
      var showRename = canRename && cur.kind === 'dir';
      var showExport = canExport && (cur.kind === 'file' || (cur.file_count || 0) > 0);
      if (showSelect || showAddHere || showToggleDir || showRename || showExport || canDelete) {
        var hActs = document.createElement('div');
        hActs.className = 'os-pack-actions';
        if (showSelect) {
          var selToggleBtn = document.createElement('button');
          selToggleBtn.type = 'button';
          selToggleBtn.className = 'btn btn-sm os-inf-select-toggle';
          selToggleBtn.setAttribute('aria-pressed', infSelectMode ? 'true' : 'false');
          selToggleBtn.textContent = infSelectMode
            ? (contentsRoot.dataset.txtCancel || 'Cancel')
            : (contentsRoot.dataset.txtSelectMode || 'Select');
          selToggleBtn.addEventListener('click', function () {
            infSelectMode = !infSelectMode;
            if (!infSelectMode) selectedINFPaths = Object.create(null);
            renderContents();
          });
          hActs.appendChild(selToggleBtn);
        }
        if (showAddHere || showToggleDir || showRename || showExport || canDelete) {
          var menuID = 'os-entry-menu';
          var menuBtn = document.createElement('button');
          menuBtn.type = 'button';
          menuBtn.className = 'btn row-menu-btn';
          menuBtn.setAttribute('data-row-menu', '');
          menuBtn.setAttribute('popovertarget', menuID);
          menuBtn.setAttribute('aria-haspopup', 'menu');
          menuBtn.setAttribute('aria-expanded', 'false');
          var actLbl = contentsRoot.dataset.txtEntryActions || 'Actions';
          menuBtn.setAttribute('aria-label', actLbl);
          menuBtn.title = actLbl;
          menuBtn.innerHTML = '<svg class="row-menu-icon" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" aria-hidden="true"><path d="M2.5 4h11M2.5 8h11M2.5 12h11"/></svg>';
          hActs.appendChild(menuBtn);

          var pop = document.createElement('div');
          pop.id = menuID;
          pop.className = 'row-menu-popover';
          pop.setAttribute('popover', '');

          if (showAddHere) {
            var addItem = document.createElement('button');
            addItem.type = 'button';
            addItem.className = 'row-menu-item';
            addItem.setAttribute('data-close-popover', '');
            addItem.textContent = contentsRoot.dataset.txtAddDrivers || 'Add drivers…';
            addItem.addEventListener('click', function () {
              if (typeof openAddDialog === 'function') openAddDialog(cur.name);
            });
            pop.appendChild(addItem);
          }
          if (showToggleDir) {
            var curHasNoINF = (cur.inf_count || 0) === 0;
            var curDirDisabled = !!cur.disabled || curHasNoINF;
            var toggleDirItem = document.createElement('button');
            toggleDirItem.type = 'button';
            toggleDirItem.className = 'row-menu-item';
            toggleDirItem.setAttribute('role', 'menuitem');
            toggleDirItem.setAttribute('data-close-popover', '');
            toggleDirItem.disabled = curHasNoINF;
            toggleDirItem.textContent = curDirDisabled
              ? (contentsRoot.dataset.txtEnableFolder || 'Enable folder')
              : (contentsRoot.dataset.txtDisableFolder || 'Disable folder');
            if (curHasNoINF) {
              toggleDirItem.title = contentsRoot.dataset.txtNeedInf || 'Add drivers (.inf) first';
            }
            toggleDirItem.addEventListener('click', function () {
              if (curHasNoINF) return;
              toggleDirEntry(cur.name, curDirDisabled, null);
            });
            pop.appendChild(toggleDirItem);
          }
          if (showRename) {
            var renItem = document.createElement('button');
            renItem.type = 'button';
            renItem.className = 'row-menu-item';
            renItem.setAttribute('data-close-popover', '');
            renItem.textContent = contentsRoot.dataset.txtRename || 'Rename…';
            renItem.addEventListener('click', function () {
              openRenameDialog(cur.name);
            });
            pop.appendChild(renItem);
          }
          if (showExport) {
            var dlLink = document.createElement('a');
            dlLink.className = 'row-menu-item';
            dlLink.setAttribute('data-close-popover', '');
            dlLink.href = '/drivers/os/' + encodeURIComponent(packID) + '/export?entry=' + encodeURIComponent(cur.name);
            dlLink.setAttribute('download', '');
            dlLink.textContent = contentsRoot.dataset.txtDownload || 'Export ZIP';
            pop.appendChild(dlLink);
          }
          if (canDelete) {
            if (showAddHere || showToggleDir || showRename || showExport) {
              var sep = document.createElement('hr');
              sep.className = 'row-menu-sep';
              pop.appendChild(sep);
            }
            var delItem = document.createElement('button');
            delItem.type = 'button';
            delItem.className = 'row-menu-item row-menu-danger';
            delItem.setAttribute('data-close-popover', '');
            delItem.textContent = cur.kind === 'dir'
              ? (contentsRoot.dataset.txtDeleteFolder || 'Delete folder')
              : (contentsRoot.dataset.txtDeleteFile || 'Delete file');
            delItem.addEventListener('click', function () {
              confirmDeleteEntry = cur.name;
              renderContents();
            });
            pop.appendChild(delItem);
          }
          hActs.appendChild(pop);
        }
        head.appendChild(hActs);
      }
      detailEl.appendChild(head);

      if (cur.kind === 'dir' && (cur.disabled || (cur.inf_count || 0) === 0) && (cur.file_count || 0) > 0) {
        var offNotice = document.createElement('div');
        offNotice.className = 'notice os-contents-detail-off';
        offNotice.textContent = contentsRoot.dataset.txtDirOffNotice || 'This subfolder is disabled and will be skipped during DISM.';
        detailEl.appendChild(offNotice);
      }

      if (canDelete && confirmDeleteEntry === cur.name) {
        var bar = document.createElement('div');
        bar.className = 'os-contents-confirm';
        var msg = document.createElement('span');
        msg.textContent = (contentsRoot.dataset.txtConfirmDel || 'Delete from disk') + ': ';
        var strong = document.createElement('strong');
        strong.className = 'mono';
        strong.textContent = cur.kind === 'dir' ? cur.name + '/' : cur.name;
        msg.appendChild(strong);
        if (cur.kind === 'dir') {
          var metaDel = document.createElement('span');
          metaDel.textContent = ' (' + (cur.inf_count || 0) + ' INF · ' + (cur.file_count || 0) + ' ' + (contentsRoot.dataset.txtFiles || 'files') + ' · ' + formatSize(cur.size_bytes || 0) + ')';
          msg.appendChild(metaDel);
        }

        var acts = document.createElement('div');
        acts.className = 'os-contents-confirm-actions';
        var cancelB = document.createElement('button');
        cancelB.type = 'button';
        cancelB.className = 'btn btn-sm';
        cancelB.textContent = contentsRoot.dataset.txtCancel || 'Cancel';
        cancelB.disabled = deletingEntry;
        cancelB.addEventListener('click', function () {
          confirmDeleteEntry = null;
          renderContents();
        });

        var okB = document.createElement('button');
        okB.type = 'button';
        okB.className = 'btn btn-sm btn-danger';
        okB.textContent = deletingEntry
          ? (contentsRoot.dataset.txtDeleting || 'Deleting...')
          : (contentsRoot.dataset.txtConfirmBtn || 'Confirm delete');
        okB.disabled = deletingEntry;
        okB.addEventListener('click', function () {
          deleteEntry(cur.name);
        });
        acts.appendChild(cancelB);
        acts.appendChild(okB);
        bar.appendChild(msg);
        bar.appendChild(acts);
        detailEl.appendChild(bar);
      }

      if (moveNotice && moveNotice.text) {
        var mvBox = document.createElement('div');
        mvBox.className = 'notice os-move-notice' + (moveNotice.kind === 'error' ? ' error' : '');
        mvBox.setAttribute('role', moveNotice.kind === 'error' ? 'alert' : 'status');
        mvBox.textContent = moveNotice.text;
        detailEl.appendChild(mvBox);
      }

      if (infs.length === 0) {
        if (cur.kind === 'dir' && (cur.file_count || 0) === 0) {
          var emptyBox = document.createElement('div');
          emptyBox.className = 'os-empty-folder';
          var emptyMsg = document.createElement('p');
          emptyMsg.textContent = contentsRoot.dataset.txtEmptyFolderHint || 'This folder is empty — drag drivers here from another folder or upload files.';
          emptyBox.appendChild(emptyMsg);
          var hasEmptyActs = canRename || (canDelete && confirmDeleteEntry !== cur.name);
          if (hasEmptyActs) {
            var emptyActs = document.createElement('div');
            emptyActs.className = 'os-empty-folder-actions';
            if (canRename) {
              var uploadEmptyBtn = document.createElement('button');
              uploadEmptyBtn.type = 'button';
              uploadEmptyBtn.className = 'btn btn-sm';
              uploadEmptyBtn.textContent = contentsRoot.dataset.txtUploadDrivers || 'Upload drivers';
              uploadEmptyBtn.addEventListener('click', function () {
                if (typeof openAddDialog === 'function') openAddDialog(cur.name);
              });
              emptyActs.appendChild(uploadEmptyBtn);
            }
            if (canDelete && confirmDeleteEntry !== cur.name) {
              var delEmptyBtn = document.createElement('button');
              delEmptyBtn.type = 'button';
              delEmptyBtn.className = 'btn btn-sm btn-danger';
              delEmptyBtn.textContent = contentsRoot.dataset.txtDeleteEmptyFolder || 'Delete empty folder';
              delEmptyBtn.addEventListener('click', function () {
                confirmDeleteEntry = cur.name;
                renderContents();
              });
              emptyActs.appendChild(delEmptyBtn);
            }
            emptyBox.appendChild(emptyActs);
          }
          detailEl.appendChild(emptyBox);
        } else {
          var noInf = document.createElement('p');
          noInf.className = 'muted';
          noInf.textContent = contentsRoot.dataset.txtNoInf || 'No .inf files.';
          detailEl.appendChild(noInf);
        }
      } else {
        // Keep selection scoped to INFs that still exist in the current folder.
        var curPathSet = Object.create(null);
        allInfs.forEach(function (item) { curPathSet[item.path] = item; });
        var selectedList = [];
        Object.keys(selectedINFPaths).forEach(function (p) {
          if (curPathSet[p]) selectedList.push(curPathSet[p]);
          else delete selectedINFPaths[p];
        });
        var showChecks = canSelect && infSelectMode;
        var otherDirs = (canMove && cur.kind === 'dir')
          ? entries.filter(function (e) { return e.kind === 'dir' && e.name !== cur.name; })
          : [];
        var hasOtherDirs = otherDirs.length > 0;
        var movableSelected = selectedList.filter(function (it) { return it.delete_kind === 'dir'; });

        if (showChecks) {
          var bulkBar = document.createElement('div');
          bulkBar.className = 'os-inf-bulk-bar';
          var bulkInfo = document.createElement('span');
          var bulkText = (contentsRoot.dataset.txtSelected || 'Selected:') + ' ' + selectedList.length;
          if (hasOtherDirs && movableSelected.length > 0) {
            bulkText += ' · ' + (contentsRoot.dataset.txtDragHint || 'drag via ⋮⋮ to a folder on the left');
          }
          bulkInfo.textContent = bulkText;
          var bulkActs = document.createElement('div');
          bulkActs.className = 'os-inf-bulk-actions';
          if (hasOtherDirs) {
            var moveSel = document.createElement('select');
            moveSel.className = 'os-inf-move-select mono';
            moveSel.setAttribute('aria-label', contentsRoot.dataset.txtMoveTarget || 'Target folder');
            var hasSaved = otherDirs.some(function (d) { return d.name === selectedMoveTarget; });
            if (!hasSaved) selectedMoveTarget = otherDirs[0].name;
            otherDirs.forEach(function (d) {
              var opt = document.createElement('option');
              opt.value = d.name;
              opt.textContent = d.name + '/';
              if (d.name === selectedMoveTarget) opt.selected = true;
              moveSel.appendChild(opt);
            });
            moveSel.value = selectedMoveTarget;
            moveSel.addEventListener('change', function () {
              selectedMoveTarget = moveSel.value;
            });
            var moveBtn = document.createElement('button');
            moveBtn.type = 'button';
            moveBtn.className = 'btn btn-sm os-inf-move-btn';
            moveBtn.disabled = movableSelected.length === 0 || movingINFs;
            moveBtn.textContent = (contentsRoot.dataset.txtMoveBtn || 'Move') + ' (' + movableSelected.length + ')';
            moveBtn.addEventListener('click', function () {
              var tgt = moveSel.value || selectedMoveTarget;
              if (!tgt || !movableSelected.length) return;
              moveINFsToDir(movableSelected.map(function (it) { return it.path; }), tgt);
            });
            bulkActs.appendChild(moveSel);
            bulkActs.appendChild(moveBtn);
          }
          if (selectedList.length > 0) {
            var clearSelBtn = document.createElement('button');
            clearSelBtn.type = 'button';
            clearSelBtn.className = 'btn btn-sm';
            clearSelBtn.textContent = contentsRoot.dataset.txtClearSel || 'Clear selection';
            clearSelBtn.addEventListener('click', function () {
              selectedINFPaths = Object.create(null);
              renderContents();
            });
            bulkActs.appendChild(clearSelBtn);
          }
          var cancelSelBtn = document.createElement('button');
          cancelSelBtn.type = 'button';
          cancelSelBtn.className = 'btn btn-sm';
          cancelSelBtn.textContent = contentsRoot.dataset.txtCancel || 'Cancel';
          cancelSelBtn.addEventListener('click', function () {
            infSelectMode = false;
            selectedINFPaths = Object.create(null);
            renderContents();
          });
          bulkActs.appendChild(cancelSelBtn);
          if (canDelete) {
            var delSelBtn = document.createElement('button');
            delSelBtn.type = 'button';
            delSelBtn.className = 'btn btn-sm btn-danger';
            delSelBtn.disabled = selectedList.length === 0;
            delSelBtn.textContent = (contentsRoot.dataset.txtDelSelected || 'Delete selected') + ' (' + selectedList.length + ')';
            delSelBtn.addEventListener('click', function () {
              openINFDeleteDialog(selectedList);
            });
            bulkActs.appendChild(delSelBtn);
          }
          bulkBar.appendChild(bulkInfo);
          bulkBar.appendChild(bulkActs);
          detailEl.appendChild(bulkBar);
        }

        var tbl = document.createElement('table');
        tbl.className = 'lib-table os-inf-table';
        var thead = document.createElement('thead');
        var htr = document.createElement('tr');
        if (canMove) {
          var thHandle = document.createElement('th');
          thHandle.className = 'col-handle';
          htr.appendChild(thHandle);
        }
        if (showChecks) {
          var thChk = document.createElement('th');
          thChk.className = 'col-check';
          var allChk = document.createElement('input');
          allChk.type = 'checkbox';
          allChk.setAttribute('aria-label', contentsRoot.dataset.txtSelectAll || 'Select all');
          var visSelected = infs.filter(function (item) { return !!selectedINFPaths[item.path]; }).length;
          allChk.checked = visSelected > 0 && visSelected === infs.length;
          allChk.indeterminate = visSelected > 0 && visSelected < infs.length;
          allChk.addEventListener('change', function () {
            if (allChk.checked) {
              infs.forEach(function (item) { selectedINFPaths[item.path] = true; });
            } else {
              infs.forEach(function (item) { delete selectedINFPaths[item.path]; });
            }
            renderContents();
          });
          thChk.appendChild(allChk);
          htr.appendChild(thChk);
        }
        var th1 = document.createElement('th');
        th1.textContent = contentsRoot.dataset.txtInfCol || 'INF';
        var thVer = document.createElement('th');
        thVer.className = 'col-right';
        thVer.textContent = contentsRoot.dataset.txtVerCol || 'DriverVer';
        var thSha = document.createElement('th');
        thSha.className = 'col-mid';
        thSha.textContent = 'SHA-256';
        var th2 = document.createElement('th');
        th2.className = 'col-right';
        th2.textContent = contentsRoot.dataset.txtSizeCol || 'Size';
        htr.appendChild(th1);
        htr.appendChild(thVer);
        htr.appendChild(thSha);
        htr.appendChild(th2);
        var showInfActions = canDelete || (canMove && cur.kind === 'dir');
        if (showInfActions) {
          var thAct = document.createElement('th');
          thAct.className = 'col-act';
          htr.appendChild(thAct);
        }
        thead.appendChild(htr);
        tbl.appendChild(thead);

        var tbody = document.createElement('tbody');
        var highlightedRow = null;
        infs.forEach(function (inf, infIdx) {
          var tr = document.createElement('tr');
          tr.setAttribute('data-inf-path', inf.path);
          var infDup = dupInfo.infDups[cur.name + '|' + inf.path];
          var isSelected = showChecks && !!selectedINFPaths[inf.path];
          var isMovable = canMove && cur.kind === 'dir' && inf.delete_kind === 'dir';
          var isHighlighted = !!(highlightINFTarget && highlightINFTarget.entry === cur.name && highlightINFTarget.path === inf.path);
          var rowClasses = [];
          if (infDup) rowClasses.push('is-dup-row');
          if (isSelected) rowClasses.push('is-selected-row');
          if (isHighlighted) {
            rowClasses.push('is-config-highlighted');
            highlightedRow = tr;
          }
          if (rowClasses.length) tr.className = rowClasses.join(' ');
          if (isMovable) {
            tr.draggable = true;
            tr.addEventListener('dragstart', function (ev) {
              if (showChecks && selectedINFPaths[inf.path]) {
                draggingINFPaths = selectedList.filter(function (it) { return it.delete_kind === 'dir'; }).map(function (it) { return it.path; });
              } else {
                draggingINFPaths = [inf.path];
              }
              if (ev.dataTransfer) {
                ev.dataTransfer.effectAllowed = 'move';
                ev.dataTransfer.setData('text/plain', draggingINFPaths.join('\n'));
              }
              tr.classList.add('is-dragging');
            });
            tr.addEventListener('dragend', function () {
              tr.classList.remove('is-dragging');
              draggingINFPaths = [];
              listEl.querySelectorAll('.is-drop-target').forEach(function (el) {
                el.classList.remove('is-drop-target');
              });
            });
          }
          if (canMove) {
            var tdH = document.createElement('td');
            tdH.className = 'col-handle';
            var hSpan = document.createElement('span');
            hSpan.className = 'os-inf-drag-handle' + (isMovable ? '' : ' is-disabled');
            hSpan.innerHTML = '<svg viewBox="0 0 16 16" fill="currentColor" aria-hidden="true"><circle cx="5.5" cy="3.5" r="1.2"/><circle cx="10.5" cy="3.5" r="1.2"/><circle cx="5.5" cy="8" r="1.2"/><circle cx="10.5" cy="8" r="1.2"/><circle cx="5.5" cy="12.5" r="1.2"/><circle cx="10.5" cy="12.5" r="1.2"/></svg>';
            hSpan.title = isMovable
              ? (contentsRoot.dataset.txtDragTitle || 'Drag to another folder')
              : (contentsRoot.dataset.txtDragShared || 'This folder contains multiple INFs; a single driver cannot be moved separately');
            hSpan.setAttribute('aria-hidden', 'true');
            tdH.appendChild(hSpan);
            tr.appendChild(tdH);
          }
          if (showChecks) {
            var tdChk = document.createElement('td');
            tdChk.className = 'col-check';
            var rowChk = document.createElement('input');
            rowChk.type = 'checkbox';
            rowChk.checked = isSelected;
            rowChk.setAttribute('aria-label', (contentsRoot.dataset.txtSelectInf || 'Select driver') + ': ' + inf.path);
            rowChk.addEventListener('change', function () {
              if (rowChk.checked) selectedINFPaths[inf.path] = true;
              else delete selectedINFPaths[inf.path];
              renderContents();
            });
            tdChk.appendChild(rowChk);
            tr.appendChild(tdChk);
          }
          var td1 = document.createElement('td');
          var displayInfPath = inf.path || '';
          var dirPrefix = cur.kind === 'dir' ? (cur.name + '/') : '';
          if (dirPrefix && displayInfPath.indexOf(dirPrefix) === 0 && displayInfPath.length > dirPrefix.length) {
            displayInfPath = displayInfPath.slice(dirPrefix.length);
          }
          var infName = document.createElement('span');
          infName.className = 'mono os-inf-name';
          infName.textContent = displayInfPath;
          if (inf.mod_time) {
            var mdTip = new Date(inf.mod_time);
            if (!isNaN(mdTip.getTime()) && mdTip.getFullYear() >= 1980) {
              infName.title = (contentsRoot.dataset.txtDateCol || 'File date') + ': ' + mdTip.toLocaleString();
            }
          }
          td1.appendChild(infName);
          var metaParts = [];
          if (inf.class) metaParts.push(inf.class);
          if (inf.provider) metaParts.push(inf.provider);
          if (inf.hardware_ids && inf.hardware_ids.length) {
            var displayHw = inf.hardware_ids[0];
            if (tokens.length > 0) {
              var matchedHw = inf.hardware_ids.find(function (id) {
                var low = id.toLowerCase();
                return tokens.some(function (t) { return low.indexOf(t) !== -1; });
              });
              if (matchedHw) displayHw = matchedHw;
            }
            metaParts.push(displayHw + (inf.hardware_ids.length > 1 ? ' (+' + (inf.hardware_ids.length - 1) + ')' : ''));
          }
          if (metaParts.length) {
            var metaSm = document.createElement('small');
            metaSm.className = 'muted mono';
            metaSm.textContent = metaParts.join(' · ');
            if (inf.hardware_ids && inf.hardware_ids.length) metaSm.title = inf.hardware_ids.join('\n');
            td1.appendChild(metaSm);
          }
          if (infDup && infDup.others.length) {
            var enLang2 = (document.documentElement.lang || '').toLowerCase().indexOf('en') === 0;
            var dupWrap = document.createElement('div');
            dupWrap.className = 'os-inf-dup-wrap';
            var dupBtn = document.createElement('button');
            dupBtn.type = 'button';
            dupBtn.className = 'os-inf-dup-chip';
            dupBtn.textContent = (infDup.kind === 'exact'
              ? (enLang2 ? 'duplicate · ' : 'дубликат · ')
              : (enLang2 ? 'other version · ' : 'версия · ')) + infDup.others[0] + (infDup.others.length > 1 ? ' +' + (infDup.others.length - 1) : '');
            dupBtn.title = infDup.others.join(', ');
            dupBtn.addEventListener('click', function () {
              var targetName = infDup.others[0];
              var targetEntry = entries.find(function (e) { return e.name === targetName; });
              var targetPath = infDup.targetPath;
              if (infDup.kind === 'exact' && targetEntry) {
                var exact = (targetEntry.infs || []).find(function (other) { return other.sha256 === inf.sha256; });
                targetPath = exact && exact.path;
              }
              if (filterInput && filterInput.value) {
                var folderHidden = !visible.some(function (e) { return e.name === targetName; });
                var qTokens = filterInput.value.trim().toLowerCase().split(/\s+/).filter(Boolean);
                var targetInf = (targetEntry && targetPath)
                  ? (targetEntry.infs || []).find(function (other) { return other.path === targetPath; })
                  : null;
                var infHidden = !!(qTokens.length && targetInf && !infMatchesTokens(targetInf, qTokens));
                if (folderHidden || infHidden) filterInput.value = '';
              }
              if (selectedEntryName !== targetName) {
                selectedINFPaths = Object.create(null);
                infSelectMode = false;
                moveNotice = null;
              }
              selectedEntryName = targetName;
              highlightINFTarget = targetPath ? { entry: targetName, path: targetPath } : null;
              confirmDeleteEntry = null;
              renderContents();
            });
            dupWrap.appendChild(dupBtn);
            td1.appendChild(dupWrap);
          }

          var tdVer = document.createElement('td');
          tdVer.className = 'col-right nowrap os-inf-ver-cell';
          if (inf.driver_version || inf.driver_date) {
            var dFmt = inf.driver_date && /^\d{4}-\d{2}-\d{2}/.test(inf.driver_date)
              ? (inf.driver_date.slice(8, 10) + '.' + inf.driver_date.slice(5, 7) + '.' + inf.driver_date.slice(0, 4))
              : (inf.driver_date || '');
            var vTop = document.createElement('span');
            vTop.className = 'mono';
            vTop.textContent = inf.driver_version || dFmt || '—';
            tdVer.appendChild(vTop);
            if (inf.driver_version && dFmt) {
              var dSub = document.createElement('small');
              dSub.className = 'mono muted';
              dSub.textContent = dFmt;
              tdVer.appendChild(dSub);
            }
          } else {
            tdVer.className = 'col-right muted';
            tdVer.textContent = '—';
          }

          var tdSha = document.createElement('td');
          tdSha.className = 'col-mid nowrap';
          if (inf.sha256) {
            if (typeof window !== 'undefined' && typeof window.ombCreateSHAChip === 'function') {
              tdSha.appendChild(window.ombCreateSHAChip(inf.sha256));
            } else {
              tdSha.className = 'col-mid mono muted nowrap';
              tdSha.textContent = inf.sha256.length > 8 ? inf.sha256.slice(0, 4) + '…' + inf.sha256.slice(-4) : inf.sha256;
              tdSha.title = inf.sha256;
            }
          } else {
            tdSha.className = 'col-mid mono muted nowrap';
            tdSha.textContent = '—';
          }

          var td2 = document.createElement('td');
          td2.className = 'col-right mono muted nowrap';
          td2.textContent = formatSize(inf.size_bytes || 0);
          tr.appendChild(td1);
          tr.appendChild(tdVer);
          tr.appendChild(tdSha);
          tr.appendChild(td2);
          if (showInfActions) {
            var tdAct = document.createElement('td');
            tdAct.className = 'col-act';
            var infMenuID = 'os-inf-menu-' + infIdx;
            var infMenuBtn = document.createElement('button');
            infMenuBtn.type = 'button';
            infMenuBtn.className = 'btn row-menu-btn os-inf-menu-btn';
            infMenuBtn.setAttribute('data-row-menu', '');
            infMenuBtn.setAttribute('popovertarget', infMenuID);
            infMenuBtn.setAttribute('aria-haspopup', 'menu');
            infMenuBtn.setAttribute('aria-expanded', 'false');
            var infActLbl = contentsRoot.dataset.txtInfActions || 'Driver actions';
            infMenuBtn.title = infActLbl;
            infMenuBtn.setAttribute('aria-label', infActLbl + ': ' + inf.path);
            infMenuBtn.innerHTML = '<svg class="row-menu-icon" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" aria-hidden="true"><path d="M2.5 4h11M2.5 8h11M2.5 12h11"/></svg>';
            tdAct.appendChild(infMenuBtn);

            var infPop = document.createElement('div');
            infPop.id = infMenuID;
            infPop.className = 'row-menu-popover';
            infPop.setAttribute('popover', '');
            infPop.setAttribute('role', 'menu');

            var showMoveItem = canMove && cur.kind === 'dir';
            if (showMoveItem) {
              var moveMenuItem = document.createElement('button');
              moveMenuItem.type = 'button';
              moveMenuItem.className = 'row-menu-item';
              moveMenuItem.setAttribute('role', 'menuitem');
              moveMenuItem.setAttribute('data-close-popover', '');
              moveMenuItem.setAttribute('data-inf-action', 'move');
              moveMenuItem.textContent = contentsRoot.dataset.txtMoveInfMenu || 'Move…';
              if (!isMovable) {
                moveMenuItem.disabled = true;
                moveMenuItem.title = contentsRoot.dataset.txtDragShared || 'This folder contains multiple INFs; a single driver cannot be moved separately';
              } else if (!hasOtherDirs) {
                moveMenuItem.disabled = true;
                moveMenuItem.title = contentsRoot.dataset.txtMoveNoDirs || 'No other folders in this pack — create a new folder first';
              } else {
                moveMenuItem.addEventListener('click', function () {
                  openINFMoveDialog(inf, otherDirs);
                });
              }
              infPop.appendChild(moveMenuItem);
            }
            if (canDelete) {
              if (showMoveItem) {
                var infSep = document.createElement('hr');
                infSep.className = 'row-menu-sep';
                infSep.setAttribute('role', 'separator');
                infPop.appendChild(infSep);
              }
              var delMenuItem = document.createElement('button');
              delMenuItem.type = 'button';
              delMenuItem.className = 'row-menu-item row-menu-danger';
              delMenuItem.setAttribute('role', 'menuitem');
              delMenuItem.setAttribute('data-close-popover', '');
              delMenuItem.setAttribute('data-inf-action', 'delete');
              delMenuItem.textContent = contentsRoot.dataset.txtDelShort || 'Delete';
              delMenuItem.addEventListener('click', function () {
                openINFDeleteDialog([inf]);
              });
              infPop.appendChild(delMenuItem);
            }
            tdAct.appendChild(infPop);
            tr.appendChild(tdAct);
          }
          tbody.appendChild(tr);
        });
        tbl.appendChild(tbody);
        detailEl.appendChild(tbl);
        if (highlightINFTarget && highlightINFTarget.entry === cur.name) {
          highlightINFTarget = null;
        }
        if (highlightedRow && typeof highlightedRow.scrollIntoView === 'function') {
          var reduced = typeof window !== 'undefined' && typeof window.matchMedia === 'function' && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
          highlightedRow.scrollIntoView({ behavior: reduced ? 'auto' : 'smooth', block: 'center' });
        }
      }
    }

    function deleteEntry(name) {
      if (deletingEntry) return;
      deletingEntry = true;
      renderContents();

      var body = new URLSearchParams();
      body.set('csrf', csrfToken);
      body.append('name', name);

      fetch('/drivers/os/' + encodeURIComponent(packID) + '/items/delete', {
        method: 'POST',
        headers: { 'Content-Type': 'application/x-www-form-urlencoded;charset=UTF-8' },
        body: body.toString()
      })
        .then(function (resp) {
          return resp.json().then(function (data) {
            if (!resp.ok || !data || !data.ok) {
              throw new Error((data && data.error) || ('HTTP ' + resp.status));
            }
            return data;
          });
        })
        .then(function (data) {
          deletingEntry = false;
          confirmDeleteEntry = null;
          if (data.contents) {
            contentsState = data.contents;
            renderContents();
          } else {
            loadContents();
          }
        })
        .catch(function (err) {
          deletingEntry = false;
          confirmDeleteEntry = null;
          if (statusEl) {
            statusEl.hidden = false;
            statusEl.textContent = err.message || (contentsRoot.dataset.txtError || 'Error');
          }
          renderContents();
        });
    }

    function loadContents() {
      if (statusEl) {
        statusEl.hidden = false;
        statusEl.textContent = contentsRoot.dataset.txtLoading || 'Loading...';
      }
      fetch('/drivers/os/' + encodeURIComponent(packID) + '/contents', { credentials: 'same-origin' })
        .then(function (resp) {
          if (!resp.ok) throw new Error('HTTP ' + resp.status);
          return resp.json();
        })
        .then(function (data) {
          contentsState = data;
          renderContents();
        })
        .catch(function (err) {
          if (typeof console !== 'undefined' && console.error) {
            console.error('OMB os-drivers contents load failed:', err);
          }
          if (splitEl) splitEl.hidden = true;
          if (statusEl) {
            statusEl.hidden = false;
            statusEl.innerHTML = '';
            var txt = document.createElement('span');
            txt.textContent = (contentsRoot.dataset.txtError || 'Failed to load') + ' ';
            var retryBtn = document.createElement('button');
            retryBtn.type = 'button';
            retryBtn.className = 'btn btn-sm';
            retryBtn.textContent = contentsRoot.dataset.txtRetry || 'Retry';
            retryBtn.addEventListener('click', loadContents);
            statusEl.appendChild(txt);
            statusEl.appendChild(retryBtn);
          }
        });
    }

    loadContents();

    // Create empty top-level folder dialog (#os-folder-create-dialog).
    var createFolderBtn = document.getElementById('os-contents-new-folder');
    var createFolderDialog = document.getElementById('os-folder-create-dialog');
    var createFolderForm = document.getElementById('os-folder-create-form');
    var createFolderInput = document.getElementById('os-folder-create-input');
    var createFolderPreview = document.getElementById('os-folder-create-preview');
    var createFolderErrBox = document.getElementById('os-folder-create-error');
    var createFolderSubmitBtn = document.getElementById('os-folder-create-submit');
    var creatingFolder = false;

    function updateCreateFolderPreview() {
      if (!createFolderPreview || !createFolderInput) return;
      var val = createFolderInput.value.trim();
      createFolderPreview.textContent = '';
      createFolderPreview.appendChild(document.createTextNode('Y:\\os-drivers\\' + packSlug + '\\'));
      var strong = document.createElement('strong');
      strong.textContent = val || '…';
      createFolderPreview.appendChild(strong);
    }

    function syncCreateFolderSubmit() {
      if (!createFolderSubmitBtn) return;
      var val = createFolderInput ? createFolderInput.value.trim() : '';
      createFolderSubmitBtn.disabled = creatingFolder || !val;
    }

    function openCreateFolderDialog() {
      if (!createFolderDialog || !createFolderInput) return;
      creatingFolder = false;
      if (createFolderErrBox) { createFolderErrBox.hidden = true; createFolderErrBox.textContent = ''; }
      if (createFolderSubmitBtn) {
        createFolderSubmitBtn.textContent = (createFolderForm && createFolderForm.dataset.txtSubmit) || 'Create folder';
      }
      createFolderInput.value = '';
      syncCreateFolderSubmit();
      updateCreateFolderPreview();
      createFolderDialog.showModal();
      createFolderInput.focus();
    }

    if (createFolderBtn) {
      createFolderBtn.addEventListener('click', openCreateFolderDialog);
    }
    if (createFolderInput) {
      createFolderInput.addEventListener('input', function () {
        if (createFolderErrBox) { createFolderErrBox.hidden = true; createFolderErrBox.textContent = ''; }
        syncCreateFolderSubmit();
        updateCreateFolderPreview();
      });
    }
    if (createFolderForm) {
      createFolderForm.addEventListener('submit', function (ev) {
        ev.preventDefault();
        if (creatingFolder) return;
        var nextName = createFolderInput ? createFolderInput.value.trim() : '';
        function showCreateErr(msg) {
          if (createFolderErrBox) { createFolderErrBox.textContent = msg; createFolderErrBox.hidden = false; }
        }
        if (!nextName) {
          showCreateErr(createFolderForm.dataset.errEmpty || 'Enter a folder name');
          return;
        }
        if (nextName.charAt(0) === '.' || !/^[A-Za-z0-9._-]{1,120}$/.test(nextName)) {
          showCreateErr(createFolderForm.dataset.errChars || 'Invalid folder name');
          return;
        }
        creatingFolder = true;
        if (createFolderSubmitBtn) {
          createFolderSubmitBtn.disabled = true;
          createFolderSubmitBtn.textContent = createFolderForm.dataset.txtSaving || 'Creating...';
        }
        if (createFolderErrBox) { createFolderErrBox.hidden = true; createFolderErrBox.textContent = ''; }

        var body = new URLSearchParams();
        body.set('csrf', createFolderForm.dataset.csrf || csrfToken);
        body.set('name', nextName);

        fetch('/drivers/os/' + encodeURIComponent(createFolderForm.dataset.packId || packID) + '/items/create-folder', {
          method: 'POST',
          headers: { 'Content-Type': 'application/x-www-form-urlencoded;charset=UTF-8' },
          body: body.toString()
        })
          .then(function (resp) {
            return resp.json().then(function (data) {
              if (!resp.ok || !data || !data.ok) {
                throw new Error((data && data.error) || ('HTTP ' + resp.status));
              }
              return data;
            });
          })
          .then(function (data) {
            creatingFolder = false;
            if (createFolderSubmitBtn) {
              createFolderSubmitBtn.textContent = createFolderForm.dataset.txtSubmit || 'Create folder';
            }
            syncCreateFolderSubmit();
            selectedEntryName = data.folder || nextName;
            confirmDeleteEntry = null;
            selectedINFPaths = Object.create(null);
            infSelectMode = false;
            moveNotice = null;
            if (data.contents) {
              contentsState = data.contents;
              renderContents();
            } else {
              loadContents();
            }
            if (createFolderDialog && createFolderDialog.open) createFolderDialog.close();
          })
          .catch(function (err) {
            creatingFolder = false;
            if (createFolderSubmitBtn) {
              createFolderSubmitBtn.textContent = createFolderForm.dataset.txtSubmit || 'Create folder';
            }
            syncCreateFolderSubmit();
            showCreateErr(err.message || (createFolderForm.dataset.errNet || 'Network error'));
          });
      });
    }

    // Rename subfolder dialog (#os-driver-rename-dialog).
    var renameDialog = document.getElementById('os-driver-rename-dialog');
    var renameForm = document.getElementById('os-driver-rename-form');
    var renameInput = document.getElementById('os-driver-rename-input');
    var renamePreview = document.getElementById('os-driver-rename-preview');
    var renameErrBox = document.getElementById('os-driver-rename-error');
    var renameSubmitBtn = document.getElementById('os-driver-rename-submit');
    var renameSourceName = '';
    var renamingEntry = false;

    function suggestSafeFolderName(name) {
      if (!/[^\x00-\x7F]/.test(name) && /^[A-Za-z0-9._-]+$/.test(name) && name.charAt(0) !== '.') {
        return name;
      }
      var map = {
        'а':'a','б':'b','в':'v','г':'g','д':'d','е':'e','ё':'e','ж':'zh','з':'z','и':'i','й':'y',
        'к':'k','л':'l','м':'m','н':'n','о':'o','п':'p','р':'r','с':'s','т':'t','у':'u','ф':'f',
        'х':'h','ц':'ts','ч':'ch','ш':'sh','щ':'sch','ъ':'','ы':'y','ь':'','э':'e','ю':'yu','я':'ya'
      };
      var out = '';
      for (var i = 0; i < name.length; i++) {
        var ch = name.charAt(i);
        var low = ch.toLowerCase();
        if (Object.prototype.hasOwnProperty.call(map, low)) {
          out += map[low];
        } else if (/[A-Za-z0-9._-]/.test(ch)) {
          out += ch;
        } else if (/[\s/\\]+/.test(ch)) {
          out += '-';
        }
      }
      out = out.replace(/-+/g, '-').replace(/^[.\-]+|[.\-]+$/g, '');
      if (out.length > 120) out = out.slice(0, 120);
      return out || 'drivers';
    }

    function updateRenamePreview() {
      if (!renamePreview || !renameInput) return;
      var val = renameInput.value.trim();
      renamePreview.textContent = '';
      renamePreview.appendChild(document.createTextNode('Y:\\os-drivers\\' + packSlug + '\\'));
      var strong = document.createElement('strong');
      strong.textContent = val || '…';
      renamePreview.appendChild(strong);
    }

    function openRenameDialog(entryName) {
      if (!renameDialog || !renameInput) return;
      renameSourceName = entryName;
      renamingEntry = false;
      if (renameErrBox) { renameErrBox.hidden = true; renameErrBox.textContent = ''; }
      if (renameSubmitBtn) {
        renameSubmitBtn.disabled = false;
        renameSubmitBtn.textContent = (renameForm && renameForm.dataset.txtSubmit) || 'Rename';
      }
      renameInput.value = suggestSafeFolderName(entryName);
      updateRenamePreview();
      renameDialog.showModal();
      renameInput.focus();
      renameInput.select();
    }

    if (renameInput) {
      renameInput.addEventListener('input', function () {
        if (renameErrBox) { renameErrBox.hidden = true; renameErrBox.textContent = ''; }
        updateRenamePreview();
      });
    }

    if (renameForm) {
      renameForm.addEventListener('submit', function (ev) {
        ev.preventDefault();
        if (renamingEntry) return;
        var nextName = renameInput ? renameInput.value.trim() : '';
        function showRenameErr(msg) {
          if (renameErrBox) { renameErrBox.textContent = msg; renameErrBox.hidden = false; }
        }
        if (!nextName) {
          showRenameErr(renameForm.dataset.errEmpty || 'Enter a new folder name');
          return;
        }
        if (nextName === renameSourceName) {
          showRenameErr(renameForm.dataset.errSame || 'Folder name did not change');
          return;
        }
        if (nextName.charAt(0) === '.' || !/^[A-Za-z0-9._-]{1,120}$/.test(nextName)) {
          showRenameErr(renameForm.dataset.errChars || 'Invalid folder name');
          return;
        }
        renamingEntry = true;
        if (renameSubmitBtn) {
          renameSubmitBtn.disabled = true;
          renameSubmitBtn.textContent = renameForm.dataset.txtSaving || 'Saving...';
        }
        if (renameErrBox) { renameErrBox.hidden = true; renameErrBox.textContent = ''; }

        var body = new URLSearchParams();
        body.set('csrf', renameForm.dataset.csrf || csrfToken);
        body.set('old_name', renameSourceName);
        body.set('new_name', nextName);

        fetch('/drivers/os/' + encodeURIComponent(renameForm.dataset.packId || packID) + '/items/rename', {
          method: 'POST',
          headers: { 'Content-Type': 'application/x-www-form-urlencoded;charset=UTF-8' },
          body: body.toString()
        })
          .then(function (resp) {
            return resp.json().then(function (data) {
              if (!resp.ok || !data || !data.ok) {
                throw new Error((data && data.error) || ('HTTP ' + resp.status));
              }
              return data;
            });
          })
          .then(function (data) {
            renamingEntry = false;
            if (renameSubmitBtn) {
              renameSubmitBtn.disabled = false;
              renameSubmitBtn.textContent = renameForm.dataset.txtSubmit || 'Rename';
            }
            selectedEntryName = nextName;
            confirmDeleteEntry = null;
            if (data.contents) {
              contentsState = data.contents;
              renderContents();
            } else {
              loadContents();
            }
            if (renameDialog && renameDialog.open) renameDialog.close();
          })
          .catch(function (err) {
            renamingEntry = false;
            if (renameSubmitBtn) {
              renameSubmitBtn.disabled = false;
              renameSubmitBtn.textContent = renameForm.dataset.txtSubmit || 'Rename';
            }
            showRenameErr(err.message || (renameForm.dataset.errNet || 'Network error'));
          });
      });
    }

    // Add drivers into existing pack dialog (supports multi-ZIP, folder, or loose raw files).
    var addDialog = document.getElementById('os-driver-add-dialog');
    var openAddBtn = document.getElementById('os-pack-open-add');
    var addForm = document.getElementById('os-driver-add-form');
    var addParentSelect = document.getElementById('os-add-parent');
    var addZipRadio = document.getElementById('os-add-kind-zip');
    var addFolderRadio = document.getElementById('os-add-kind-folder');
    var addFilesRadio = document.getElementById('os-add-kind-files');
    var addZipWrap = document.getElementById('os-add-zip-wrap');
    var addFolderWrap = document.getElementById('os-add-folder-wrap');
    var addFilesWrap = document.getElementById('os-add-files-wrap');
    var addZipInput = document.getElementById('os-add-zip-file');
    var addFolderInput = document.getElementById('os-add-folder-files');
    var addFilesInput = document.getElementById('os-add-raw-files');
    var addZipPreview = document.getElementById('os-add-zip-preview');
    var addSubdirWrap = document.getElementById('os-add-subdir-wrap');
    var addSubdirInput = document.getElementById('os-add-subdir');
    var addSubdirOpt = document.getElementById('os-add-subdir-opt');
    var addSubdirHint = document.getElementById('os-add-subdir-hint');
    var addPreview = document.getElementById('os-add-preview');
    var addProgWrap = document.getElementById('os-add-progress');
    var addProgBar = document.getElementById('os-add-bar');
    var addProgStatus = document.getElementById('os-add-status');
    var addErrBox = document.getElementById('os-add-error');
    var addSubmitBtn = document.getElementById('os-add-submit');
    var addSubdirManuallyEdited = false;

    function currentAddKind() {
      if (addFilesRadio && addFilesRadio.checked) return 'files';
      if (addFolderRadio && addFolderRadio.checked) return 'folder';
      return 'zip';
    }

    function currentAddParent() {
      return addParentSelect ? (addParentSelect.value || '') : '';
    }

    function populateAddParentOptions(selectedParent) {
      if (!addParentSelect) return;
      addParentSelect.innerHTML = '';
      var rootOpt = document.createElement('option');
      rootOpt.value = '';
      rootOpt.textContent = ((addForm && addForm.dataset.txtRootTarget) || 'Pack root') + ' (' + packSlug + '\\)';
      addParentSelect.appendChild(rootOpt);
      var dirs = (contentsState && contentsState.entries ? contentsState.entries : []).filter(function (e) {
        return e.kind === 'dir';
      });
      dirs.forEach(function (d) {
        var opt = document.createElement('option');
        opt.value = d.name;
        opt.textContent = d.name + '/';
        addParentSelect.appendChild(opt);
      });
      var want = selectedParent || '';
      var exists = !want || dirs.some(function (d) { return d.name === want; });
      addParentSelect.value = exists ? want : '';
    }

    function updateAddPreviewAndHints() {
      var kind = currentAddKind();
      var parent = currentAddParent();
      var subVal = addSubdirInput ? addSubdirInput.value.trim() : '';
      var isMultiZip = kind === 'zip' && !!(addZipInput && addZipInput.files && addZipInput.files.length > 1);
      var isDirectFiles = kind === 'files' && !!parent && !subVal;

      if (addSubdirWrap) addSubdirWrap.hidden = isMultiZip;
      if (addSubdirOpt) addSubdirOpt.hidden = !(kind === 'files' && !!parent);
      if (addSubdirInput) {
        addSubdirInput.placeholder = (kind === 'files' && !!parent)
          ? ((addForm && addForm.dataset.txtSubdirPhDirect) || 'optional — otherwise directly into this folder')
          : 'WLAN';
      }
      if (addSubmitBtn) {
        addSubmitBtn.textContent = parent
          ? ((addForm && addForm.dataset.txtSubmitFolder) || 'Upload to folder')
          : ((addForm && addForm.dataset.txtSubmitPack) || 'Upload to pack');
      }
      if (addSubdirHint && addForm) {
        if (isDirectFiles) {
          addSubdirHint.textContent = addForm.dataset.txtFilesDirectNote || '';
        } else if (isMultiZip && parent) {
          addSubdirHint.textContent = addForm.dataset.txtMultiZipParent || '';
        } else if (parent) {
          addSubdirHint.textContent = addForm.dataset.txtSubdirHintParent || '';
        } else {
          addSubdirHint.textContent = addForm.dataset.txtSubdirHintRoot || '';
        }
      }
      if (kind === 'zip') {
        renderMultiZipPreview(addZipPreview, addZipInput ? addZipInput.files : null, parent);
      } else if (kind === 'files') {
        renderRawFilesPreview(addZipPreview, addFilesInput ? addFilesInput.files : null, addForm ? addForm.dataset.txtMoreFiles : '');
      } else if (addZipPreview) {
        addZipPreview.hidden = true;
        addZipPreview.innerHTML = '';
      }
      if (addPreview) {
        var prefix = 'Y:\\os-drivers\\' + packSlug + '\\' + (parent ? parent + '\\' : '');
        if (isMultiZip) {
          addPreview.hidden = true;
          addPreview.textContent = '';
        } else if (isDirectFiles) {
          addPreview.hidden = false;
          addPreview.textContent = '';
          addPreview.appendChild(document.createTextNode(prefix));
        } else if (subVal) {
          addPreview.hidden = false;
          addPreview.textContent = '';
          addPreview.appendChild(document.createTextNode(prefix));
          var strong = document.createElement('strong');
          strong.textContent = subVal + '\\';
          addPreview.appendChild(strong);
        } else {
          addPreview.hidden = true;
          addPreview.textContent = '';
        }
      }
    }

    function updateAddSubmitState() {
      if (!addSubmitBtn) return;
      var kind = currentAddKind();
      var input = kind === 'files' ? addFilesInput : (kind === 'folder' ? addFolderInput : addZipInput);
      var maxBytes = addForm ? (Number(addForm.dataset.maxBytes) || 0) : 0;
      var oversized = kind === 'files'
        ? findOversizedRawFilesBytes(addFilesInput, maxBytes)
        : findOversizedUploadBytes(kind === 'folder', addZipInput, addFolderInput, maxBytes);
      if (oversized > 0) {
        if (addErrBox) {
          addErrBox.textContent = formatTooLargeMessage(addForm ? addForm.dataset.errTooLarge : '', oversized);
          addErrBox.hidden = false;
          addErrBox.dataset.sizeError = '1';
        }
        addSubmitBtn.disabled = true;
        return;
      }
      if (addErrBox && addErrBox.dataset.sizeError === '1') {
        addErrBox.hidden = true;
        addErrBox.textContent = '';
        delete addErrBox.dataset.sizeError;
      }
      addSubmitBtn.disabled = !(input && input.files && input.files.length > 0);
    }

    function toggleAddKind() {
      var kind = currentAddKind();
      if (addZipWrap) addZipWrap.hidden = kind !== 'zip';
      if (addFolderWrap) addFolderWrap.hidden = kind !== 'folder';
      if (addFilesWrap) addFilesWrap.hidden = kind !== 'files';
      if (kind === 'files' && currentAddParent() && !addSubdirManuallyEdited && addSubdirInput) {
        addSubdirInput.value = '';
      } else if (!addSubdirManuallyEdited && addSubdirInput) {
        if (kind === 'zip' && addZipInput && addZipInput.files && addZipInput.files.length === 1) {
          addSubdirInput.value = suggestSlugFromName(addZipInput.files[0].name);
        } else if (kind === 'folder' && addFolderInput && addFolderInput.files && addFolderInput.files[0]) {
          var rel = addFolderInput.files[0].webkitRelativePath || addFolderInput.files[0].name;
          addSubdirInput.value = suggestSlugFromName(rel.split('/')[0]);
        } else if (kind === 'files' && !currentAddParent() && addFilesInput && addFilesInput.files && addFilesInput.files.length > 0) {
          addSubdirInput.value = suggestSlugFromRawFiles(addFilesInput.files);
        }
      }
      updateAddPreviewAndHints();
      updateAddSubmitState();
    }

    function openAddDialog(targetParent) {
      if (!addDialog) return;
      if (addErrBox) { addErrBox.hidden = true; addErrBox.textContent = ''; }
      if (addProgWrap) addProgWrap.hidden = true;
      if (addSubdirInput) addSubdirInput.value = '';
      addSubdirManuallyEdited = false;
      if (addZipPreview) { addZipPreview.hidden = true; addZipPreview.innerHTML = ''; }
      if (addZipInput) addZipInput.value = '';
      if (addFolderInput) addFolderInput.value = '';
      if (addFilesInput) addFilesInput.value = '';
      populateAddParentOptions(targetParent || '');
      if (addZipRadio && addFolderRadio && addFilesRadio) {
        if (targetParent) {
          addZipRadio.checked = false;
          addFolderRadio.checked = false;
          addFilesRadio.checked = true;
        } else {
          addZipRadio.checked = true;
          addFolderRadio.checked = false;
          addFilesRadio.checked = false;
        }
      }
      toggleAddKind();
      addDialog.showModal();
    }

    if (addZipRadio) addZipRadio.addEventListener('change', toggleAddKind);
    if (addFolderRadio) addFolderRadio.addEventListener('change', toggleAddKind);
    if (addFilesRadio) addFilesRadio.addEventListener('change', toggleAddKind);
    if (addParentSelect) {
      addParentSelect.addEventListener('change', function () {
        if (currentAddKind() === 'files' && currentAddParent() && !addSubdirManuallyEdited && addSubdirInput) {
          addSubdirInput.value = '';
        } else if (currentAddKind() === 'files' && !currentAddParent() && !addSubdirManuallyEdited && addSubdirInput && addFilesInput && addFilesInput.files && addFilesInput.files.length > 0) {
          addSubdirInput.value = suggestSlugFromRawFiles(addFilesInput.files);
        }
        updateAddPreviewAndHints();
        updateAddSubmitState();
      });
    }
    if (addSubdirInput) {
      addSubdirInput.addEventListener('input', function () {
        addSubdirManuallyEdited = addSubdirInput.value.trim() !== '';
        updateAddPreviewAndHints();
      });
    }

    if (openAddBtn && addDialog) {
      openAddBtn.addEventListener('click', function () {
        openAddDialog('');
      });
    }

    if (addZipInput) {
      addZipInput.addEventListener('change', function () {
        var files = addZipInput.files;
        if (files && files.length === 1 && addSubdirInput && !addSubdirManuallyEdited) {
          addSubdirInput.value = suggestSlugFromName(files[0].name);
        }
        updateAddPreviewAndHints();
        updateAddSubmitState();
      });
    }
    if (addFolderInput) {
      addFolderInput.addEventListener('change', function () {
        if (addFolderInput.files && addFolderInput.files[0] && addSubdirInput && !addSubdirManuallyEdited) {
          var rel = addFolderInput.files[0].webkitRelativePath || addFolderInput.files[0].name;
          addSubdirInput.value = suggestSlugFromName(rel.split('/')[0]);
        }
        updateAddPreviewAndHints();
        updateAddSubmitState();
      });
    }
    if (addFilesInput) {
      addFilesInput.addEventListener('change', function () {
        var files = addFilesInput.files;
        if (files && files.length > 0 && addSubdirInput && !addSubdirManuallyEdited && !currentAddParent()) {
          addSubdirInput.value = suggestSlugFromRawFiles(files);
        }
        updateAddPreviewAndHints();
        updateAddSubmitState();
      });
    }

    if (addForm) {
      updateAddPreviewAndHints();
      updateAddSubmitState();
      addForm.addEventListener('submit', function (ev) {
        ev.preventDefault();
        if (addErrBox) { addErrBox.hidden = true; addErrBox.textContent = ''; }
        var kind = currentAddKind();
        var parent = currentAddParent();
        var maxBytes = Number(addForm.dataset.maxBytes) || 0;
        var addOversized = kind === 'files'
          ? findOversizedRawFilesBytes(addFilesInput, maxBytes)
          : findOversizedUploadBytes(kind === 'folder', addZipInput, addFolderInput, maxBytes);
        if (addOversized > 0) {
          if (addErrBox) {
            addErrBox.textContent = formatTooLargeMessage(addForm.dataset.errTooLarge, addOversized);
            addErrBox.hidden = false;
          }
          return;
        }
        var queue = [];
        if (kind === 'files') {
          var rawFiles = addFilesInput ? addFilesInput.files : null;
          if (!rawFiles || !rawFiles.length) {
            if (addErrBox) {
              addErrBox.textContent = addForm.dataset.errRawFiles || 'Select driver files';
              addErrBox.hidden = false;
            }
            return;
          }
          var fdRaw = new FormData();
          for (var ri = 0; ri < rawFiles.length; ri++) {
            fdRaw.append('files', rawFiles[ri], rawFiles[ri].name);
          }
          var rawSub = addSubdirInput ? addSubdirInput.value.trim() : '';
          if (!parent && !rawSub) {
            rawSub = suggestSlugFromRawFiles(rawFiles);
          }
          queue.push({ parent: parent, subdir: rawSub, fd: fdRaw });
        } else {
          var built = buildQueueFromInputs(kind === 'folder', addZipInput, addFolderInput, addSubdirInput ? addSubdirInput.value : '');
          built.forEach(function (it) {
            queue.push({ parent: parent, subdir: it.subdir, fd: it.fd });
          });
        }
        if (queue.length === 0) {
          if (addErrBox) {
            addErrBox.textContent = kind === 'folder' ? (addForm.dataset.errFiles || 'Choose folder') : (addForm.dataset.errZip || 'Choose ZIP archive');
            addErrBox.hidden = false;
          }
          return;
        }
        if (addProgWrap) addProgWrap.hidden = false;
        if (addProgBar) addProgBar.style.width = '0%';
        if (addSubmitBtn) addSubmitBtn.disabled = true;

        uploadSubdirQueue(
          addForm.dataset.packId || packID, queue, addForm.dataset.csrf || '',
          addProgBar, addProgStatus, addForm.dataset.txtUploading, addForm.dataset.txtUnpacking, addForm.dataset.errNet
        ).then(function (lastResp) {
          updateAddSubmitState();
          if (lastResp && lastResp.contents) {
            contentsState = lastResp.contents;
            selectedEntryName = parent || queue[queue.length - 1].subdir;
            renderContents();
          } else {
            loadContents();
          }
          if (addDialog && addDialog.open) addDialog.close();
        }).catch(function (err) {
          updateAddSubmitState();
          if (addErrBox) {
            addErrBox.textContent = err.message || (addForm.dataset.errNet || 'Network error');
            addErrBox.hidden = false;
          }
        });
      });
    }
  }

  // Position native usage popovers on /drivers?tab=os.
  var activeUsagePop = null;
  function placeUsagePop() {
    if (!activeUsagePop || !activeUsagePop.panel.matches(':popover-open')) return;
    var gap = 6;
    var margin = 8;
    var rect = activeUsagePop.button.getBoundingClientRect();
    var panel = activeUsagePop.panel;
    var left = Math.max(margin, Math.min(rect.left, window.innerWidth - panel.offsetWidth - margin));
    var below = rect.bottom + gap;
    var top = below + panel.offsetHeight <= window.innerHeight - margin
      ? below
      : Math.max(margin, rect.top - panel.offsetHeight - gap);
    panel.style.left = left + 'px';
    panel.style.top = top + 'px';
  }
  if (typeof document !== 'undefined' && typeof document.addEventListener === 'function') {
    document.addEventListener('toggle', function (event) {
      var panel = event.target;
      if (!panel.matches || !panel.matches('.os-use-popover[popover]')) return;
      var button = document.querySelector('button[data-os-use-pop][popovertarget="' + CSS.escape(panel.id) + '"]');
      if (!button) return;
      var open = event.newState === 'open';
      button.setAttribute('aria-expanded', open ? 'true' : 'false');
      if (open) {
        if (activeUsagePop && activeUsagePop.panel !== panel && activeUsagePop.panel.matches(':popover-open') && typeof activeUsagePop.panel.hidePopover === 'function') {
          activeUsagePop.panel.hidePopover();
        }
        activeUsagePop = { button: button, panel: panel };
        placeUsagePop();
      } else if (activeUsagePop && activeUsagePop.panel === panel) {
        activeUsagePop = null;
      }
    }, true);
  }
  if (typeof window !== 'undefined' && typeof window.addEventListener === 'function') {
    window.addEventListener('resize', placeUsagePop);
    window.addEventListener('scroll', placeUsagePop, true);
  }
})();
