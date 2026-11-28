(function() {
  var form = document.getElementById('network-edit-form');
  var card = document.getElementById('network-scenario-card');
  if (!form || !card) return;

  var selMode = form.querySelector('select[name="mode"]');
  var selDriver = form.querySelector('select[name="default_driver"]');
  var chkReuse = form.querySelector('input[name="reuse_firmware_network"]');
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
  var dynMenu = document.getElementById('dyn-menu');
  var dynAccess = document.getElementById('dyn-access');
  var dynSMB = document.getElementById('dyn-smb');
  var dynGW = document.getElementById('dyn-gw');
  var dynDNS = document.getElementById('dyn-dns');
  var dynNAT = document.getElementById('dyn-nat');
  var dynAIServer = document.getElementById('dyn-ai-server');
  var dynAIClient = document.getElementById('dyn-ai-client');
  var aiPauseRow = form.querySelector('[data-after-install-pause-row]');
  var inpAIPause = form.querySelector('input[name="after_install_pause"]');
  var chkAIClient = form.querySelector('input[name="after_install_client_uefi_first"]');
  var condMode = document.getElementById('dyn-cond-mode');
  var condDriver = document.getElementById('dyn-cond-driver');
  var dynSummary = document.getElementById('dyn-summary');

  var initialValues = {};
  var trackedElements = form.querySelectorAll('input:not([type="hidden"]), select, textarea');
  for (var i = 0; i < trackedElements.length; i++) {
    var el = trackedElements[i];
    if (!el.name) continue;
    if (el.type === 'checkbox') {
      initialValues[el.name] = el.checked;
    } else if (el.type === 'radio') {
      if (el.checked) initialValues[el.name] = el.value;
    } else {
      initialValues[el.name] = el.value;
    }
  }

  function isFormChanged() {
    for (var i = 0; i < trackedElements.length; i++) {
      var el = trackedElements[i];
      if (!el.name) continue;
      if (el.type === 'checkbox') {
        if (el.checked !== initialValues[el.name]) return true;
      } else if (el.type === 'radio') {
        if (el.checked && el.value !== initialValues[el.name]) return true;
      } else {
        if (el.value !== initialValues[el.name]) return true;
      }
    }
    return false;
  }

  function updateSaveButton() {
    if (!saveBtn) return;
    var changed = isFormChanged();
    var valid = typeof form.checkValidity === 'function' ? form.checkValidity() : true;
    saveBtn.disabled = !changed || !valid;
  }

  function update() {
    var isFull = selMode.value === 'full';
    var isSnp = selDriver.value === 'snp';
    var isReuse = chkReuse.checked;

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
        dynNAT.innerHTML = '<span class="dot dot-accent"></span><span class="mono">' + pxeName + ' → ' + selNATIface.value + '</span>';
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
    if (isFull && isSnp && isReuse) {
      dynMenu.textContent = card.dataset.txtFastMenu;
    } else {
      dynMenu.textContent = card.dataset.txtStdMenu;
    }

    setCondition(condMode, isFull);
    setCondition(condDriver, isSnp);

    var allConditions = isFull && isSnp;
    if (allConditions && isReuse) {
      dynSummary.innerHTML = '<span class="dot dot-ok"></span><strong>' + card.dataset.txtActive + '</strong>';
    } else if (!isReuse) {
      dynSummary.innerHTML = '<span class="dot dot-muted"></span>' + card.dataset.txtDisabled;
    } else {
      dynSummary.innerHTML = '<span class="dot dot-accent"></span>' + card.dataset.txtInactive;
    }

    var checkedAIServer = form.querySelector('input[name="after_install_server_mode"]:checked');
    var aiMode = checkedAIServer ? checkedAIServer.value : 'pause';
    if (aiPauseRow) {
      aiPauseRow.classList.toggle('net-pool-disabled', aiMode !== 'pause');
    }
    if (dynAIServer) {
      if (aiMode === 'menu') {
        dynAIServer.textContent = card.dataset.txtAiMenu || 'menu';
      } else if (aiMode === 'disk') {
        dynAIServer.textContent = card.dataset.txtAiDisk || 'disk';
      } else {
        var sec = inpAIPause ? inpAIPause.value.trim() : '3';
        dynAIServer.textContent = (card.dataset.txtAiPause || 'pause') + ' (' + (sec || '3') + ' ' + (card.dataset.txtSec || 's') + ')';
      }
    }
    if (dynAIClient && chkAIClient) {
      dynAIClient.textContent = chkAIClient.checked ? (card.dataset.txtOn || 'On') : (card.dataset.txtOff || 'Off');
    }

    updateSaveButton();
  }

  function setCondition(li, ok) {
    if (!li) return;
    var dot = li.querySelector('.dot');
    if (dot) {
      dot.className = 'dot ' + (ok ? 'dot-ok' : 'dot-muted');
    }
    li.style.color = ok ? 'var(--text)' : 'var(--muted)';
  }

  form.addEventListener('change', update);
  form.addEventListener('input', update);
  form.addEventListener('submit', function (event) {
    updateSaveButton();
    if (saveBtn && saveBtn.disabled) {
      event.preventDefault();
    }
  });
  update();
})();
