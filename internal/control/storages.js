(function () {
  'use strict';

  var smbDialog = document.getElementById('smb-create-dialog');
  var nfsDialog = document.getElementById('nfs-create-dialog');
  var localDirDialog = document.getElementById('local-dir-create-dialog');
  var localDirForm = document.getElementById('local-dir-create-form');
  var localDirPathInput = document.getElementById('local-dir-host-path');
  var localDirSubmitBtn = localDirDialog && localDirDialog.querySelector('[data-local-dir-submit]');
  var localDiskPicker = document.getElementById('local-disk-picker');
  var localDiskCards = document.getElementById('local-disk-cards');
  var retryDialog = document.getElementById('smb-retry-dialog');
  var nfsRetryDialog = document.getElementById('nfs-retry-dialog');
  var renameDialog = document.getElementById('storage-rename-dialog');
  var renameForm = renameDialog && renameDialog.querySelector('form');
  var renameNameInput = document.getElementById('storage-rename-name');
  var renameSave = renameDialog && renameDialog.querySelector('[data-storage-rename-save]');
  var deleteDialog = document.getElementById('storage-delete-dialog') || document.getElementById('smb-delete-dialog');
  var recoveryDialog = document.getElementById('storage-recovery-dialog');
  var recoveryForm = document.getElementById('storage-recovery-settings');
  var recoverySave = recoveryDialog && recoveryDialog.querySelector('[data-storage-recovery-save]');
  var fsDialog = document.getElementById('file-server-dialog');
  var fsForm = document.getElementById('file-server-form');
  var fsSave = fsDialog && fsDialog.querySelector('[data-file-server-save]');
  var smbCheck = document.getElementById('fs-smb-enabled');
  var sftpCheck = document.getElementById('fs-sftp-enabled');
  var sftpPortInput = document.getElementById('fs-sftp-port');
  var smbCard = document.getElementById('proto-card-smb');
  var sftpCard = document.getElementById('proto-card-sftp');
  var smbChip = document.getElementById('fs-smb-chip');
  var sftpChip = document.getElementById('fs-sftp-chip');
  var sftpAddr = document.getElementById('fs-sftp-addr');

  var smbForm = smbDialog && smbDialog.querySelector('form');
  var smbPathInput = smbDialog && smbDialog.querySelector('input[name="path"]');
  var smbUserInput = smbDialog && smbDialog.querySelector('input[name="username"]');
  var smbPwInput = smbDialog && smbDialog.querySelector('input[name="password"]');
  var smbSubmitBtn = smbDialog && (smbDialog.querySelector('[data-smb-submit]') || smbDialog.querySelector('button.btn-primary'));

  var nfsForm = nfsDialog && nfsDialog.querySelector('form');
  var nfsServerInput = nfsDialog && nfsDialog.querySelector('input[name="server"]');
  var nfsExportPathInput = nfsDialog && nfsDialog.querySelector('input[name="export_path"]');
  var nfsSubmitBtn = nfsDialog && (nfsDialog.querySelector('[data-nfs-submit]') || nfsDialog.querySelector('button.btn-primary'));

  var retryForm = retryDialog && retryDialog.querySelector('form');
  var retryUserInput = retryDialog && retryDialog.querySelector('input[name="username"]');
  var retryPwInput = retryDialog && retryDialog.querySelector('input[name="password"]');
  var retrySubmitBtn = retryDialog && (retryDialog.querySelector('[data-smb-retry-submit]') || retryDialog.querySelector('button.btn-primary'));

  function updateNfsSubmit() {
    if (!nfsSubmitBtn || !nfsServerInput || !nfsExportPathInput) return;
    var serverVal = (nfsServerInput.value || '').trim();
    var exportPathVal = (nfsExportPathInput.value || '').trim();
    var isValid = serverVal.length > 0 && exportPathVal.length > 0;
    if (nfsServerInput.validity && !nfsServerInput.validity.valid) isValid = false;
    if (nfsExportPathInput.validity && !nfsExportPathInput.validity.valid) isValid = false;
    nfsSubmitBtn.disabled = !isValid;
  }

  function formatDiskBytes(bytes) {
    if (!bytes || bytes <= 0) return '0 B';
    var units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
    var idx = 0;
    var val = bytes;
    while (val >= 1024 && idx < units.length - 1) {
      val = val / 1024;
      idx++;
    }
    return (idx >= 3 ? val.toFixed(1) : Math.round(val)) + ' ' + units[idx];
  }

  function updateLocalDirSubmit() {
    if (!localDirSubmitBtn || !localDirPathInput) return;
    var val = (localDirPathInput.value || '').trim();
    var isValid = val.length > 1 && val.charAt(0) === '/' && val.indexOf('..') === -1;
    localDirSubmitBtn.disabled = !isValid;
  }

  function renderLocalDiskCards(disks) {
    if (!localDiskCards || !localDiskPicker) return;
    localDiskCards.innerHTML = '';
    if (!disks || !disks.length) {
      var empty = document.createElement('p');
      empty.className = 'hint';
      empty.textContent = localDiskPicker.dataset.labelEmpty || '';
      localDiskCards.appendChild(empty);
      return;
    }
    var lblRoot = localDiskPicker.dataset.labelRoot || 'system disk';
    var lblOf = localDiskPicker.dataset.labelOf || 'of';
    disks.forEach(function (d, idx) {
      var card = document.createElement('label');
      card.className = 'local-disk-card' + (idx === 0 ? ' is-selected' : '');
      var suggest = d.mount_point === '/' ? '/srv/iso' : (d.mount_point.replace(/\/+$/, '') + '/iso');

      var radio = document.createElement('input');
      radio.type = 'radio';
      radio.name = 'local_disk_choice';
      radio.value = d.mount_point;
      radio.checked = idx === 0;

      var main = document.createElement('div');
      var top = document.createElement('div');
      top.className = 'local-disk-card-top';
      var mp = document.createElement('span');
      mp.className = 'local-disk-mount';
      mp.textContent = d.mount_point;
      top.appendChild(mp);
      if (d.fs_type) {
        var fs = document.createElement('span');
        fs.className = 'local-disk-fs';
        fs.textContent = d.fs_type;
        top.appendChild(fs);
      }
      if (d.is_root) {
        var rootTag = document.createElement('span');
        rootTag.className = 'muted';
        rootTag.textContent = lblRoot;
        top.appendChild(rootTag);
      }
      main.appendChild(top);
      if (d.device) {
        var sub = document.createElement('div');
        sub.className = 'local-disk-sub mono';
        sub.textContent = d.device;
        main.appendChild(sub);
      }

      var freeEl = document.createElement('div');
      freeEl.className = 'local-disk-free';
      freeEl.innerHTML = formatDiskBytes(d.free_bytes) + '<br><span class="muted">' + lblOf + ' ' + formatDiskBytes(d.total_bytes) + '</span>';

      var bar = document.createElement('div');
      bar.className = 'local-disk-mini-bar';
      var fill = document.createElement('div');
      fill.className = 'local-disk-mini-fill';
      fill.style.width = Math.max(0, Math.min(100, d.used_percent || 0)) + '%';
      bar.appendChild(fill);

      card.appendChild(radio);
      card.appendChild(main);
      card.appendChild(freeEl);
      card.appendChild(bar);
      card.addEventListener('click', function () {
        localDiskCards.querySelectorAll('.local-disk-card').forEach(function (c) { c.classList.remove('is-selected'); });
        card.classList.add('is-selected');
        radio.checked = true;
        if (localDirPathInput) {
          localDirPathInput.value = suggest;
          updateLocalDirSubmit();
        }
      });
      localDiskCards.appendChild(card);
      if (idx === 0 && localDirPathInput && !localDirPathInput.value) {
        localDirPathInput.value = suggest;
        updateLocalDirSubmit();
      }
    });
  }

  if (localDirForm && localDirPathInput) {
    localDirPathInput.addEventListener('input', updateLocalDirSubmit);
    localDirForm.addEventListener('submit', function (event) {
      updateLocalDirSubmit();
      if (localDirSubmitBtn && localDirSubmitBtn.disabled) {
        event.preventDefault();
      }
    });
  }

  function updateSmbSubmit() {
    if (!smbSubmitBtn || !smbPathInput || !smbUserInput || !smbPwInput) return;
    var pathVal = (smbPathInput.value || '').trim();
    var userVal = (smbUserInput.value || '').trim();
    var pwVal = smbPwInput.value || '';
    var isValid = pathVal.length > 0 && userVal.length > 0 && pwVal.length > 0;
    if (smbPathInput.validity && !smbPathInput.validity.valid) isValid = false;
    if (smbUserInput.validity && !smbUserInput.validity.valid) isValid = false;
    if (smbPwInput.validity && !smbPwInput.validity.valid) isValid = false;
    smbSubmitBtn.disabled = !isValid;
  }

  function updateSmbRetrySubmit() {
    if (!retrySubmitBtn || !retryUserInput || !retryPwInput) return;
    var userVal = (retryUserInput.value || '').trim();
    var pwVal = retryPwInput.value || '';
    var isValid = userVal.length > 0 && pwVal.length > 0;
    if (retryUserInput.validity && !retryUserInput.validity.valid) isValid = false;
    if (retryPwInput.validity && !retryPwInput.validity.valid) isValid = false;
    retrySubmitBtn.disabled = !isValid;
  }

  function updateFileServerSave() {
    if (!fsForm || !fsSave) return;
    var smbInit = smbCheck ? smbCheck.defaultChecked : false;
    var sftpInit = sftpCheck ? sftpCheck.defaultChecked : false;
    var portInit = sftpPortInput ? Number(sftpPortInput.defaultValue) : 2022;

    var smbCur = smbCheck ? smbCheck.checked : false;
    var sftpCur = sftpCheck ? sftpCheck.checked : false;
    var portCur = sftpPortInput ? sftpPortInput.valueAsNumber : NaN;

    var isDirty = (smbCur !== smbInit) || (sftpCur !== sftpInit) || (portCur !== portInit);
    var isValid = !isNaN(portCur) && portCur >= 1024 && portCur <= 65535;

    fsSave.disabled = !isDirty || !isValid;

    if (smbCard) smbCard.classList.toggle('is-on', smbCur);
    if (sftpCard) sftpCard.classList.toggle('is-on', sftpCur);
    var isEn = document.documentElement && document.documentElement.lang === 'en';
    if (smbChip) {
      smbChip.className = 'proto-status ' + (smbCur ? 'is-on' : 'is-off');
      smbChip.innerHTML = '<span class="dot ' + (smbCur ? 'dot-ok' : 'dot-off') + '"></span>' + (smbCur ? (isEn ? 'Active' : 'Активен') : (isEn ? 'Disabled' : 'Выключен'));
    }
    if (sftpChip) {
      sftpChip.className = 'proto-status ' + (sftpCur ? 'is-on' : 'is-off');
      sftpChip.innerHTML = '<span class="dot ' + (sftpCur ? 'dot-ok' : 'dot-off') + '"></span>' + (sftpCur ? (isEn ? 'Active' : 'Активен') : (isEn ? 'Disabled' : 'Выключен'));
    }
    if (sftpAddr && isValid && sftpAddr.dataset && sftpAddr.dataset.baseHost) {
      sftpAddr.textContent = 'sftp://' + sftpAddr.dataset.baseHost + ':' + portCur + '/';
    }
  }

  if (fsForm) {
    fsForm.addEventListener('input', updateFileServerSave);
    fsForm.addEventListener('change', updateFileServerSave);
    fsForm.addEventListener('submit', function (event) {
      updateFileServerSave();
      if (fsSave && fsSave.disabled) {
        event.preventDefault();
      }
    });
    updateFileServerSave();
  }

  function updateRenameSave() {
    if (!renameNameInput || !renameSave) {
      return;
    }
    var current = renameNameInput.value.trim();
    var initial = (renameNameInput.defaultValue || '').trim();
    renameSave.disabled = !current || current === initial || !renameNameInput.validity.valid;
  }

  if (renameForm) {
    renameForm.addEventListener('input', updateRenameSave);
    renameForm.addEventListener('change', updateRenameSave);
    renameForm.addEventListener('submit', function (event) {
      updateRenameSave();
      if (renameSave.disabled) {
        event.preventDefault();
      }
    });
  }

  function updateRecoverySave() {
    if (!recoveryForm || !recoverySave) {
      return;
    }
    var enabled = recoveryForm.elements.enabled;
    var interval = recoveryForm.elements.interval_minutes;
    var rescanEnabled = recoveryForm.elements.rescan_enabled;
    var rescanInterval = recoveryForm.elements.rescan_interval_minutes;
    var hashEnabled = recoveryForm.elements.hash_index_enabled;
    var hashRate = recoveryForm.elements.hash_index_rate_mbps;

    var recDot = document.getElementById('storage-recovery-dot');
    if (recDot && enabled) {
      recDot.className = 'dot ' + (enabled.checked ? 'dot-ok' : 'dot-off');
    }
    var scanDot = document.getElementById('storage-rescan-dot');
    if (scanDot && rescanEnabled) {
      scanDot.className = 'dot ' + (rescanEnabled.checked ? 'dot-ok' : 'dot-off');
    }
    var hashDot = document.getElementById('storage-hash-dot');
    if (hashDot && hashEnabled) {
      hashDot.className = 'dot ' + (hashEnabled.checked ? 'dot-ok' : 'dot-off');
    }

    var changed = (enabled && enabled.checked !== enabled.defaultChecked) ||
      (interval && interval.valueAsNumber !== Number(interval.defaultValue)) ||
      (rescanEnabled && rescanEnabled.checked !== rescanEnabled.defaultChecked) ||
      (rescanInterval && rescanInterval.valueAsNumber !== Number(rescanInterval.defaultValue)) ||
      (hashEnabled && hashEnabled.checked !== hashEnabled.defaultChecked) ||
      (hashRate && hashRate.valueAsNumber !== Number(hashRate.defaultValue));

    var valid = (!interval || interval.validity.valid) &&
      (!rescanInterval || rescanInterval.validity.valid) &&
      (!hashRate || hashRate.validity.valid);

    recoverySave.disabled = !changed || !valid;
  }

  if (recoveryForm) {
    recoveryForm.addEventListener('input', updateRecoverySave);
    recoveryForm.addEventListener('change', updateRecoverySave);
    recoveryForm.addEventListener('submit', function (event) {
      updateRecoverySave();
      if (recoverySave.disabled) {
        event.preventDefault();
      }
    });
    updateRecoverySave();
  }

  if (nfsForm) {
    nfsForm.addEventListener('input', updateNfsSubmit);
    nfsForm.addEventListener('change', updateNfsSubmit);
    nfsForm.addEventListener('submit', function (event) {
      updateNfsSubmit();
      if (nfsSubmitBtn && nfsSubmitBtn.disabled) {
        event.preventDefault();
      }
    });
    updateNfsSubmit();
  }

  if (smbForm) {
    smbForm.addEventListener('input', updateSmbSubmit);
    smbForm.addEventListener('change', updateSmbSubmit);
    smbForm.addEventListener('submit', function (event) {
      updateSmbSubmit();
      if (smbSubmitBtn && smbSubmitBtn.disabled) {
        event.preventDefault();
      }
    });
    updateSmbSubmit();
  }

  if (retryForm) {
    retryForm.addEventListener('input', updateSmbRetrySubmit);
    retryForm.addEventListener('change', updateSmbRetrySubmit);
    retryForm.addEventListener('submit', function (event) {
      updateSmbRetrySubmit();
      if (retrySubmitBtn && retrySubmitBtn.disabled) {
        event.preventDefault();
      }
    });
    updateSmbRetrySubmit();
  }

  function hideClosestPopover(element) {
    if (!element) return;
    var popover = element.closest('[popover]');
    if (popover && typeof popover.hidePopover === 'function') {
      popover.hidePopover();
    }
  }

  function copyText(btn, text) {
    var origText = btn.textContent;
    var copiedText = (document.documentElement && document.documentElement.lang === 'en') ? 'Copied' : 'Скопировано';
    function showSuccess() {
      btn.textContent = copiedText;
      setTimeout(function () {
        btn.textContent = origText;
      }, 1200);
    }
    if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
      navigator.clipboard.writeText(text).then(showSuccess, function () {
        fallbackCopy(text, showSuccess);
      });
    } else {
      fallbackCopy(text, showSuccess);
    }
  }

  function fallbackCopy(text, cb) {
    try {
      var tmp = document.createElement('textarea');
      tmp.value = text;
      tmp.setAttribute('readonly', '');
      tmp.style.position = 'fixed';
      tmp.style.left = '-9999px';
      document.body.appendChild(tmp);
      tmp.select();
      if (document.execCommand('copy')) {
        cb();
      }
      document.body.removeChild(tmp);
    } catch (_) {
      // ignore copy failures
    }
  }

  var activeArtifactFilter = 'all';

  function formatArtifactBytes(bytes) {
    var isEn = document.documentElement && document.documentElement.lang === 'en';
    var units = isEn ? ['B', 'KB', 'MB', 'GB', 'TB'] : ['Б', 'КБ', 'МБ', 'ГБ', 'ТБ'];
    if (!bytes || bytes <= 0) return '0 ' + units[0];
    var v = bytes;
    var i = 0;
    while (v >= 1024 && i < units.length - 1) {
      v = v / 1024;
      i++;
    }
    var num = i === 0 ? String(Math.round(v)) : v.toFixed(1);
    if (!isEn) num = num.replace('.', ',');
    return num + ' ' + units[i];
  }

  function applyArtifactFilter(cat) {
    var filterBar = document.getElementById('artifacts-filters');
    var tbody = document.getElementById('artifacts-tbody');
    var summary = document.getElementById('artifacts-summary');
    if (!filterBar || !tbody) return;
    var targetCat = cat || 'all';
    if (targetCat !== 'all' && !filterBar.querySelector('[data-artifact-filter="' + targetCat + '"]')) {
      targetCat = 'all';
    }
    activeArtifactFilter = targetCat;
    filterBar.querySelectorAll('[data-artifact-filter]').forEach(function (btn) {
      var isActive = btn.getAttribute('data-artifact-filter') === targetCat;
      btn.classList.toggle('active', isActive);
      btn.setAttribute('aria-pressed', isActive ? 'true' : 'false');
    });
    var shown = 0;
    var sumBytes = 0;
    tbody.querySelectorAll('tr').forEach(function (row) {
      var match = targetCat === 'all' ||
        (targetCat === 'orphan' ? row.getAttribute('data-artifact-orphan') === '1' : row.getAttribute('data-artifact-cat') === targetCat);
      row.hidden = !match;
      if (match) {
        shown++;
        sumBytes += Number(row.getAttribute('data-artifact-bytes') || 0);
      }
    });
    if (summary) {
      if (targetCat === 'all') {
        var tc = summary.getAttribute('data-total-count');
        var ts = summary.getAttribute('data-total-size');
        if (tc && ts) summary.textContent = tc + ' · ' + ts;
      } else {
        summary.textContent = shown + ' · ' + formatArtifactBytes(sumBytes);
      }
    }
  }

  document.addEventListener('click', function (event) {
    var artFilterBtn = event.target.closest('[data-artifact-filter]');
    if (artFilterBtn) {
      event.preventDefault();
      applyArtifactFilter(artFilterBtn.getAttribute('data-artifact-filter'));
      return;
    }

    var copyBtn = event.target.closest('[data-copy], [data-copy-target]');
    if (copyBtn) {
      event.preventDefault();
      var text = copyBtn.getAttribute('data-copy');
      if (!text && copyBtn.getAttribute('data-copy-target')) {
        var targetEl = document.querySelector(copyBtn.getAttribute('data-copy-target'));
        if (targetEl) text = targetEl.textContent.trim();
      }
      if (text) {
        copyText(copyBtn, text);
      }
      return;
    }

    var fsOpenBtn = event.target.closest('[data-file-server-open]');
    if (fsOpenBtn && fsDialog && typeof fsDialog.showModal === 'function') {
      event.preventDefault();
      hideClosestPopover(fsOpenBtn);
      if (fsForm) {
        fsForm.reset();
        updateFileServerSave();
      }
      fsDialog.showModal();
      return;
    }

    var recoveryBtn = event.target.closest('[data-storage-recovery-open]');
    if (recoveryBtn && recoveryDialog && typeof recoveryDialog.showModal === 'function') {
      event.preventDefault();
      if (recoveryForm) {
        recoveryForm.reset();
        updateRecoverySave();
      }
      recoveryDialog.showModal();
      window.OMB?.pollOperations?.();
      return;
    }

    var localDirAddBtn = event.target.closest('[data-local-dir-add]');
    if (localDirAddBtn && localDirDialog && typeof localDirDialog.showModal === 'function') {
      event.preventDefault();
      hideClosestPopover(localDirAddBtn);
      if (localDirForm) {
        localDirForm.reset();
      }
      if (localDirPathInput) {
        localDirPathInput.value = '';
      }
      updateLocalDirSubmit();
      if (localDiskCards && localDiskPicker) {
        localDiskCards.innerHTML = '<p class="hint">' + (localDiskPicker.dataset.labelLoading || '') + '</p>';
      }
      localDirDialog.showModal();
      fetch('/api/storages/local-disks', { credentials: 'same-origin' })
        .then(function (r) { return r.ok ? r.json() : { disks: [] }; })
        .then(function (data) { renderLocalDiskCards(data && data.disks ? data.disks : []); })
        .catch(function () { renderLocalDiskCards([]); });
      return;
    }

    var addBtn = event.target.closest('[data-smb-add]');
    if (addBtn && smbDialog && typeof smbDialog.showModal === 'function') {
      event.preventDefault();
      hideClosestPopover(addBtn);
      if (smbForm) {
        smbForm.reset();
      }
      updateSmbSubmit();
      smbDialog.showModal();
      if (smbPathInput) {
        smbPathInput.focus();
      }
      return;
    }

    var nfsAddBtn = event.target.closest('[data-nfs-add]');
    if (nfsAddBtn && nfsDialog && typeof nfsDialog.showModal === 'function') {
      event.preventDefault();
      hideClosestPopover(nfsAddBtn);
      if (nfsForm) {
        nfsForm.reset();
      }
      updateNfsSubmit();
      nfsDialog.showModal();
      if (nfsServerInput) {
        nfsServerInput.focus();
      }
      return;
    }

    var retryBtn = event.target.closest('[data-smb-retry-id]');
    if (retryBtn && retryDialog && typeof retryDialog.showModal === 'function') {
      event.preventDefault();
      hideClosestPopover(retryBtn);
      var id = retryBtn.getAttribute('data-smb-retry-id') || '';
      var name = retryBtn.getAttribute('data-smb-retry-name') || '';
      var path = retryBtn.getAttribute('data-smb-retry-path') || '';
      var currentUser = retryBtn.getAttribute('data-smb-retry-user') || '';
      var currentDomain = retryBtn.getAttribute('data-smb-retry-domain') || '';

      if (retryForm) {
        retryForm.reset();
        retryForm.action = '/images/smb/' + encodeURIComponent(id) + '/retry';
      }
      var nameEl = document.getElementById('smb-retry-name');
      if (nameEl) {
        nameEl.textContent = name;
      }
      var pathEl = document.getElementById('smb-retry-path');
      if (pathEl) {
        pathEl.textContent = path;
      }
      var curBox = document.getElementById('smb-retry-current');
      var curVal = document.getElementById('smb-retry-current-val');
      if (curBox && curVal) {
        if (currentUser) {
          curVal.textContent = currentDomain ? (currentDomain + '\\' + currentUser) : currentUser;
          curBox.hidden = false;
        } else {
          curVal.textContent = '';
          curBox.hidden = true;
        }
      }
      var retryDomainInput = retryDialog.querySelector('input[name="domain"]');
      if (retryUserInput) {
        retryUserInput.value = currentUser;
      }
      if (retryDomainInput) {
        retryDomainInput.value = currentDomain;
      }
      updateSmbRetrySubmit();
      retryDialog.showModal();
      if (currentUser && retryPwInput) {
        retryPwInput.focus();
      } else if (retryUserInput) {
        retryUserInput.focus();
      }
      return;
    }

    var nfsRetryBtn = event.target.closest('[data-nfs-retry-id]');
    if (nfsRetryBtn && nfsRetryDialog && typeof nfsRetryDialog.showModal === 'function') {
      event.preventDefault();
      hideClosestPopover(nfsRetryBtn);
      var nfsRetryID = nfsRetryBtn.getAttribute('data-nfs-retry-id') || '';
      var nfsRetryName = nfsRetryBtn.getAttribute('data-nfs-retry-name') || '';
      var nfsRetryVersion = nfsRetryBtn.getAttribute('data-nfs-retry-version') || '4.1';
      var nfsRetryLocation = nfsRetryBtn.getAttribute('data-nfs-retry-location') || '';

      var nfsRetryForm = nfsRetryDialog.querySelector('form');
      if (nfsRetryForm) {
        nfsRetryForm.reset();
        nfsRetryForm.action = '/images/nfs/' + encodeURIComponent(nfsRetryID) + '/retry';
      }
      var nfsNameEl = document.getElementById('nfs-retry-name');
      if (nfsNameEl) {
        nfsNameEl.textContent = nfsRetryName;
      }
      var nfsPathEl = document.getElementById('nfs-retry-path');
      if (nfsPathEl) {
        nfsPathEl.textContent = nfsRetryLocation;
      }
      var nfsVersionEl = document.getElementById('nfs-retry-version');
      if (nfsVersionEl) {
        nfsVersionEl.value = nfsRetryVersion;
      }
      nfsRetryDialog.showModal();
      if (nfsVersionEl) {
        nfsVersionEl.focus();
      }
      return;
    }

    var renameBtn = event.target.closest('[data-storage-rename-id]');
    if (renameBtn && renameDialog && typeof renameDialog.showModal === 'function') {
      event.preventDefault();
      hideClosestPopover(renameBtn);
      var renameId = renameBtn.getAttribute('data-storage-rename-id') || '';
      var renameName = renameBtn.getAttribute('data-storage-rename-name') || '';
      var renamePath = renameBtn.getAttribute('data-storage-rename-path') || '';

      var renameForm = renameDialog.querySelector('form');
      if (renameForm) {
        renameForm.reset();
        renameForm.action = '/images/storages/' + encodeURIComponent(renameId) + '/rename';
      }
      var renameIdInput = document.getElementById('storage-rename-id');
      if (renameIdInput) {
        renameIdInput.value = renameId;
      }
      var renameNameInput = document.getElementById('storage-rename-name');
      if (renameNameInput) {
        renameNameInput.value = renameName;
        renameNameInput.defaultValue = renameName;
      }
      var renamePathEl = document.getElementById('storage-rename-path');
      if (renamePathEl) {
        renamePathEl.textContent = renamePath;
      }
      updateRenameSave();
      renameDialog.showModal();
      if (renameNameInput) {
        renameNameInput.focus();
        renameNameInput.select();
      }
      return;
    }

    var deleteBtn = event.target.closest('[data-storage-delete-id], [data-smb-delete-id]');
    if (deleteBtn && deleteDialog && typeof deleteDialog.showModal === 'function') {
      event.preventDefault();
      hideClosestPopover(deleteBtn);
      var deleteId = deleteBtn.getAttribute('data-storage-delete-id') || deleteBtn.getAttribute('data-smb-delete-id') || '';
      var deleteName = deleteBtn.getAttribute('data-storage-delete-name') || deleteBtn.getAttribute('data-smb-delete-name') || '';
      var deletePath = deleteBtn.getAttribute('data-storage-delete-path') || deleteBtn.getAttribute('data-smb-delete-path') || '';
      var deleteKind = deleteBtn.getAttribute('data-storage-delete-kind') || (deleteBtn.hasAttribute('data-nfs-retry-id') ? 'nfs' : 'smb');

      var deleteForm = deleteDialog.querySelector('form');
      if (deleteForm) {
        deleteForm.reset();
        var prefix = deleteKind === 'nfs' ? '/images/nfs/' : (deleteKind === 'local_dir' ? '/images/local-dir/' : '/images/smb/');
        deleteForm.action = prefix + encodeURIComponent(deleteId) + '/remove';
      }
      var deleteNameEl = document.getElementById('storage-delete-name') || document.getElementById('smb-delete-name');
      if (deleteNameEl) {
        deleteNameEl.textContent = deleteName;
      }
      var deletePathEl = document.getElementById('storage-delete-path') || document.getElementById('smb-delete-path');
      if (deletePathEl) {
        deletePathEl.textContent = deletePath;
      }
      if (window.OMBAdminConfirm && typeof window.OMBAdminConfirm.setExpected === 'function') {
        window.OMBAdminConfirm.setExpected(deleteDialog, deleteName);
      }
      deleteDialog.showModal();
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

  var hashLiveEl = document.getElementById('storage-hash-index-live');

  function formatHashSpeed(bps) {
    if (!bps || bps <= 0) return '';
    var mb = bps / (1024 * 1024);
    var unit = (document.documentElement && document.documentElement.lang === 'en') ? 'MB/s' : 'МБ/с';
    return (mb >= 10 ? Math.round(mb) : mb.toFixed(1)) + ' ' + unit;
  }

  function renderHashLive(st) {
    if (!hashLiveEl || !st) return;
    hashLiveEl.hidden = false;
    hashLiveEl.textContent = '';

    var dot = document.createElement('span');
    var left = document.createElement('span');
    var right = document.createElement('span');
    right.className = 'mono muted';

    var lblRunning = hashLiveEl.getAttribute('data-label-running') || 'Проиндексировано';
    var lblOf = hashLiveEl.getAttribute('data-label-of') || 'из';
    var lblDone = hashLiveEl.getAttribute('data-label-done') || 'Все образы проиндексированы';
    var lblEmpty = hashLiveEl.getAttribute('data-label-empty') || 'Образы для индексации не найдены';
    var lblPaused = hashLiveEl.getAttribute('data-label-paused') || 'Приостановлено на время загрузки или сканирования';
    var lblDisabled = hashLiveEl.getAttribute('data-label-disabled') || 'Индексация выключена';
    var lblLeft = hashLiveEl.getAttribute('data-label-left') || 'осталось';

    if (!st.enabled || st.state === 'disabled') {
      dot.className = 'dot dot-off';
      left.appendChild(dot);
      left.appendChild(document.createTextNode(' ' + lblDisabled + ' (' + (st.indexed_count || 0) + ' ' + lblOf + ' ' + (st.total_count || 0) + ')'));
    } else if (st.state === 'running' && st.current) {
      dot.className = 'dot dot-pulse';
      left.appendChild(dot);
      left.appendChild(document.createTextNode(' ' + lblRunning + ' ' + (st.indexed_count || 0) + ' ' + lblOf + ' ' + (st.total_count || 0) + ' · '));
      var fileSpan = document.createElement('span');
      fileSpan.className = 'mono';
      fileSpan.textContent = st.current.path || '';
      left.appendChild(fileSpan);
      left.appendChild(document.createTextNode(' (' + (st.current.percent || 0) + '%)'));
      right.textContent = formatHashSpeed(st.current.speed_bps);
    } else if (st.state === 'paused' && st.pending_count > 0) {
      dot.className = 'dot dot-accent';
      left.appendChild(dot);
      left.appendChild(document.createTextNode(' ' + lblPaused + ' (' + lblLeft + ' ' + st.pending_count + ')'));
    } else if ((st.total_count || 0) === 0) {
      dot.className = 'dot dot-off';
      left.appendChild(dot);
      left.appendChild(document.createTextNode(' ' + lblEmpty));
    } else {
      dot.className = 'dot dot-ok';
      left.appendChild(dot);
      left.appendChild(document.createTextNode(' ' + lblDone + ' (' + (st.indexed_count || 0) + ')'));
    }

    hashLiveEl.appendChild(left);
    if (right.textContent) {
      hashLiveEl.appendChild(right);
    }
  }

  document.addEventListener('omb:operations', function (event) {
    if (recoveryDialog && recoveryDialog.open) renderHashLive(event.detail.hash_index);
  });

  document.addEventListener('omb:bulk-sync', function () {
    if (activeArtifactFilter !== 'all') {
      applyArtifactFilter(activeArtifactFilter);
    }
  });

  // Data relocation dialog and post-relocation cleanup
  var relocateDialog = document.getElementById('relocate-data-dialog');
  var relocateFormView = document.getElementById('relocate-form-view');
  var relocateWaitView = document.getElementById('relocate-wait-view');
  var relocateForm = document.getElementById('relocate-data-form');
  var relocateDiskCards = document.getElementById('relocate-disk-cards');
  var relocateTargetInput = document.getElementById('relocate-target-dir');
  var relocateAck = document.getElementById('relocate-confirm-ack');
  var relocateSecret = document.getElementById('relocate-confirm-secret');
  var relocateSubmit = document.getElementById('relocate-submit-btn');
  var relocateFormErr = document.getElementById('relocate-form-error');
  var relocateWaitText = document.getElementById('relocate-wait-text');
  var relocateWaitErr = document.getElementById('relocate-wait-error');
  var relocateWaitClose = document.getElementById('relocate-wait-close');
  var relocateCleanupDialog = document.getElementById('relocate-cleanup-dialog');
  var relocatePollTimer = null;

  function formatRelocateBytes(n) {
    if (!n || n <= 0) return '0 B';
    var units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
    var v = n;
    var i = 0;
    while (v >= 1024 && i < units.length - 1) {
      v /= 1024;
      i++;
    }
    return (i === 0 ? String(Math.round(v)) : v.toFixed(1)) + ' ' + units[i];
  }

  function syncRelocateSubmit() {
    if (!relocateSubmit) return;
    var hasTarget = relocateTargetInput && relocateTargetInput.value.trim().length > 0;
    var hasAck = !relocateAck || relocateAck.checked;
    var hasSecret = !relocateSecret || relocateSecret.value.trim().length > 0;
    relocateSubmit.disabled = !(hasTarget && hasAck && hasSecret);
  }

  function renderRelocateDisks(info) {
    if (!relocateDiskCards || !relocateDialog) return;
    relocateDiskCards.textContent = '';
    var list = (info && info.candidates) || [];
    if (!list.length) {
      var p = document.createElement('p');
      p.className = 'hint';
      p.textContent = relocateDialog.getAttribute('data-label-empty') || '';
      relocateDiskCards.appendChild(p);
      return;
    }
    var lblFree = relocateDialog.getAttribute('data-label-free') || 'свободно';
    var lblOf = relocateDialog.getAttribute('data-label-of') || 'из';
    var lblLow = relocateDialog.getAttribute('data-label-low-space') || 'недостаточно места';
    var firstPick = null;
    list.forEach(function (d) {
      var btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'local-disk-card' + (d.enough_space ? '' : ' is-disabled');
      btn.disabled = !d.enough_space;
      var top = document.createElement('div');
      top.className = 'local-disk-card-top';
      var mp = document.createElement('span');
      mp.className = 'mono';
      mp.textContent = d.mount_point;
      var fs = document.createElement('span');
      fs.className = 'chip' + (d.enough_space ? ' chip-ok' : '');
      fs.textContent = d.fs_type || '';
      top.appendChild(mp);
      top.appendChild(fs);
      var sub = document.createElement('div');
      sub.className = 'local-disk-card-sub mono';
      sub.textContent = d.enough_space
        ? (lblFree + ' ' + formatRelocateBytes(d.free_bytes) + ' ' + lblOf + ' ' + formatRelocateBytes(d.total_bytes))
        : (lblFree + ' ' + formatRelocateBytes(d.free_bytes) + ' — ' + lblLow);
      btn.appendChild(top);
      btn.appendChild(sub);
      if (d.enough_space) {
        btn.addEventListener('click', function () {
          relocateDiskCards.querySelectorAll('.local-disk-card').forEach(function (c) { c.classList.remove('is-selected'); });
          btn.classList.add('is-selected');
          if (relocateTargetInput) relocateTargetInput.value = d.suggested_path || (d.mount_point + '/omb');
          syncRelocateSubmit();
        });
        if (!firstPick) firstPick = btn;
      }
      relocateDiskCards.appendChild(btn);
    });
    if (firstPick && relocateTargetInput && !relocateTargetInput.value.trim()) {
      firstPick.click();
    }
  }

  function pollRelocateCompletion(targetDir) {
    if (relocatePollTimer) clearTimeout(relocatePollTimer);
    relocatePollTimer = setTimeout(function () {
      fetch('/api/storages/relocate-info', { headers: { 'Accept': 'application/json' } })
        .then(function (r) {
          if (!r.ok) throw new Error('restarting');
          return r.json();
        })
        .then(function (info) {
          if (info && info.running) {
            pollRelocateCompletion(targetDir);
            return;
          }
          if (info && info.status && info.status.state === 'error') {
            if (relocateWaitErr) {
              relocateWaitErr.textContent = (relocateDialog.getAttribute('data-label-error') || 'Error') + ': ' + (info.status.error || '');
              relocateWaitErr.hidden = false;
            }
            if (relocateWaitClose) relocateWaitClose.hidden = false;
            return;
          }
          if (relocateWaitText && relocateDialog) {
            relocateWaitText.textContent = relocateDialog.getAttribute('data-label-done') || 'Done';
          }
          window.location.reload();
        })
        .catch(function () {
          if (relocateWaitText && relocateDialog) {
            relocateWaitText.textContent = relocateDialog.getAttribute('data-label-waiting') || 'Waiting…';
          }
          pollRelocateCompletion(targetDir);
        });
    }, 3000);
  }

  document.addEventListener('click', function (e) {
    var openRel = e.target.closest('[data-relocate-open]');
    if (openRel && relocateDialog) {
      if (relocateForm) relocateForm.reset();
      if (relocateFormErr) { relocateFormErr.hidden = true; relocateFormErr.textContent = ''; }
      if (relocateWaitErr) { relocateWaitErr.hidden = true; relocateWaitErr.textContent = ''; }
      if (relocateWaitClose) relocateWaitClose.hidden = true;
      if (relocateFormView) relocateFormView.hidden = false;
      if (relocateWaitView) relocateWaitView.hidden = true;
      if (relocateDiskCards) {
        relocateDiskCards.textContent = '';
        var ld = document.createElement('p');
        ld.className = 'hint';
        ld.textContent = relocateDialog.getAttribute('data-label-loading') || '';
        relocateDiskCards.appendChild(ld);
      }
      syncRelocateSubmit();
      relocateDialog.showModal();
      fetch('/api/storages/relocate-info', { headers: { 'Accept': 'application/json' } })
        .then(function (r) { return r.ok ? r.json() : null; })
        .then(function (info) { if (info) renderRelocateDisks(info); })
        .catch(function () {});
      return;
    }
    var openClean = e.target.closest('[data-relocate-cleanup-open]');
    if (openClean && relocateCleanupDialog) {
      var cf = relocateCleanupDialog.querySelector('form');
      if (cf) cf.reset();
      relocateCleanupDialog.showModal();
      document.dispatchEvent(new CustomEvent('omb:password-sync'));
    }
  });

  if (relocateTargetInput) relocateTargetInput.addEventListener('input', syncRelocateSubmit);
  if (relocateAck) relocateAck.addEventListener('change', syncRelocateSubmit);
  if (relocateSecret) relocateSecret.addEventListener('input', syncRelocateSubmit);

  if (relocateForm) {
    relocateForm.addEventListener('submit', function (e) {
      e.preventDefault();
      if (relocateFormErr) { relocateFormErr.hidden = true; relocateFormErr.textContent = ''; }
      if (relocateSubmit) relocateSubmit.disabled = true;
      var body = new URLSearchParams(new FormData(relocateForm));
      var targetDir = relocateTargetInput ? relocateTargetInput.value.trim() : '';
      fetch(relocateForm.action, {
        method: 'POST',
        headers: { 'Accept': 'application/json', 'Content-Type': 'application/x-www-form-urlencoded;charset=UTF-8' },
        body: body.toString()
      }).then(function (resp) {
        return resp.json().catch(function () { return {}; }).then(function (data) {
          return { ok: resp.ok, status: resp.status, data: data };
        });
      }).then(function (res) {
        if (!res.ok || !res.data.ok) {
          if (relocateFormErr) {
            relocateFormErr.textContent = (res.data && res.data.detail) || 'Error';
            relocateFormErr.hidden = false;
          }
          if (res.status === 403 && relocateSecret) {
            relocateSecret.value = '';
            relocateSecret.focus();
          }
          syncRelocateSubmit();
          return;
        }
        if (relocateFormView) relocateFormView.hidden = true;
        if (relocateWaitView) relocateWaitView.hidden = false;
        pollRelocateCompletion(targetDir);
      }).catch(function () {
        if (relocateFormView) relocateFormView.hidden = true;
        if (relocateWaitView) relocateWaitView.hidden = false;
        pollRelocateCompletion(targetDir);
      });
    });
  }
})();
