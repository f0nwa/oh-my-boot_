(function() {
  function setupDialog(triggerSelector, dialogId) {
    var btns = document.querySelectorAll(triggerSelector);
    var dlg = document.getElementById(dialogId);
    if (!btns.length || !dlg) return;
    btns.forEach(function(btn) {
      btn.addEventListener('click', function() {
        if (typeof dlg.showModal === 'function') dlg.showModal();
        else dlg.setAttribute('open', '');
      });
    });
    dlg.querySelectorAll('[data-close-dialog]').forEach(function(c) {
      c.addEventListener('click', function() {
        if (typeof dlg.close === 'function') dlg.close();
        else dlg.removeAttribute('open');
      });
    });
  }
  setupDialog('[data-machine-mark-adapter-open]', 'machine-mark-adapter-dialog');
  setupDialog('[data-machine-delete-open]', 'machine-delete-dialog');
  setupDialog('[data-machine-smb-disconnect-open]', 'machine-smb-disconnect-dialog');
  setupDialog('[data-machine-http-cancel-open]', 'machine-http-cancel-dialog');
  setupDialog('[data-machine-dhcp-ignore-open]', 'machine-dhcp-ignore-dialog');
  setupDialog('[data-machine-os-drivers-open]', 'machine-os-drivers-dialog');

  var osDrvDlg = document.getElementById('machine-os-drivers-dialog');
  if (osDrvDlg) {
    var osDrvLogBtn = osDrvDlg.querySelector('[data-toggle-dialog-drivers-log]');
    var osDrvLogPre = osDrvDlg.querySelector('[data-dialog-drivers-log-pre]');
    if (osDrvLogBtn && osDrvLogPre) {
      var showLabel = osDrvLogPre.hidden ? osDrvLogBtn.textContent : '';
      var hideLabel = !osDrvLogPre.hidden ? osDrvLogBtn.textContent : '';
      var reportPanelEl = document.getElementById('machine-install-report-panel');
      if (reportPanelEl) {
        showLabel = reportPanelEl.getAttribute('data-i18n-drv-log-show') || showLabel || 'Show omb-drivers.log';
        hideLabel = reportPanelEl.getAttribute('data-i18n-drv-log-hide') || hideLabel || 'Hide omb-drivers.log';
      }
      osDrvLogBtn.addEventListener('click', function() {
        osDrvLogPre.hidden = !osDrvLogPre.hidden;
        if (showLabel && hideLabel) {
          osDrvLogBtn.textContent = osDrvLogPre.hidden ? showLabel : hideLabel;
        }
      });
    }
    osDrvDlg.querySelectorAll('[data-open-report-tab]').forEach(function(link) {
      link.addEventListener('click', function() {
        if (typeof osDrvDlg.close === 'function') osDrvDlg.close();
        else osDrvDlg.removeAttribute('open');
      });
    });
  }

  var historyClearDlg = document.getElementById('machine-history-clear-dialog');
  if (historyClearDlg) {
    var historyClearForm = historyClearDlg.querySelector('[data-admin-confirm-form]');
    var chkBoots = historyClearDlg.querySelector('[data-clear-boots]');
    var chkReports = historyClearDlg.querySelector('[data-clear-reports]');
    var chkHardware = historyClearDlg.querySelector('[data-clear-hardware]');
    document.querySelectorAll('[data-machine-history-clear-open]').forEach(function(btn) {
      btn.addEventListener('click', function() {
        var activeTabBtn = document.querySelector('[data-machine-tab].is-active');
        var activeTabName = activeTabBtn ? activeTabBtn.getAttribute('data-machine-tab') : '';
        if (chkBoots && chkReports) {
          var canBoots = !chkBoots.disabled;
          var canReports = !chkReports.disabled;
          if (activeTabName === 'reports' && canReports) {
            chkBoots.checked = false;
            chkReports.checked = true;
          } else if (activeTabName === 'boots' && canBoots) {
            chkBoots.checked = true;
            chkReports.checked = false;
          } else {
            chkBoots.checked = canBoots;
            chkReports.checked = canReports && !canBoots;
          }
        }
        if (chkHardware) {
          chkHardware.checked = false;
        }
        if (window.OMBAdminConfirm) {
          window.OMBAdminConfirm.reset(historyClearDlg);
          if (historyClearForm) window.OMBAdminConfirm.update(historyClearForm);
        }
        if (typeof historyClearDlg.showModal === 'function') historyClearDlg.showModal();
        else historyClearDlg.setAttribute('open', '');
      });
    });
    historyClearDlg.querySelectorAll('[data-close-dialog]').forEach(function(c) {
      c.addEventListener('click', function() {
        if (typeof historyClearDlg.close === 'function') historyClearDlg.close();
        else historyClearDlg.removeAttribute('open');
      });
    });
  }

  var machineTabs = document.querySelectorAll('[data-machine-tab]');
  var machinePanels = document.querySelectorAll('[data-machine-panel]');
  function activateMachineTab(target) {
    if (!target) return;
    machineTabs.forEach(function(t) {
      var active = t.getAttribute('data-machine-tab') === target;
      t.classList.toggle('is-active', active);
      t.setAttribute('aria-selected', active ? 'true' : 'false');
    });
    machinePanels.forEach(function(panel) {
      panel.hidden = panel.getAttribute('data-machine-panel') !== target;
    });
    if (window.history && typeof window.history.replaceState === 'function') {
      try {
        var u = new URL(window.location.href);
        if (target === 'reports' || target === 'hardware') u.searchParams.set('tab', target);
        else u.searchParams.delete('tab');
        window.history.replaceState(null, '', u.pathname + u.search + u.hash);
      } catch (_) {}
    }
  }
  if (machineTabs.length && machinePanels.length) {
    machineTabs.forEach(function(tab) {
      tab.addEventListener('click', function() {
        activateMachineTab(tab.getAttribute('data-machine-tab'));
      });
    });
  }

  var hwHistoryBar = document.getElementById('machine-history-bar');
  document.querySelectorAll('[data-open-hw-history]').forEach(function(link) {
    link.addEventListener('click', function(e) {
      var hwTabBtn = document.querySelector('[data-machine-tab="hardware"]');
      if (hwTabBtn) {
        activateMachineTab('hardware');
      }
      var targetEl = hwHistoryBar || document.querySelector('[data-machine-panel="hardware"]');
      if (targetEl && typeof targetEl.scrollIntoView === 'function') {
        e.preventDefault();
        targetEl.scrollIntoView({ behavior: 'smooth', block: 'start' });
      }
    });
  });

  var hwPanel = document.querySelector('[data-machine-panel="hardware"]');
  if (hwPanel) {
    var hwFilterBtns = hwPanel.querySelectorAll('[data-hw-cat]');
    var hwEntries = hwPanel.querySelectorAll('.hw-entry[data-hw-cats]');
    hwFilterBtns.forEach(function(btn) {
      btn.addEventListener('click', function() {
        var cat = btn.getAttribute('data-hw-cat') || 'all';
        hwFilterBtns.forEach(function(b) {
          b.classList.toggle('is-active', b === btn);
        });
        hwEntries.forEach(function(entry) {
          if (cat === 'all') {
            entry.hidden = false;
            return;
          }
          var raw = entry.getAttribute('data-hw-cats') || '';
          var cats = raw ? raw.split(/\s+/) : [];
          entry.hidden = cats.indexOf(cat) === -1;
        });
      });
    });
  }

  var bootLinks = document.querySelectorAll('[data-boot-index]');
  var bootPanels = document.querySelectorAll('[data-boot-panel]');
  if (bootLinks.length && bootPanels.length) {
    bootLinks.forEach(function(link) {
      link.addEventListener('click', function(e) {
        if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return;
        e.preventDefault();
        var idx = link.getAttribute('data-boot-index');
        bootLinks.forEach(function(a) {
          var active = a === link;
          a.classList.toggle('active', active);
          if (active) a.setAttribute('aria-current', 'page');
          else a.removeAttribute('aria-current');
        });
        bootPanels.forEach(function(panel) {
          panel.hidden = panel.getAttribute('data-boot-panel') !== idx;
        });
        if (window.history && typeof window.history.replaceState === 'function') {
          try {
            var u = new URL(window.location.href);
            if (idx === '0') u.searchParams.delete('boot');
            else u.searchParams.set('boot', idx);
            u.searchParams.delete('tab');
            window.history.replaceState(null, '', u.pathname + u.search + u.hash);
          } catch (_) {}
        }
      });
    });
  }

  var reportPanel = document.getElementById('machine-install-report-panel');
  if (reportPanel) {
    var reportTabs = reportPanel.querySelectorAll('[data-report-tab]');
    var reportSubPanels = reportPanel.querySelectorAll('[data-report-panel]');
    var activeTab = 'problems';

    function switchReportTab(target) {
      activeTab = target;
      reportTabs.forEach(function(t) {
        var active = t.getAttribute('data-report-tab') === target;
        t.classList.toggle('is-active', active);
        t.setAttribute('aria-selected', active ? 'true' : 'false');
      });
      reportSubPanels.forEach(function(panel) {
        panel.hidden = panel.getAttribute('data-report-panel') !== target;
      });
    }

    reportTabs.forEach(function(tab) {
      tab.addEventListener('click', function() {
        switchReportTab(tab.getAttribute('data-report-tab'));
      });
    });

    document.querySelectorAll('[data-open-report-tab]').forEach(function(link) {
      link.addEventListener('click', function(e) {
        var target = link.getAttribute('data-open-report-tab');
        var reportsTabBtn = document.querySelector('[data-machine-tab="reports"]');
        if (reportsTabBtn) {
          reportsTabBtn.click();
        }
        if (target) {
          switchReportTab(target);
        }
        if (typeof reportPanel.scrollIntoView === 'function') {
          e.preventDefault();
          reportPanel.scrollIntoView({ behavior: 'smooth', block: 'start' });
        }
      });
    });

    document.querySelectorAll('[data-open-report-id]').forEach(function(link) {
      link.addEventListener('click', function(e) {
        var repId = link.getAttribute('data-open-report-id');
        var reportsTabBtn = document.querySelector('[data-machine-tab="reports"]');
        if (reportsTabBtn) {
          reportsTabBtn.click();
        }
        if (repId) {
          var histBtn = document.querySelector('.install-report-history-item[data-report-id="' + repId + '"]');
          if (histBtn) histBtn.click();
        }
        if (typeof reportPanel.scrollIntoView === 'function') {
          e.preventDefault();
          reportPanel.scrollIntoView({ behavior: 'smooth', block: 'start' });
        }
      });
    });

    var historyItems = document.querySelectorAll('.install-report-history-item[data-report-id]');
    if (historyItems.length > 1) {
      var machineId = reportPanel.getAttribute('data-machine-id') || '';
      var mac = reportPanel.getAttribute('data-mac') || '';
      var currentId = reportPanel.getAttribute('data-current-report-id') || '';
      var headingEl = reportPanel.querySelector('[data-report-heading]');
      var metaEl = reportPanel.querySelector('[data-report-meta]');
      var errorSlot = reportPanel.querySelector('[data-report-error]');
      var downloadEl = reportPanel.querySelector('[data-report-download]');
      var problemsCountEl = reportPanel.querySelector('[data-report-count="problems"]');
      var driversCountEl = reportPanel.querySelector('[data-report-count="drivers"]');
      var driversDotEl = reportPanel.querySelector('[data-report-drivers-dot]');
      var logDotEl = reportPanel.querySelector('[data-report-log-dot]');
      var problemsPanel = reportPanel.querySelector('[data-report-panel="problems"]');
      var hardwarePanel = reportPanel.querySelector('[data-report-panel="hardware"]');
      var driversPanel = reportPanel.querySelector('[data-report-panel="drivers"]');
      var logPanel = reportPanel.querySelector('[data-report-panel="log"]');
      var windowsBox = reportPanel.querySelector('[data-report-windows]');
      var ubuntuBox = reportPanel.querySelector('[data-report-ubuntu]');

      var i18n = {
        title: reportPanel.getAttribute('data-i18n-title') || 'OS installation report',
        problemsHint: reportPanel.getAttribute('data-i18n-problems-hint') || '',
        noProblems: reportPanel.getAttribute('data-i18n-no-problems') || '',
        noDrivers: reportPanel.getAttribute('data-i18n-no-drivers') || '',
        emptyLog: reportPanel.getAttribute('data-i18n-empty-log') || '',
        benignLog: reportPanel.getAttribute('data-i18n-benign-log') || '',
        device: reportPanel.getAttribute('data-i18n-device') || 'Device',
        cls: reportPanel.getAttribute('data-i18n-class') || 'Class',
        status: reportPanel.getAttribute('data-i18n-status') || 'Status',
        provider: reportPanel.getAttribute('data-i18n-provider') || 'Provider',
        version: reportPanel.getAttribute('data-i18n-version') || 'Version',
        error: reportPanel.getAttribute('data-i18n-error') || 'Failed to load report.',
        retry: reportPanel.getAttribute('data-i18n-retry') || 'Retry',
        ubuntuSummary: reportPanel.getAttribute('data-i18n-ubuntu-summary') || 'Ubuntu first boot confirmed.',
        hostnameLabel: reportPanel.getAttribute('data-i18n-hostname-label') || 'Hostname:',
        serialLabel: reportPanel.getAttribute('data-i18n-serial-label') || 'Serial number:',
        os: reportPanel.getAttribute('data-i18n-os') || 'OS',
        bios: reportPanel.getAttribute('data-i18n-bios') || 'BIOS',
        motherboard: reportPanel.getAttribute('data-i18n-motherboard') || 'Motherboard',
        security: reportPanel.getAttribute('data-i18n-security') || 'Security',
        cpu: reportPanel.getAttribute('data-i18n-cpu') || 'Processor',
        ram: reportPanel.getAttribute('data-i18n-ram') || 'Memory (RAM)',
        disks: reportPanel.getAttribute('data-i18n-disks') || 'Storage',
        gpu: reportPanel.getAttribute('data-i18n-gpu') || 'Graphics',
        battery: reportPanel.getAttribute('data-i18n-battery') || 'Battery',
        nics: reportPanel.getAttribute('data-i18n-nics') || 'Network adapters',
        noHardware: reportPanel.getAttribute('data-i18n-no-hardware') || 'Hardware details were not reported.',
        drvRunsTitle: reportPanel.getAttribute('data-i18n-drv-runs-title') || 'OS driver pack installation (WinPE · DISM)',
        drvPack: reportPanel.getAttribute('data-i18n-drv-pack') || 'Pack',
        drvCode: reportPanel.getAttribute('data-i18n-drv-code') || 'DISM code',
        drvOk: reportPanel.getAttribute('data-i18n-drv-ok') || 'Installed',
        drvErr: reportPanel.getAttribute('data-i18n-drv-err') || 'Error',
        drvMissing: reportPanel.getAttribute('data-i18n-drv-missing') || 'Folder not found',
        drvLogShow: reportPanel.getAttribute('data-i18n-drv-log-show') || 'Show omb-drivers.log',
        drvLogHide: reportPanel.getAttribute('data-i18n-drv-log-hide') || 'Hide omb-drivers.log'
      };

      var reportCache = {};
      var fetchCtrl = null;
      var loadingTimer = null;

      function el(tag, className, text) {
        var node = document.createElement(tag);
        if (className) node.className = className;
        if (text !== undefined && text !== null) node.textContent = text;
        return node;
      }

      function dashCell(val, className) {
        var td = el('td', className || '');
        if (val) {
          td.textContent = val;
        } else {
          td.appendChild(el('span', 'muted', '—'));
        }
        return td;
      }

      function renderProblems(problems) {
        problemsPanel.replaceChildren();
        if (!problems || !problems.length) {
          problemsPanel.appendChild(el('p', 'muted', i18n.noProblems));
          return;
        }
        if (i18n.problemsHint) {
          problemsPanel.appendChild(el('p', 'hint', i18n.problemsHint));
        }
        var wrap = el('div', 'table-wrap');
        var table = el('table', 'install-report-table');
        var thead = document.createElement('thead');
        var htr = document.createElement('tr');
        [i18n.device, i18n.cls, i18n.status, 'Instance / Hardware ID'].forEach(function(h) {
          htr.appendChild(el('th', '', h));
        });
        thead.appendChild(htr);
        table.appendChild(thead);
        var tbody = document.createElement('tbody');
        problems.forEach(function(p) {
          var tr = document.createElement('tr');
          tr.appendChild(dashCell(p.name));
          tr.appendChild(dashCell(p.class));
          var statusTd = document.createElement('td');
          var st = p.status || 'Unknown';
          statusTd.appendChild(el('span', 'pill ' + (st === 'Error' ? 'pill-bad' : 'pill-accent'), st));
          tr.appendChild(statusTd);
          tr.appendChild(dashCell(p.instance_id, 'mono'));
          tbody.appendChild(tr);
        });
        table.appendChild(tbody);
        wrap.appendChild(table);
        problemsPanel.appendChild(wrap);
      }

      if (driversPanel) {
        driversPanel.addEventListener('click', function(ev) {
          var btn = ev.target.closest('[data-toggle-drivers-log]');
          if (!btn) return;
          var pre = driversPanel.querySelector('[data-drivers-log-pre]');
          if (!pre) return;
          pre.hidden = !pre.hidden;
          btn.textContent = pre.hidden ? i18n.drvLogShow : i18n.drvLogHide;
        });
      }

      function lookupOSDriverPack(packLinks, rawPack) {
        if (!packLinks || !rawPack) return null;
        var s = String(rawPack).trim().replace(/\\/g, '/').replace(/^\/+|\/+$/g, '');
        if (!s) return null;
        var slash = s.indexOf('/');
        if (slash >= 0) s = s.slice(0, slash);
        s = s.toLowerCase();
        return packLinks[s] || null;
      }

      function renderDrivers(drivers, osDriverRuns, osDriversLog, osDriverPacks) {
        driversPanel.replaceChildren();
        var runs = Array.isArray(osDriverRuns) ? osDriverRuns : [];
        var drvLog = osDriversLog || '';
        var hasRunErr = runs.some(function(r) { return r && r.status !== 'ok'; });
        if (runs.length || drvLog) {
          var head = el('div', 'install-report-subhead');
          head.appendChild(el('h3', '', i18n.drvRunsTitle));
          if (drvLog) {
            var toggleBtn = el('button', 'btn btn-sm', hasRunErr ? i18n.drvLogHide : i18n.drvLogShow);
            toggleBtn.type = 'button';
            toggleBtn.setAttribute('data-toggle-drivers-log', '');
            head.appendChild(toggleBtn);
          }
          driversPanel.appendChild(head);
          if (runs.length) {
            var rWrap = el('div', 'table-wrap');
            var rTable = el('table', 'install-report-table');
            var rThead = document.createElement('thead');
            var rHtr = document.createElement('tr');
            [i18n.drvPack, i18n.status, i18n.drvCode].forEach(function(h) {
              rHtr.appendChild(el('th', '', h));
            });
            rThead.appendChild(rHtr);
            rTable.appendChild(rThead);
            var rTbody = document.createElement('tbody');
            runs.forEach(function(r) {
              var tr = document.createElement('tr');
              var packTd = el('td', 'mono');
              var pLink = lookupOSDriverPack(osDriverPacks, r.pack);
              if (pLink && pLink.id > 0 && r.pack) {
                var pa = el('a', 'pack-link', r.pack);
                pa.href = '/drivers/os/' + pLink.id;
                if (pLink.title) pa.title = pLink.title;
                packTd.appendChild(pa);
              } else if (r.pack) {
                packTd.textContent = r.pack;
              } else {
                packTd.appendChild(el('span', 'muted', '—'));
              }
              tr.appendChild(packTd);
              var stTd = document.createElement('td');
              if (r.status === 'ok') {
                stTd.appendChild(el('span', 'pill pill-ok', i18n.drvOk));
              } else if (r.status === 'missing') {
                stTd.appendChild(el('span', 'pill pill-bad', i18n.drvMissing));
              } else {
                stTd.appendChild(el('span', 'pill pill-bad', i18n.drvErr));
              }
              tr.appendChild(stTd);
              tr.appendChild(el('td', 'mono', String(r.exit_code != null ? r.exit_code : 0)));
              rTbody.appendChild(tr);
            });
            rTable.appendChild(rTbody);
            rWrap.appendChild(rTable);
            driversPanel.appendChild(rWrap);
          }
          if (drvLog) {
            var pre = el('pre', 'install-report-log', drvLog);
            pre.setAttribute('data-drivers-log-pre', '');
            pre.hidden = !hasRunErr;
            driversPanel.appendChild(pre);
          }
          driversPanel.appendChild(el('div', 'install-report-section-gap'));
        }
        if (!drivers || !drivers.length) {
          driversPanel.appendChild(el('p', 'muted', i18n.noDrivers));
          return;
        }
        var wrap = el('div', 'table-wrap');
        var table = el('table', 'install-report-table');
        var thead = document.createElement('thead');
        var htr = document.createElement('tr');
        ['INF (OEM)', i18n.device, i18n.cls, i18n.provider, i18n.version].forEach(function(h) {
          htr.appendChild(el('th', '', h));
        });
        thead.appendChild(htr);
        table.appendChild(thead);
        var tbody = document.createElement('tbody');
        drivers.forEach(function(d) {
          var tr = document.createElement('tr');
          tr.appendChild(dashCell(d.inf, 'mono'));
          tr.appendChild(dashCell(d.device));
          tr.appendChild(dashCell(d.class));
          tr.appendChild(dashCell(d.provider));
          tr.appendChild(dashCell(d.version, 'mono'));
          tbody.appendChild(tr);
        });
        table.appendChild(tbody);
        wrap.appendChild(table);
        driversPanel.appendChild(wrap);
      }

      function renderLog(logText, hasSetupErr) {
        logPanel.replaceChildren();
        if (hasSetupErr) {
          logPanel.appendChild(el('pre', 'install-report-log', logText));
        } else if (logText) {
          if (i18n.benignLog) {
            logPanel.appendChild(el('p', 'hint', i18n.benignLog));
          }
          logPanel.appendChild(el('pre', 'install-report-log muted', logText));
        } else {
          logPanel.appendChild(el('pre', 'install-report-log muted', i18n.emptyLog));
        }
      }

      function clearError() {
        if (!errorSlot) return;
        errorSlot.hidden = true;
        errorSlot.replaceChildren();
      }

      function showError(id) {
        if (!errorSlot) return;
        var box = el('div', 'install-report-error-box');
        box.appendChild(el('span', 'error', i18n.error));
        var retryBtn = el('button', 'btn btn-sm', i18n.retry);
        retryBtn.type = 'button';
        retryBtn.addEventListener('click', function() {
          loadReport(id, true);
        });
        box.appendChild(retryBtn);
        errorSlot.replaceChildren(box);
        errorSlot.hidden = false;
      }

      function clearLoadingState() {
        if (loadingTimer) {
          clearTimeout(loadingTimer);
          loadingTimer = null;
        }
        reportPanel.classList.remove('is-loading');
        reportPanel.removeAttribute('aria-busy');
      }

      function buildHardwareDL(hw) {
        var dl = el('dl', 'machine-hw-facts');
        function addRow(label, buildDD, ddClass) {
          dl.appendChild(el('dt', '', label));
          var dd = el('dd', ddClass || '');
          buildDD(dd);
          dl.appendChild(dd);
        }
        function addSep(parent) {
          var sep = el('span', 'hw-sep', '·');
          sep.setAttribute('aria-hidden', 'true');
          parent.appendChild(sep);
        }
        function statusSpan(text, state, extraClass) {
          var stCls = 'hw-status';
          if (extraClass) stCls += ' ' + extraClass;
          var dotCls = 'dot ';
          if (state === 'ok') { stCls += ' hw-status-ok'; dotCls += 'dot-ok'; }
          else if (state === 'warn') { stCls += ' hw-status-warn'; dotCls += 'dot-accent'; }
          else if (state === 'bad') { stCls += ' hw-status-bad'; dotCls += 'dot-error'; }
          else { stCls += ' hw-status-muted'; dotCls += 'dot-muted'; }
          var span = el('span', stCls);
          var dot = el('span', dotCls);
          dot.setAttribute('aria-hidden', 'true');
          span.appendChild(dot);
          span.appendChild(document.createTextNode(text));
          return span;
        }
        if (hw.os_name || hw.os_build) {
          addRow(i18n.os, function(dd) {
            var row = el('div', 'hw-row');
            if (hw.os_name) row.appendChild(el('span', '', hw.os_name));
            if (hw.os_name && hw.os_build) addSep(row);
            if (hw.os_build) row.appendChild(el('span', 'hw-meta mono', hw.os_build));
            dd.appendChild(row);
          });
        }
        if (hw.bios_version || hw.bios_date) {
          addRow(i18n.bios, function(dd) {
            var row = el('div', 'hw-row');
            if (hw.bios_version) row.appendChild(el('span', 'mono', hw.bios_version));
            if (hw.bios_version && hw.bios_date) addSep(row);
            if (hw.bios_date) row.appendChild(el('span', 'hw-meta mono', hw.bios_date));
            dd.appendChild(row);
          });
        }
        if (hw.motherboard) {
          addRow(i18n.motherboard, function(dd) { dd.textContent = hw.motherboard; });
        }
        if (hw.secure_boot_label || hw.tpm_label) {
          addRow(i18n.security, function(dd) {
            var row = el('div', 'hw-row');
            if (hw.secure_boot_label) {
              row.appendChild(statusSpan(hw.secure_boot_label, hw.secure_boot_state));
            }
            if (hw.secure_boot_label && hw.tpm_label) addSep(row);
            if (hw.tpm_label) {
              row.appendChild(el('span', 'hw-meta', hw.tpm_label));
            }
            dd.appendChild(row);
          });
        }
        addRow(i18n.cpu, function(dd) {
          if (hw.cpu_model || hw.cpu_cores) {
            var row = el('div', 'hw-row');
            if (hw.cpu_model) row.appendChild(el('span', '', hw.cpu_model));
            if (hw.cpu_model && hw.cpu_cores) addSep(row);
            if (hw.cpu_cores) row.appendChild(el('span', 'hw-meta mono', hw.cpu_cores));
            dd.appendChild(row);
          } else {
            dd.appendChild(el('span', 'muted', '—'));
          }
        });
        addRow(i18n.ram, function(dd) {
          var mods = Array.isArray(hw.ram_modules) ? hw.ram_modules : [];
          if (hw.ram_total || hw.ram_type || mods.length) {
            if (hw.ram_total || hw.ram_type) {
              var row = el('div', 'hw-row');
              if (hw.ram_total) row.appendChild(el('span', 'mono', hw.ram_total));
              if (hw.ram_total && hw.ram_type) addSep(row);
              if (hw.ram_type) row.appendChild(el('span', 'hw-meta', hw.ram_type));
              dd.appendChild(row);
            }
            if (mods.length) {
              var sub = el('div', 'hw-sub mono');
              mods.forEach(function(m) { sub.appendChild(el('div', '', m)); });
              dd.appendChild(sub);
            }
          } else {
            dd.appendChild(el('span', 'muted', '—'));
          }
        });
        addRow(i18n.disks, function(dd) {
          var disks = Array.isArray(hw.disks) ? hw.disks : [];
          if (disks.length) {
            var list = el('div', 'hw-list');
            disks.forEach(function(d) {
              var item = el('div', 'hw-list-item');
              var hasPrev = false;
              if (d.model) { item.appendChild(el('span', '', d.model)); hasPrev = true; }
              if (d.size) { if (hasPrev) addSep(item); item.appendChild(el('span', 'hw-meta mono', d.size)); hasPrev = true; }
              if (d.kind) { if (hasPrev) addSep(item); item.appendChild(el('span', 'hw-meta', d.kind)); hasPrev = true; }
              if (d.health) { if (hasPrev) addSep(item); item.appendChild(statusSpan(d.health, d.health_state)); }
              list.appendChild(item);
            });
            dd.appendChild(list);
          } else {
            dd.appendChild(el('span', 'muted', '—'));
          }
        });
        addRow(i18n.gpu, function(dd) {
          var gpus = Array.isArray(hw.gpus) ? hw.gpus : [];
          if (gpus.length) {
            var list = el('div', 'hw-list');
            gpus.forEach(function(g) {
              var item = el('div', 'hw-list-item');
              if (g.name) item.appendChild(el('span', '', g.name));
              if (g.name && g.vram) addSep(item);
              if (g.vram) item.appendChild(el('span', 'hw-meta mono', g.vram + ' VRAM'));
              list.appendChild(item);
            });
            dd.appendChild(list);
          } else {
            dd.appendChild(el('span', 'muted', '—'));
          }
        });
        if (hw.battery_pct || hw.battery_detail) {
          addRow(i18n.battery, function(dd) {
            var row = el('div', 'hw-row');
            if (hw.battery_pct) row.appendChild(statusSpan(hw.battery_pct, hw.battery_state, 'mono'));
            if (hw.battery_pct && hw.battery_detail) addSep(row);
            if (hw.battery_detail) row.appendChild(el('span', 'hw-meta mono', hw.battery_detail));
            dd.appendChild(row);
          });
        }
        var nics = Array.isArray(hw.nics) ? hw.nics : [];
        if (nics.length) {
          addRow(i18n.nics, function(dd) {
            var list = el('div', 'hw-list');
            nics.forEach(function(n) {
              var item = el('div', 'hw-list-item');
              var hasPrev = false;
              if (n.description) { item.appendChild(el('span', '', n.description)); hasPrev = true; }
              if (n.mac) { if (hasPrev) addSep(item); item.appendChild(el('span', 'hw-meta mono', n.mac)); hasPrev = true; }
              if (n.media_type) { if (hasPrev) addSep(item); item.appendChild(el('span', 'hw-meta', n.media_type)); }
              list.appendChild(item);
            });
            dd.appendChild(list);
          });
        }
        return dl;
      }

      function renderHardware(hw) {
        if (!hardwarePanel) return;
        hardwarePanel.replaceChildren();
        if (!hw) {
          hardwarePanel.appendChild(el('p', 'muted', i18n.noHardware));
          return;
        }
        hardwarePanel.appendChild(buildHardwareDL(hw));
      }

      function renderUbuntuSummary(hostname, serial, hw) {
        if (!ubuntuBox) return;
        var p = el('p', 'muted');
        p.appendChild(document.createTextNode(i18n.ubuntuSummary));
        if (hostname) {
          p.appendChild(document.createTextNode(' ' + i18n.hostnameLabel + ' '));
          p.appendChild(el('span', 'mono', hostname));
          p.appendChild(document.createTextNode('.'));
        }
        if (serial) {
          p.appendChild(document.createTextNode(' ' + i18n.serialLabel + ' '));
          p.appendChild(el('span', 'mono', serial));
          p.appendChild(document.createTextNode('.'));
        }
        if (hw) {
          var wrap = el('div', 'machine-hw-ubuntu');
          wrap.appendChild(buildHardwareDL(hw));
          ubuntuBox.replaceChildren(p, wrap);
        } else {
          ubuntuBox.replaceChildren(p);
        }
      }

      function renderPayload(data) {
        var detail = data.detail || {};
        var problems = Array.isArray(detail.problem_devices) ? detail.problem_devices : [];
        var drivers = Array.isArray(detail.drivers) ? detail.drivers : [];
        var osDriverRuns = Array.isArray(detail.os_driver_runs) ? detail.os_driver_runs : [];
        var osDriversLog = detail.os_drivers_log || '';
        var hasDriverRunErr = osDriverRuns.some(function(r) { return r && r.status !== 'ok'; });
        var logText = detail.setuperr_log || '';
        var hasSetupErr = Boolean(data.has_setup_err);
        var isUbuntuOnly = data.os_kind === 'ubuntu' && !problems.length && !drivers.length && !logText;

        clearError();
        if (headingEl) {
          headingEl.textContent = data.hostname ? (i18n.title + ' · ' + data.hostname) : i18n.title;
        }
        if (metaEl) {
          var parts = [data.mac || mac];
          if (data.serial) parts.push('S/N ' + data.serial);
          if (data.created_at_display) parts.push(data.created_at_display);
          if (data.os_label) parts.push(data.os_label);
          metaEl.textContent = parts.join(' · ');
        }
        if (problemsCountEl) {
          problemsCountEl.textContent = String(problems.length);
          problemsCountEl.className = 'tab-count' + (problems.length ? ' tab-count-bad' : '');
        }
        if (driversCountEl) {
          driversCountEl.textContent = String(drivers.length);
        }
        if (driversDotEl) {
          driversDotEl.hidden = !osDriverRuns.length;
          driversDotEl.className = 'dot ' + (hasDriverRunErr ? 'dot-error' : 'dot-ok');
        }
        if (logDotEl) {
          logDotEl.className = 'dot ' + (hasSetupErr ? 'dot-error' : 'dot-ok');
        }
        if (downloadEl && data.download_url) {
          downloadEl.setAttribute('href', data.download_url);
        }
        if (windowsBox) windowsBox.hidden = isUbuntuOnly;
        if (ubuntuBox) ubuntuBox.hidden = !isUbuntuOnly;
        if (isUbuntuOnly) {
          renderUbuntuSummary(data.hostname || '', data.serial || '', data.hardware || null);
        } else {
          renderProblems(problems);
          renderHardware(data.hardware || null);
          renderDrivers(drivers, osDriverRuns, osDriversLog, data.os_driver_packs || null);
          renderLog(logText, hasSetupErr);
          switchReportTab(activeTab);
        }
      }

      function setActiveHistoryButton(id) {
        historyItems.forEach(function(item) {
          var active = item.getAttribute('data-report-id') === String(id);
          item.classList.toggle('is-active', active);
          if (active) item.setAttribute('aria-current', 'true');
          else item.removeAttribute('aria-current');
        });
      }

      function loadReport(id, force) {
        var key = String(id);
        setActiveHistoryButton(key);
        currentId = key;
        if (!force && reportCache[key]) {
          clearLoadingState();
          renderPayload(reportCache[key]);
          return;
        }
        if (fetchCtrl) {
          fetchCtrl.abort();
        }
        fetchCtrl = typeof AbortController === 'function' ? new AbortController() : null;
        clearError();
        if (loadingTimer) clearTimeout(loadingTimer);
        loadingTimer = setTimeout(function() {
          reportPanel.classList.add('is-loading');
          reportPanel.setAttribute('aria-busy', 'true');
        }, 120);
        var url = '/events/machines/' + encodeURIComponent(machineId) + '/install-reports/' + encodeURIComponent(key);
        fetch(url, {
          headers: { 'Accept': 'application/json' },
          signal: fetchCtrl ? fetchCtrl.signal : undefined
        })
          .then(function(res) {
            if (!res.ok) throw new Error('HTTP ' + res.status);
            return res.json();
          })
          .then(function(data) {
            reportCache[key] = data;
            if (currentId === key) {
              clearLoadingState();
              renderPayload(data);
            }
          })
          .catch(function(err) {
            if (err && err.name === 'AbortError') return;
            if (currentId === key) {
              clearLoadingState();
              showError(key);
            }
          });
      }

      historyItems.forEach(function(item) {
        item.addEventListener('click', function() {
          var id = item.getAttribute('data-report-id');
          if (!id || id === currentId) return;
          loadReport(id, false);
        });
      });

      window.addEventListener('pagehide', function() {
        if (fetchCtrl) {
          fetchCtrl.abort();
          fetchCtrl = null;
        }
        clearLoadingState();
      });
    }
  }

  var inlineCard = document.querySelector('[data-machine-inline-edit]');
  if (inlineCard) {
    var editUrl = inlineCard.getAttribute('data-edit-url') || '';
    var csrfToken = inlineCard.getAttribute('data-csrf') || '';
    var titleWrap = document.getElementById('machine-title-wrap');
    var leadMeta = document.getElementById('machine-lead-meta');
    var historyTrigger = document.querySelector('#machine-header-menu [data-entity-history-open]');
    var pencilSVG = '<svg class="ie-pencil-svg" viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M11.5 2.5a1.5 1.5 0 0 1 2.1 2.1L5.4 12.8 2 14l1.2-3.4z"/></svg>';

    var ieState = {
      name: inlineCard.getAttribute('data-name') || '',
      osHostname: inlineCard.getAttribute('data-os-hostname') || '',
      mac: inlineCard.getAttribute('data-mac') || '',
      manufacturer: inlineCard.getAttribute('data-manufacturer') || '',
      manufacturerOverride: inlineCard.getAttribute('data-manufacturer-override') || '',
      product: inlineCard.getAttribute('data-product') || '',
      productOverride: inlineCard.getAttribute('data-product-override') || '',
      note: inlineCard.getAttribute('data-note') || '',
      label: ''
    };

    var ieI18n = {
      save: inlineCard.getAttribute('data-i18n-save') || 'Save',
      saving: inlineCard.getAttribute('data-i18n-saving') || 'Saving…',
      cancel: inlineCard.getAttribute('data-i18n-cancel') || 'Cancel',
      saved: inlineCard.getAttribute('data-i18n-saved') || 'Saved',
      manual: inlineCard.getAttribute('data-i18n-manual') || 'manual',
      ownName: inlineCard.getAttribute('data-i18n-own-name') || 'own name',
      setOwnName: inlineCard.getAttribute('data-i18n-set-own-name') || 'Set own name',
      fromBios: inlineCard.getAttribute('data-i18n-from-bios') || 'from BIOS',
      fromBiosColon: inlineCard.getAttribute('data-i18n-from-bios-colon') || 'from BIOS:',
      resetBios: inlineCard.getAttribute('data-i18n-reset-bios') || 'Use BIOS value',
      resetClear: inlineCard.getAttribute('data-i18n-reset-clear') || 'Clear',
      resetShort: inlineCard.getAttribute('data-i18n-reset-short') || 'reset',
      resetHost: inlineCard.getAttribute('data-i18n-reset-host') || 'Reset to hostname',
      resetMac: inlineCard.getAttribute('data-i18n-reset-mac') || 'Reset to MAC',
      editTitle: inlineCard.getAttribute('data-i18n-edit-title') || 'Click to edit',
      namePlaceholder: inlineCard.getAttribute('data-i18n-name-placeholder') || '',
      nameHintHost: inlineCard.getAttribute('data-i18n-name-hint-host') || '',
      nameHintMac: inlineCard.getAttribute('data-i18n-name-hint-mac') || '',
      makerEmpty: inlineCard.getAttribute('data-i18n-maker-empty') || '',
      modelEmpty: inlineCard.getAttribute('data-i18n-model-empty') || '',
      noteEmpty: inlineCard.getAttribute('data-i18n-note-empty') || '',
      notePlaceholder: inlineCard.getAttribute('data-i18n-note-placeholder') || '',
      noteHint: inlineCard.getAttribute('data-i18n-note-hint') || '',
      asReported: inlineCard.getAttribute('data-i18n-as-reported') || '',
      biosHintPrefix: inlineCard.getAttribute('data-i18n-bios-hint-prefix') || '',
      biosHintEmpty: inlineCard.getAttribute('data-i18n-bios-hint-empty') || '',
      biosNone: inlineCard.getAttribute('data-i18n-bios-none') || '',
      saveError: inlineCard.getAttribute('data-i18n-save-error') || 'Could not save changes.'
    };

    var activeField = null;
    var activeSnapshot = null;
    var savingNow = false;
    var savedTimers = {};

    function escHtml(s) {
      return String(s || '')
        .replace(/&/g, '&amp;')
        .replace(/</g, '&lt;')
        .replace(/>/g, '&gt;')
        .replace(/"/g, '&quot;');
    }

    function flashSaved(field) {
      if (savedTimers[field]) clearTimeout(savedTimers[field]);
      var badge = document.querySelector('[data-ie-saved="' + field + '"]');
      if (!badge) return;
      badge.hidden = false;
      savedTimers[field] = setTimeout(function() {
        var b = document.querySelector('[data-ie-saved="' + field + '"]');
        if (b) b.hidden = true;
      }, 1800);
    }

    function renderHeadingView() {
      if (!titleWrap) return;
      var headingText = ieState.name || ieState.osHostname || ieState.mac;
      var headingCls = (ieState.name ? '' : 'mono-title ') + 'ie-title-editable';
      titleWrap.innerHTML =
        '<h1 id="machine-heading" class="' + headingCls + '" tabindex="0" role="button" data-ie-open="name" title="' + escHtml(ieI18n.editTitle) + '"><span>' + escHtml(headingText) + '</span><span class="ie-pencil" aria-hidden="true">' + pencilSVG + '</span></h1>' +
        '<span class="chip chip-accent" data-ie-own-name-chip' + (ieState.name ? '' : ' hidden') + '>' + escHtml(ieI18n.ownName) + '</span>' +
        '<span class="ie-saved-pill" data-ie-saved="name" hidden>' + escHtml(ieI18n.saved) + '</span>';
      if (historyTrigger) {
        historyTrigger.setAttribute('data-eh-title', ieState.name || ieState.mac);
      }
    }

    function renderLeadMeta(label) {
      if (!leadMeta) return;
      var parts = [];
      if (ieState.name) {
        parts.push('<span class="mono">' + escHtml(ieState.mac) + '</span>');
        if (ieState.osHostname) parts.push('<span class="mono">' + escHtml(ieState.osHostname) + '</span>');
        if (label) parts.push(escHtml(label));
      } else if (ieState.osHostname) {
        parts.push('<span class="mono">' + escHtml(ieState.mac) + '</span>');
        if (label) parts.push(escHtml(label));
      } else if (label) {
        parts.push(escHtml(label));
      }
      leadMeta.innerHTML = parts.join(' · ');
      leadMeta.hidden = parts.length === 0;
    }

    function renderFieldView(field) {
      if (field === 'name') {
        renderHeadingView();
        return;
      }
      var dd = inlineCard.querySelector('[data-ie-field="' + field + '"]');
      if (!dd) return;

      if (field === 'manufacturer' || field === 'product') {
        var isMaker = field === 'manufacturer';
        var overrideVal = isMaker ? ieState.manufacturerOverride : ieState.productOverride;
        var biosVal = isMaker ? ieState.manufacturer : ieState.product;
        var effVal = overrideVal || biosVal;
        var emptyLabel = isMaker ? ieI18n.makerEmpty : ieI18n.modelEmpty;
        var badgeHtml = '';
        if (overrideVal) {
          badgeHtml = '<span class="chip chip-accent">' + escHtml(ieI18n.manual) + '</span>';
          if (biosVal) badgeHtml += '<small class="muted">(' + escHtml(ieI18n.fromBiosColon) + ' ' + escHtml(biosVal) + ')</small>';
        } else if (biosVal) {
          badgeHtml = '<small class="muted">' + escHtml(ieI18n.fromBios) + '</small>';
        }
        var resetHtml = overrideVal
          ? '<button type="button" class="ie-reset-link" data-ie-quick-reset="' + field + '">↺ ' + escHtml(biosVal ? ieI18n.fromBios : ieI18n.resetShort) + '</button>'
          : '';
        dd.innerHTML =
          '<div class="ie-view is-editable' + (effVal ? '' : ' is-empty') + '" tabindex="0" role="button" data-ie-open="' + field + '" title="' + escHtml(ieI18n.editTitle) + '">' +
            (effVal ? '<span>' + escHtml(effVal) + '</span>' : '<span class="ie-empty-text">' + escHtml(emptyLabel) + '</span>') +
            badgeHtml +
            '<span class="ie-pencil" aria-hidden="true">' + pencilSVG + '</span>' +
            '<span class="ie-saved-pill" data-ie-saved="' + field + '" hidden>' + escHtml(ieI18n.saved) + '</span>' +
          '</div>' + resetHtml;
        return;
      }

      if (field === 'note') {
        dd.innerHTML =
          '<div class="ie-view is-editable' + (ieState.note ? '' : ' is-empty') + '" tabindex="0" role="button" data-ie-open="note" title="' + escHtml(ieI18n.editTitle) + '">' +
            (ieState.note ? '<span class="pre">' + escHtml(ieState.note) + '</span>' : '<span class="ie-empty-text">' + escHtml(ieI18n.noteEmpty) + '</span>') +
            '<span class="ie-pencil" aria-hidden="true">' + pencilSVG + '</span>' +
            '<span class="ie-saved-pill" data-ie-saved="note" hidden>' + escHtml(ieI18n.saved) + '</span>' +
          '</div>';
      }
    }

    function cancelActive(restoreFocus) {
      if (!activeField) return;
      var prev = activeField;
      activeField = null;
      activeSnapshot = null;
      renderFieldView(prev);
      if (restoreFocus) {
        var opener = prev === 'name'
          ? (titleWrap ? titleWrap.querySelector('[data-ie-open="name"]') : null)
          : inlineCard.querySelector('[data-ie-field="' + prev + '"] [data-ie-open="' + prev + '"]');
        if (opener && typeof opener.focus === 'function') opener.focus();
      }
    }

    function submitField(field, nextValue, errSlot, saveBtn) {
      if (savingNow || !editUrl) return;
      var trimmed = String(nextValue || '').trim();
      var currentRaw = field === 'name' ? ieState.name
        : field === 'manufacturer' ? ieState.manufacturerOverride
        : field === 'product' ? ieState.productOverride
        : ieState.note;
      if (trimmed === currentRaw && activeField === field) {
        cancelActive(true);
        return;
      }

      var payload = {
        name: ieState.name,
        manufacturer: ieState.manufacturerOverride,
        product: ieState.productOverride,
        note: ieState.note
      };
      payload[field] = trimmed;

      savingNow = true;
      if (saveBtn) {
        saveBtn.disabled = true;
        saveBtn.textContent = ieI18n.saving;
      }
      if (errSlot) {
        errSlot.hidden = true;
        errSlot.textContent = '';
      }

      var body = new URLSearchParams();
      body.append('csrf', csrfToken);
      body.append('name', payload.name);
      body.append('manufacturer', payload.manufacturer);
      body.append('product', payload.product);
      body.append('note', payload.note);

      fetch(editUrl, {
        method: 'POST',
        headers: {
          'Content-Type': 'application/x-www-form-urlencoded; charset=UTF-8',
          'Accept': 'application/json',
          'X-Requested-With': 'fetch'
        },
        body: body.toString(),
        credentials: 'same-origin'
      }).then(function(resp) {
        return resp.json().catch(function() {
          return { ok: false, error: ieI18n.saveError };
        }).then(function(data) {
          if (!resp.ok || !data.ok) {
            throw new Error(data.error || ieI18n.saveError);
          }
          return data;
        });
      }).then(function(data) {
        ieState.name = data.name || '';
        ieState.osHostname = data.os_hostname || ieState.osHostname;
        ieState.manufacturer = data.manufacturer || '';
        ieState.manufacturerOverride = data.manufacturer_override || '';
        ieState.product = data.product || '';
        ieState.productOverride = data.product_override || '';
        ieState.note = data.note || '';
        ieState.label = data.label || '';

        activeField = null;
        activeSnapshot = null;
        renderFieldView(field);
        if (field === 'name' || field === 'manufacturer' || field === 'product') {
          renderLeadMeta(ieState.label);
        }
        flashSaved(field);
      }).catch(function(err) {
        if (errSlot) {
          errSlot.hidden = false;
          errSlot.textContent = (err && err.message) ? err.message : ieI18n.saveError;
        }
        if (saveBtn) {
          saveBtn.disabled = false;
          saveBtn.textContent = ieI18n.save;
        }
      }).finally(function() {
        savingNow = false;
      });
    }

    function openFieldEditor(field) {
      if (savingNow) return;
      if (activeField && activeField !== field) {
        cancelActive(false);
      }
      if (activeField === field) return;
      activeField = field;

      var container = field === 'name'
        ? titleWrap
        : inlineCard.querySelector('[data-ie-field="' + field + '"]');
      if (!container) return;

      var rawVal = '';
      var maxLen = 120;
      var placeholder = '';
      var hintHtml = '';
      var resetBtnHtml = '';
      var isTextarea = false;
      var isTitle = field === 'name';

      if (field === 'name') {
        rawVal = ieState.name;
        maxLen = 80;
        placeholder = ieI18n.namePlaceholder;
        hintHtml = escHtml(ieState.osHostname ? ieI18n.nameHintHost : ieI18n.nameHintMac);
        if (ieState.name) {
          resetBtnHtml = '<button type="button" class="ie-reset-link" data-ie-reset="name">↺ ' + escHtml(ieState.osHostname ? ieI18n.resetHost : ieI18n.resetMac) + '</button>';
        }
      } else if (field === 'manufacturer' || field === 'product') {
        var biosVal = field === 'manufacturer' ? ieState.manufacturer : ieState.product;
        rawVal = field === 'manufacturer' ? ieState.manufacturerOverride : ieState.productOverride;
        maxLen = 120;
        placeholder = biosVal || ieI18n.asReported;
        hintHtml = biosVal
          ? escHtml(ieI18n.biosHintPrefix) + ' <strong>' + escHtml(biosVal) + '</strong>. ' + escHtml(ieI18n.biosHintEmpty)
          : escHtml(ieI18n.biosNone);
        if (rawVal) {
          resetBtnHtml = '<button type="button" class="ie-reset-link" data-ie-reset="' + field + '">↺ ' + escHtml(biosVal ? ieI18n.resetBios : ieI18n.resetClear) + '</button>';
        }
      } else if (field === 'note') {
        rawVal = ieState.note;
        maxLen = 500;
        placeholder = ieI18n.notePlaceholder;
        hintHtml = escHtml(ieI18n.noteHint);
        isTextarea = true;
      }

      activeSnapshot = rawVal;
      var inputHtml = isTextarea
        ? '<textarea class="ie-textarea" data-ie-input maxlength="' + maxLen + '" placeholder="' + escHtml(placeholder) + '">' + escHtml(rawVal) + '</textarea>'
        : '<input type="text" class="ie-input' + (isTitle ? ' ie-input-title' : '') + '" data-ie-input value="' + escHtml(rawVal) + '" maxlength="' + maxLen + '" placeholder="' + escHtml(placeholder) + '">';

      var actionsHtml =
        '<button type="button" class="btn btn-primary' + (isTitle ? '' : ' btn-sm') + '" data-ie-save="' + field + '" disabled>' + escHtml(ieI18n.save) + '</button>' +
        '<button type="button" class="btn' + (isTitle ? '' : ' btn-sm') + '" data-ie-cancel>' + escHtml(ieI18n.cancel) + '</button>' +
        resetBtnHtml;

      var controlsHtml = isTextarea
        ? '<div class="ie-editor-row">' + inputHtml + '</div><div class="ie-editor-row">' + actionsHtml + '</div>'
        : '<div class="ie-editor-row">' + inputHtml + actionsHtml + '</div>';

      container.innerHTML =
        '<div class="ie-editor' + (isTitle ? ' ie-editor-title' : '') + '" data-ie-editor="' + field + '">' +
          controlsHtml +
          (hintHtml ? '<div class="ie-meta">' + hintHtml + '</div>' : '') +
          '<div class="ie-error" data-ie-error hidden></div>' +
        '</div>';

      var inputEl = container.querySelector('[data-ie-input]');
      var saveBtn = container.querySelector('[data-ie-save]');
      var cancelBtn = container.querySelector('[data-ie-cancel]');
      var resetBtn = container.querySelector('[data-ie-reset]');
      var errSlot = container.querySelector('[data-ie-error]');

      function syncInlineSave() {
        if (!saveBtn || savingNow) return;
        var cur = inputEl ? String(inputEl.value || '').trim() : '';
        saveBtn.disabled = cur === String(activeSnapshot || '').trim();
      }
      if (inputEl) {
        inputEl.focus();
        if (typeof inputEl.setSelectionRange === 'function') {
          var len = inputEl.value.length;
          inputEl.setSelectionRange(len, len);
        }
        syncInlineSave();
        inputEl.addEventListener('input', syncInlineSave);
        inputEl.addEventListener('keydown', function(ev) {
          if (ev.key === 'Escape') {
            ev.preventDefault();
            cancelActive(true);
          } else if (ev.key === 'Enter' && (!isTextarea || ev.metaKey || ev.ctrlKey)) {
            ev.preventDefault();
            if (!saveBtn || !saveBtn.disabled) {
              submitField(field, inputEl.value, errSlot, saveBtn);
            }
          }
        });
      }
      if (saveBtn) {
        saveBtn.addEventListener('click', function() {
          submitField(field, inputEl ? inputEl.value : '', errSlot, saveBtn);
        });
      }
      if (cancelBtn) {
        cancelBtn.addEventListener('click', function() {
          cancelActive(true);
        });
      }
      if (resetBtn) {
        resetBtn.addEventListener('click', function() {
          submitField(field, '', errSlot, saveBtn);
        });
      }
    }

    document.addEventListener('click', function(ev) {
      var resetEl = ev.target.closest('[data-ie-quick-reset]');
      if (resetEl && inlineCard.contains(resetEl)) {
        ev.preventDefault();
        var rField = resetEl.getAttribute('data-ie-quick-reset');
        if (rField) submitField(rField, '', null, null);
        return;
      }
      var openEl = ev.target.closest('[data-ie-open]');
      if (openEl && (inlineCard.contains(openEl) || (titleWrap && titleWrap.contains(openEl)))) {
        ev.preventDefault();
        var oField = openEl.getAttribute('data-ie-open');
        if (oField) openFieldEditor(oField);
      }
    });

    document.addEventListener('keydown', function(ev) {
      if (ev.key !== 'Enter' && ev.key !== ' ') return;
      var openEl = ev.target && ev.target.closest ? ev.target.closest('[data-ie-open]') : null;
      if (!openEl || openEl.tagName === 'BUTTON') return;
      if (inlineCard.contains(openEl) || (titleWrap && titleWrap.contains(openEl))) {
        ev.preventDefault();
        var oField = openEl.getAttribute('data-ie-open');
        if (oField) openFieldEditor(oField);
      }
    });
  }
  var drvView = document.getElementById('machine-driver-view');
  var drvForm = document.getElementById('machine-driver-form');
  if (drvView && drvForm) {
    var drvSelect = document.getElementById('m-network-driver');
    var drvSave = drvForm.querySelector('button[type="submit"]');
    var drvCancel = drvForm.querySelector('[data-driver-edit-cancel]');
    var initialDrvVal = drvSelect ? drvSelect.value : '';
    function syncDrvSave() {
      if (!drvSave || !drvSelect) return;
      drvSave.disabled = drvSelect.value === initialDrvVal;
    }
    function openDrvEditor() {
      if (drvSelect) drvSelect.value = initialDrvVal;
      syncDrvSave();
      drvView.hidden = true;
      drvForm.hidden = false;
      if (drvSelect && typeof drvSelect.focus === 'function') drvSelect.focus();
    }
    function closeDrvEditor(restoreFocus) {
      if (typeof drvForm.reset === 'function') drvForm.reset();
      syncDrvSave();
      drvForm.hidden = true;
      drvView.hidden = false;
      if (restoreFocus && typeof drvView.focus === 'function') drvView.focus();
    }
    if (drvSelect) {
      drvSelect.addEventListener('change', syncDrvSave);
    }
    drvView.addEventListener('click', function(ev) {
      if (ev.target && ev.target.closest && ev.target.closest('a')) return;
      ev.preventDefault();
      openDrvEditor();
    });
    drvView.addEventListener('keydown', function(ev) {
      if (ev.key === 'Enter' || ev.key === ' ') {
        ev.preventDefault();
        openDrvEditor();
      }
    });
    if (drvCancel) {
      drvCancel.addEventListener('click', function() {
        closeDrvEditor(true);
      });
    }
    drvForm.addEventListener('keydown', function(ev) {
      if (ev.key === 'Escape') {
        ev.preventDefault();
        closeDrvEditor(true);
      }
    });
  }

  var mailDialog = document.getElementById('machine-mail-report-dialog');
  var mailForm = document.getElementById('machine-mail-report-form');
  var mailOpenBtn = document.querySelector('[data-machine-mail-open]');
  if (mailDialog && mailForm && mailOpenBtn) {
    var mailReportId = document.getElementById('machine-mail-report-id');
    var mailSub = document.getElementById('machine-mail-report-sub');
    var mailRes = document.getElementById('machine-mail-report-result');
    var mailSubmit = document.getElementById('machine-mail-report-submit');
    mailOpenBtn.addEventListener('click', function() {
      var panel = document.getElementById('machine-install-report-panel');
      if (panel && mailReportId) {
        mailReportId.value = panel.getAttribute('data-current-report-id') || '';
      }
      if (panel && mailSub) {
        var meta = panel.querySelector('[data-report-meta]');
        mailSub.textContent = meta ? meta.textContent : '';
      }
      if (mailRes) {
        mailRes.hidden = true;
        mailRes.textContent = '';
        mailRes.className = 'integration-test-result';
      }
      if (typeof mailDialog.showModal === 'function') {
        mailDialog.showModal();
      } else {
        mailDialog.setAttribute('open', '');
      }
    });
    mailForm.addEventListener('submit', function(ev) {
      ev.preventDefault();
      if (!mailSubmit || mailSubmit.disabled) return;
      var origLabel = mailSubmit.textContent;
      mailSubmit.disabled = true;
      mailSubmit.textContent = mailSubmit.getAttribute('data-sending-label') || origLabel;
      var fd = new FormData(mailForm);
      var body = new URLSearchParams();
      fd.forEach(function(val, key) { body.append(key, String(val)); });
      fetch(mailForm.getAttribute('action') || '', {
        method: 'POST',
        headers: { 'Content-Type': 'application/x-www-form-urlencoded; charset=UTF-8' },
        body: body.toString(),
        credentials: 'same-origin'
      }).then(function(resp) {
        return resp.json().catch(function() { return { ok: false, detail: 'HTTP ' + resp.status }; });
      }).then(function(data) {
        if (mailRes) {
          mailRes.hidden = false;
          mailRes.className = data.ok ? 'integration-test-result is-ok' : 'integration-test-result is-error';
          mailRes.textContent = data.detail || (data.ok ? 'OK' : 'Error');
        }
      }).catch(function(err) {
        if (mailRes) {
          mailRes.hidden = false;
          mailRes.className = 'integration-test-result is-error';
          mailRes.textContent = String(err);
        }
      }).finally(function() {
        mailSubmit.disabled = false;
        mailSubmit.textContent = origLabel;
      });
    });
  }

  var apiSendBtn = document.getElementById('machine-api-send-btn');
  var apiSendStatus = document.getElementById('machine-api-send-status');
  if (apiSendBtn) {
    apiSendBtn.addEventListener('click', function() {
      if (apiSendBtn.disabled) return;
      var url = apiSendBtn.getAttribute('data-url') || '';
      if (!url) return;
      var csrf = apiSendBtn.getAttribute('data-csrf') || '';
      var origLabel = apiSendBtn.textContent;
      var sendingLabel = apiSendBtn.getAttribute('data-i18n-sending') || origLabel;
      var sentLabel = apiSendBtn.getAttribute('data-i18n-sent') || 'Sent to API';
      var queuedLabel = apiSendBtn.getAttribute('data-i18n-queued') || 'Queued for retry';
      var errLabel = apiSendBtn.getAttribute('data-i18n-error') || 'Send error';
      var panel = document.getElementById('machine-install-report-panel');
      var reportId = panel ? (panel.getAttribute('data-current-report-id') || '') : '';
      var body = new URLSearchParams();
      if (reportId) body.append('report_id', reportId);

      apiSendBtn.disabled = true;
      apiSendBtn.textContent = sendingLabel;
      fetch(url, {
        method: 'POST',
        headers: {
          'Content-Type': 'application/x-www-form-urlencoded; charset=UTF-8',
          'X-CSRF-Token': csrf
        },
        body: body.toString(),
        credentials: 'same-origin'
      }).then(function(resp) {
        return resp.json().catch(function() { return { ok: false, detail: 'HTTP ' + resp.status }; });
      }).then(function(data) {
        if (!apiSendStatus) return;
        apiSendStatus.hidden = false;
        if (data && data.ok) {
          apiSendStatus.className = 'chip chip-ok';
          apiSendStatus.textContent = data.detail ? (sentLabel + ' (' + data.detail + ')') : sentLabel;
        } else if (data && data.queued) {
          apiSendStatus.className = 'chip chip-accent';
          apiSendStatus.textContent = data.detail ? (queuedLabel + ': ' + data.detail) : queuedLabel;
        } else {
          apiSendStatus.className = 'chip chip-bad';
          apiSendStatus.textContent = (data && (data.detail || data.error)) || errLabel;
        }
      }).catch(function(err) {
        if (!apiSendStatus) return;
        apiSendStatus.hidden = false;
        apiSendStatus.className = 'chip chip-bad';
        apiSendStatus.textContent = String(err);
      }).finally(function() {
        apiSendBtn.disabled = false;
        apiSendBtn.textContent = origLabel;
      });
    });
  }

  var retry = document.querySelector('[data-events-retry]');
  if (retry) {
    retry.addEventListener('click', function() {
      window.location.reload();
    });
  }
})();
