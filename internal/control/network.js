(function() {
  var form = document.getElementById('network-edit-form');
  var card = document.getElementById('network-scenario-card');
  if (!form || !card) return;

  var selMode = form.querySelector('select[name="mode"]');
  var selDriver = form.querySelector('select[name="default_driver"]');
  var selClientAccess = form.querySelector('select[name="client_access"]');
  var inpServerIP = form.querySelector('input[name="server_ip"]');
  var inpInterface = form.querySelector('input[name="interface"]');
  var inpSubnet = form.querySelector('input[name="subnet"]');
  var subnetsRow = form.querySelector('[data-client-subnets-row]');
  var subnetsInput = subnetsRow ? subnetsRow.querySelector('textarea') : null;
  var anyWarn = form.querySelector('[data-client-any-warn]');
  var poolRow = form.querySelector('[data-pool-row]');
  var poolInputs = poolRow ? poolRow.querySelectorAll('input') : [];
  var routingBlock = form.querySelector('[data-dhcp-routing-block]');
  var inpGateway = form.querySelector('input[name="dhcp_gateway"]');
  var inpDNS = form.querySelector('input[name="dhcp_dns"]');
  var chkNAT = form.querySelector('input[name="nat_enabled"]');
  var natBox = form.querySelector('[data-nat-box]');
  var selNATIface = form.querySelector('select[name="nat_interface"]');
  var natGwBadge = form.querySelector('[data-nat-gw-badge]');
  var hasUplinks = selNATIface ? selNATIface.options.length > 0 : false;
  var saveBtn = form.querySelector('.form-actions button');

  var dynFile = document.getElementById('dyn-file');
  var dynDriver = document.getElementById('dyn-driver');
  var dynMode = document.getElementById('dyn-mode');
  var dynAccess = document.getElementById('dyn-access');
  var dynSMB = document.getElementById('dyn-smb');
  var dynGW = document.getElementById('dyn-gw');
  var dynDNS = document.getElementById('dyn-dns');
  var dynNAT = document.getElementById('dyn-nat');
  var dynAIServer = document.getElementById('dyn-ai-server');
  var dynAIClient = document.getElementById('dyn-ai-client');
  var dynAIReport = document.getElementById('dyn-ai-report');
  var aiPauseRow = form.querySelector('[data-after-install-pause-row]');
  var inpAIPause = form.querySelector('input[name="after_install_pause"]');
  var aiWindowRow = form.querySelector('[data-after-install-window-row]');
  var inpAIWindow = form.querySelector('input[name="after_install_local_boot_window"]');
  var chkAIClient = form.querySelector('input[name="after_install_client_uefi_first"]');
  var chkAIReport = form.querySelector('input[name="after_install_report_enabled"]');
  var attnGroup = document.getElementById('net-attention-group');
  var attnEnabled = document.getElementById('net-attention-enabled');
  var attnItems = document.getElementById('net-attention-items');
  var attnBattery = document.getElementById('net-attention-battery');
  var attnBatteryThreshold = document.getElementById('net-attention-battery-threshold');
  function syncAttentionState() {
    var reportOn = !chkAIReport || chkAIReport.checked;
    if (attnGroup) attnGroup.classList.toggle('is-disabled', !reportOn);
    if (attnItems) attnItems.classList.toggle('is-disabled', !reportOn || (attnEnabled && !attnEnabled.checked));
    if (attnBattery && attnBatteryThreshold) attnBatteryThreshold.disabled = !attnBattery.checked;
  }
  if (chkAIReport) chkAIReport.addEventListener('change', syncAttentionState);
  if (attnEnabled) attnEnabled.addEventListener('change', syncAttentionState);
  if (attnBattery) attnBattery.addEventListener('change', syncAttentionState);
  syncAttentionState();

  var initialValues = {};
  var fieldTab = {};
  var rawElements = form.querySelectorAll('input:not([type="hidden"]), select, textarea');
  var trackedElements = [];
  for (var i = 0; i < rawElements.length; i++) {
    var el = rawElements[i];
    if (!el.name || (el.form && el.form !== form)) continue;
    trackedElements.push(el);
    var pane = el.closest ? el.closest('[data-net-pane]') : null;
    if (pane && pane.dataset.netPane) {
      fieldTab[el.name] = pane.dataset.netPane;
    }
    if (el.type === 'checkbox') {
      initialValues[el.name] = el.checked;
    } else if (el.type === 'radio') {
      if (el.checked) initialValues[el.name] = el.value;
    } else {
      initialValues[el.name] = el.value;
    }
  }

  var tabButtons = document.querySelectorAll('[data-net-tab]');
  var tabPanes = form.querySelectorAll('[data-net-pane]');
  var dirtyStatus = document.getElementById('net-dirty-status');

  function activateTab(tabId, updateHash) {
    var found = false;
    for (var i = 0; i < tabButtons.length; i++) {
      if (tabButtons[i].dataset.netTab === tabId) {
        found = true;
        break;
      }
    }
    if (!found && tabButtons.length > 0) {
      tabId = tabButtons[0].dataset.netTab;
    }
    for (var j = 0; j < tabButtons.length; j++) {
      var btn = tabButtons[j];
      var active = btn.dataset.netTab === tabId;
      btn.classList.toggle('active', active);
      btn.setAttribute('aria-selected', active ? 'true' : 'false');
      btn.tabIndex = active ? 0 : -1;
    }
    for (var k = 0; k < tabPanes.length; k++) {
      var pane = tabPanes[k];
      pane.classList.toggle('hidden', pane.dataset.netPane !== tabId);
    }
    if (updateHash && window.history && typeof window.history.replaceState === 'function') {
      try {
        window.history.replaceState(null, '', '#tab-' + tabId);
      } catch (_) {}
    }
  }

  if (tabButtons.length > 0) {
    var initialTab = tabButtons[0].dataset.netTab;
    if (window.location && window.location.hash && window.location.hash.indexOf('#tab-') === 0) {
      initialTab = window.location.hash.slice(5);
    }
    activateTab(initialTab, false);

    for (var ti = 0; ti < tabButtons.length; ti++) {
      (function(idx) {
        var btn = tabButtons[idx];
        btn.addEventListener('click', function() {
          activateTab(btn.dataset.netTab, true);
        });
        btn.addEventListener('keydown', function(e) {
          var next = -1;
          if (e.key === 'ArrowRight') next = (idx + 1) % tabButtons.length;
          else if (e.key === 'ArrowLeft') next = (idx - 1 + tabButtons.length) % tabButtons.length;
          else if (e.key === 'Home') next = 0;
          else if (e.key === 'End') next = tabButtons.length - 1;
          if (next >= 0) {
            e.preventDefault();
            activateTab(tabButtons[next].dataset.netTab, true);
            tabButtons[next].focus();
          }
        });
      })(ti);
    }
  }

  function computeChanges() {
    var seen = {};
    var changedCount = 0;
    var dirtyTabs = {};
    for (var i = 0; i < trackedElements.length; i++) {
      var el = trackedElements[i];
      if (!el.name || seen[el.name]) continue;
      if (el.type === 'radio') {
        if (!el.checked) continue;
        seen[el.name] = true;
        if (el.value !== initialValues[el.name]) {
          changedCount++;
          if (fieldTab[el.name]) dirtyTabs[fieldTab[el.name]] = true;
        }
      } else if (el.type === 'checkbox') {
        seen[el.name] = true;
        if (el.checked !== initialValues[el.name]) {
          changedCount++;
          if (fieldTab[el.name]) dirtyTabs[fieldTab[el.name]] = true;
        }
      } else {
        seen[el.name] = true;
        if (el.value !== initialValues[el.name]) {
          changedCount++;
          if (fieldTab[el.name]) dirtyTabs[fieldTab[el.name]] = true;
        }
      }
    }
    return { count: changedCount, tabs: dirtyTabs };
  }

  function updateSaveButton() {
    var changes = computeChanges();
    var dirtyDots = document.querySelectorAll('[data-net-dirty]');
    for (var i = 0; i < dirtyDots.length; i++) {
      var dot = dirtyDots[i];
      dot.classList.toggle('hidden', !changes.tabs[dot.dataset.netDirty]);
    }
    if (dirtyStatus) {
      if (changes.count > 0) {
        dirtyStatus.className = 'net-dirty-pill';
        var dotEl = document.createElement('span');
        dotEl.className = 'dot dot-accent';
        dirtyStatus.replaceChildren(
          dotEl,
          document.createTextNode((dirtyStatus.dataset.txtChanged || '') + ' ' + changes.count)
        );
      } else {
        dirtyStatus.className = 'muted net-footer-note';
        dirtyStatus.textContent = dirtyStatus.dataset.txtDefault || '';
      }
    }
    if (!saveBtn) return;
    saveBtn.disabled = changes.count === 0;
  }

  function update() {
    var isFull = selMode.value === 'full';
    var isSnp = selDriver.value === 'snp';

    if (poolRow) {
      poolRow.classList.toggle('net-pool-disabled', !isFull);
      for (var i = 0; i < poolInputs.length; i++) {
        poolInputs[i].disabled = !isFull;
      }
    }

    var isNAT = isFull && hasUplinks && chkNAT && chkNAT.checked;
    if (routingBlock) {
      routingBlock.classList.toggle('net-pool-disabled', !isFull);
    }
    if (chkNAT) {
      chkNAT.disabled = !isFull || !hasUplinks;
    }
    if (inpDNS) {
      inpDNS.disabled = !isFull;
    }
    if (inpGateway) {
      if (isNAT && inpServerIP) {
        inpGateway.value = inpServerIP.value.trim();
      }
      inpGateway.disabled = !isFull || isNAT;
    }
    if (natGwBadge) {
      natGwBadge.classList.toggle('hidden', !isNAT);
    }
    if (natBox) {
      natBox.classList.toggle('hidden', !isNAT);
    }
    if (selNATIface) {
      selNATIface.disabled = !isNAT;
      selNATIface.required = isNAT;
    }
    if (dynGW) {
      var gwText = isFull && inpGateway ? inpGateway.value.trim() : '';
      dynGW.textContent = gwText || card.dataset.txtNone || '—';
    }
    if (dynDNS) {
      var dnsText = isFull && inpDNS ? inpDNS.value.trim() : '';
      dynDNS.textContent = dnsText || card.dataset.txtNone || '—';
    }
    if (dynNAT) {
      if (isNAT && selNATIface && selNATIface.value) {
        var pxeName = inpInterface ? inpInterface.value.trim() : '';
        var dot = document.createElement('span');
        dot.className = 'dot dot-accent';
        var label = document.createElement('span');
        label.className = 'mono';
        label.textContent = pxeName + ' → ' + selNATIface.value;
        dynNAT.replaceChildren(dot, label);
      } else {
        dynNAT.textContent = card.dataset.txtNatOff || 'Off';
      }
    }

    if (selClientAccess) {
      var accessMode = selClientAccess.value;
      var isSubnets = accessMode === 'subnets';
      var isAny = accessMode === 'any';
      if (subnetsRow) {
        subnetsRow.classList.toggle('hidden', !isSubnets);
      }
      if (subnetsInput) {
        subnetsInput.disabled = !isSubnets;
        subnetsInput.required = isSubnets;
      }
      if (anyWarn) {
        anyWarn.classList.toggle('hidden', !isAny);
      }
      if (dynAccess) {
        var subnetVal = inpSubnet ? inpSubnet.value.trim() : '';
        if (isAny) {
          dynAccess.textContent = card.dataset.txtAccessAny || 'any';
          dynAccess.className = 'net-access-warn';
        } else if (isSubnets) {
          var rawList = subnetsInput ? subnetsInput.value.split(/[\s,;]+/).filter(Boolean) : [];
          dynAccess.textContent = subnetVal + ' ' + (card.dataset.txtAccessPlus || '+') + ' ' + rawList.length;
          dynAccess.className = 'mono';
        } else {
          dynAccess.textContent = (card.dataset.txtAccessOnly ? card.dataset.txtAccessOnly + ' ' : '') + subnetVal;
          dynAccess.className = 'mono';
        }
      }
    }
    if (dynSMB && inpServerIP) {
      dynSMB.textContent = '\\\\' + inpServerIP.value.trim() + '\\ombwinpe';
    }

    dynFile.textContent = isSnp ? card.dataset.txtSnpFile : card.dataset.txtIpxeFile;
    dynDriver.textContent = isSnp ? card.dataset.txtSnpDriver : card.dataset.txtIpxeDriver;
    if (dynMode) {
      dynMode.textContent = isFull ? card.dataset.txtModeFull : card.dataset.txtModeProxy;
    }

    var checkedAIServer = form.querySelector('input[name="after_install_server_mode"]:checked');
    var aiMode = checkedAIServer ? checkedAIServer.value : 'pause';
    if (aiPauseRow) {
      aiPauseRow.classList.toggle('net-pool-disabled', aiMode !== 'pause');
    }
    if (aiWindowRow) {
      var menuOnly = aiMode === 'menu';
      aiWindowRow.classList.toggle('net-pool-disabled', menuOnly);
      if (inpAIWindow) {
        if (menuOnly && !inpAIWindow.validity.valid) {
          inpAIWindow.value = inpAIWindow.defaultValue;
        }
        inpAIWindow.readOnly = menuOnly;
      }
    }
    if (dynAIServer) {
      var serverLabel;
      if (aiMode === 'menu') {
        serverLabel = card.dataset.txtAiMenu;
      } else if (aiMode === 'disk') {
        serverLabel = card.dataset.txtAiDisk;
      } else {
        var sec = inpAIPause ? inpAIPause.value.trim() : '3';
        serverLabel = card.dataset.txtAiPause + ' (' + (sec || '3') + ' ' + card.dataset.txtSec + ')';
      }
      if (inpAIWindow) {
        var windowMinutes = inpAIWindow.value || inpAIWindow.defaultValue;
        serverLabel += ', ' + card.dataset.txtAiWindow + ' ' + windowMinutes + ' ' + card.dataset.txtMin;
      }
      dynAIServer.textContent = serverLabel;
    }
    if (dynAIClient && chkAIClient) {
      dynAIClient.textContent = chkAIClient.checked ? (card.dataset.txtOn || 'On') : (card.dataset.txtOff || 'Off');
    }
    if (dynAIReport && chkAIReport) {
      dynAIReport.textContent = chkAIReport.checked ? (card.dataset.txtOn || 'On') : (card.dataset.txtOff || 'Off');
    }

    updateSaveButton();
  }

  form.addEventListener('change', update);
  form.addEventListener('input', update);
  form.addEventListener('invalid', function (event) {
    var target = event.target;
    if (target && target.closest) {
      var pane = target.closest('[data-net-pane]');
      if (pane && pane.dataset.netPane && pane.classList.contains('hidden')) {
        activateTab(pane.dataset.netPane, true);
      }
    }
  }, true);
  form.addEventListener('submit', function (event) {
    updateSaveButton();
    if (saveBtn && saveBtn.disabled) {
      event.preventDefault();
    }
  });
  update();

  var attnForm = document.getElementById('machine-attention-policy-form');
  var attnSaveBtn = document.getElementById('machine-attention-policy-save');
  if (attnForm && attnSaveBtn && typeof FormData === 'function') {
    function snapAttnForm() {
      var fd = new FormData(attnForm);
      var pairs = [];
      fd.forEach(function (v, k) {
        if (k === 'csrf') return;
        pairs.push(k + '=' + String(v));
      });
      return pairs.join('\n');
    }
    var initAttnSnap = snapAttnForm();
    function syncAttnSave() {
      attnSaveBtn.disabled = snapAttnForm() === initAttnSnap;
    }
    syncAttnSave();
    document.addEventListener('input', function (ev) {
      if (ev.target && ev.target.form === attnForm) syncAttnSave();
    });
    document.addEventListener('change', function (ev) {
      if (ev.target && ev.target.form === attnForm) syncAttnSave();
    });
  }
})();
