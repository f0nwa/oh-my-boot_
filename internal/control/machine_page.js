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
  setupDialog('[data-machine-edit-open]', 'machine-edit-dialog');
  setupDialog('[data-machine-delete-open]', 'machine-delete-dialog');
  setupDialog('[data-machine-smb-disconnect-open]', 'machine-smb-disconnect-dialog');
  setupDialog('[data-machine-http-cancel-open]', 'machine-http-cancel-dialog');
  setupDialog('[data-machine-dhcp-ignore-open]', 'machine-dhcp-ignore-dialog');

  var machineTabs = document.querySelectorAll('[data-machine-tab]');
  var machinePanels = document.querySelectorAll('[data-machine-panel]');
  if (machineTabs.length && machinePanels.length) {
    machineTabs.forEach(function(tab) {
      tab.addEventListener('click', function() {
        var target = tab.getAttribute('data-machine-tab');
        machineTabs.forEach(function(t) {
          var active = t === tab;
          t.classList.toggle('is-active', active);
          t.setAttribute('aria-selected', active ? 'true' : 'false');
        });
        machinePanels.forEach(function(panel) {
          panel.hidden = panel.getAttribute('data-machine-panel') !== target;
        });
        if (window.history && typeof window.history.replaceState === 'function') {
          try {
            var u = new URL(window.location.href);
            if (target === 'reports') u.searchParams.set('tab', 'reports');
            else u.searchParams.delete('tab');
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

    var historyItems = document.querySelectorAll('.install-report-history-item[data-report-id]');
    if (historyItems.length > 1) {
      var machineId = reportPanel.getAttribute('data-machine-id') || '';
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

      function renderDrivers(drivers, osDriverRuns, osDriversLog) {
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
              tr.appendChild(dashCell(r.pack, 'mono'));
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
        var dl = el('dl', 'machine-facts machine-hw-facts');
        function addRow(label, buildDD, ddClass) {
          dl.appendChild(el('dt', '', label));
          var dd = el('dd', ddClass || '');
          buildDD(dd);
          dl.appendChild(dd);
        }
        function stateChipClass(base, state) {
          if (state === 'ok') return base + ' chip-ok';
          if (state === 'warn') return base + ' chip-accent';
          if (state === 'bad') return base + ' chip-bad';
          return base;
        }
        if (hw.os) {
          addRow(i18n.os, function(dd) { dd.textContent = hw.os; });
        }
        if (hw.bios) {
          addRow(i18n.bios, function(dd) { dd.textContent = hw.bios; }, 'mono');
        }
        if (hw.motherboard) {
          addRow(i18n.motherboard, function(dd) { dd.textContent = hw.motherboard; });
        }
        if (hw.secure_boot_label || hw.tpm_label) {
          addRow(i18n.security, function(dd) {
            var chips = el('div', 'hw-chips');
            if (hw.secure_boot_label) {
              chips.appendChild(el('span', stateChipClass('chip', hw.secure_boot_state), hw.secure_boot_label));
            }
            if (hw.tpm_label) {
              chips.appendChild(el('span', 'chip', hw.tpm_label));
            }
            dd.appendChild(chips);
          });
        }
        addRow(i18n.cpu, function(dd) {
          if (hw.cpu_model || hw.cpu_cores) {
            if (hw.cpu_model) dd.appendChild(document.createTextNode(hw.cpu_model));
            if (hw.cpu_cores) {
              if (hw.cpu_model) dd.appendChild(document.createTextNode(' '));
              dd.appendChild(el('span', 'chip mono', hw.cpu_cores));
            }
          } else {
            dd.appendChild(el('span', 'muted', '—'));
          }
        });
        addRow(i18n.ram, function(dd) {
          var mods = Array.isArray(hw.ram_modules) ? hw.ram_modules : [];
          if (hw.ram_total || hw.ram_type || mods.length) {
            var line = el('div', 'hw-dimm-line');
            if (hw.ram_total) line.appendChild(el('strong', 'mono', hw.ram_total));
            if (hw.ram_type) line.appendChild(el('span', 'chip', hw.ram_type));
            dd.appendChild(line);
            if (mods.length) {
              var chips = el('div', 'hw-chips');
              mods.forEach(function(m) { chips.appendChild(el('span', 'chip mono', m)); });
              dd.appendChild(chips);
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
              if (d.model) item.appendChild(el('span', '', d.model));
              if (d.size) item.appendChild(el('span', 'chip mono', d.size));
              if (d.kind) item.appendChild(el('span', 'chip', d.kind));
              if (d.health) item.appendChild(el('span', stateChipClass('chip', d.health_state), d.health));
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
              if (g.vram) item.appendChild(el('span', 'chip mono', g.vram + ' VRAM'));
              list.appendChild(item);
            });
            dd.appendChild(list);
          } else {
            dd.appendChild(el('span', 'muted', '—'));
          }
        });
        if (hw.battery_label) {
          addRow(i18n.battery, function(dd) {
            dd.appendChild(el('span', stateChipClass('chip mono', hw.battery_state), hw.battery_label));
          });
        }
        var nics = Array.isArray(hw.nics) ? hw.nics : [];
        if (nics.length) {
          addRow(i18n.nics, function(dd) {
            var list = el('div', 'hw-list');
            nics.forEach(function(n) {
              var item = el('div', 'hw-list-item');
              if (n.description) item.appendChild(el('span', '', n.description));
              if (n.mac) item.appendChild(el('span', 'chip mono', n.mac));
              if (n.media_type) item.appendChild(el('span', 'chip', n.media_type));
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
          renderDrivers(drivers, osDriverRuns, osDriversLog);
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

  var editDlg = document.getElementById('machine-edit-dialog');
  if (editDlg) {
    var editForm = editDlg.querySelector('form');
    var editSaveBtn = editDlg.querySelector('[data-machine-edit-save]') || editDlg.querySelector('button.btn-primary');
    var nameInput = document.getElementById('m-name');
    var makerInput = document.getElementById('m-maker');
    var modelInput = document.getElementById('m-model');
    var noteInput = document.getElementById('m-note');

    function getInitial() {
      return {
        name: nameInput ? nameInput.defaultValue : '',
        maker: makerInput ? makerInput.defaultValue : '',
        model: modelInput ? modelInput.defaultValue : '',
        note: noteInput ? noteInput.defaultValue : ''
      };
    }
    var initial = getInitial();

    function syncEditSave() {
      if (!editSaveBtn) return;
      var curName = (nameInput ? nameInput.value : '').trim();
      var curMaker = (makerInput ? makerInput.value : '').trim();
      var curModel = (modelInput ? modelInput.value : '').trim();
      var curNote = (noteInput ? noteInput.value : '').trim();

      var initName = (initial.name || '').trim();
      var initMaker = (initial.maker || '').trim();
      var initModel = (initial.model || '').trim();
      var initNote = (initial.note || '').trim();

      var isDirty = curName !== initName ||
                    curMaker !== initMaker ||
                    curModel !== initModel ||
                    curNote !== initNote;
      editSaveBtn.disabled = !isDirty;
    }

    if (editForm) {
      editForm.addEventListener('input', syncEditSave);
      editForm.addEventListener('change', syncEditSave);
      editForm.addEventListener('submit', function(ev) {
        syncEditSave();
        if (editSaveBtn && editSaveBtn.disabled) {
          ev.preventDefault();
        }
      });
    }

    var editOpenBtn = document.querySelector('[data-machine-edit-open]');
    if (editOpenBtn) {
      editOpenBtn.addEventListener('click', function() {
        if (editForm && typeof editForm.reset === 'function') {
          editForm.reset();
        }
        syncEditSave();
      });
    }

    syncEditSave();
  }
  var retry = document.querySelector('[data-events-retry]');
  if (retry) {
    retry.addEventListener('click', function() {
      window.location.reload();
    });
  }
})();
