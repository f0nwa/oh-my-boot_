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
  setupDialog('[data-install-report-open]', 'machine-install-report-dialog');

  var reportDlg = document.getElementById('machine-install-report-dialog');
  if (reportDlg) {
    var reportTabs = reportDlg.querySelectorAll('[data-report-tab]');
    var reportPanels = reportDlg.querySelectorAll('[data-report-panel]');
    var activeTab = 'problems';

    function switchReportTab(target) {
      activeTab = target;
      reportTabs.forEach(function(t) {
        var active = t.getAttribute('data-report-tab') === target;
        t.classList.toggle('is-active', active);
        t.setAttribute('aria-selected', active ? 'true' : 'false');
      });
      reportPanels.forEach(function(panel) {
        panel.hidden = panel.getAttribute('data-report-panel') !== target;
      });
    }

    reportTabs.forEach(function(tab) {
      tab.addEventListener('click', function() {
        switchReportTab(tab.getAttribute('data-report-tab'));
      });
    });

    var historyItems = reportDlg.querySelectorAll('.install-report-history-item[data-report-id]');
    if (historyItems.length > 0) {
      var mac = reportDlg.getAttribute('data-mac') || '';
      var currentId = reportDlg.getAttribute('data-current-report-id') || '';
      var headingEl = reportDlg.querySelector('[data-report-heading]');
      var metaEl = reportDlg.querySelector('[data-report-meta]');
      var downloadEl = reportDlg.querySelector('[data-report-download]');
      var problemsCountEl = reportDlg.querySelector('[data-report-count="problems"]');
      var driversCountEl = reportDlg.querySelector('[data-report-count="drivers"]');
      var problemsPanel = reportDlg.querySelector('[data-report-panel="problems"]');
      var driversPanel = reportDlg.querySelector('[data-report-panel="drivers"]');
      var logPanel = reportDlg.querySelector('[data-report-panel="log"]');

      var i18n = {
        title: reportDlg.getAttribute('data-i18n-title') || 'OS installation report',
        problemsHint: reportDlg.getAttribute('data-i18n-problems-hint') || '',
        noProblems: reportDlg.getAttribute('data-i18n-no-problems') || '',
        noDrivers: reportDlg.getAttribute('data-i18n-no-drivers') || '',
        emptyLog: reportDlg.getAttribute('data-i18n-empty-log') || '',
        device: reportDlg.getAttribute('data-i18n-device') || 'Device',
        cls: reportDlg.getAttribute('data-i18n-class') || 'Class',
        status: reportDlg.getAttribute('data-i18n-status') || 'Status',
        provider: reportDlg.getAttribute('data-i18n-provider') || 'Provider',
        version: reportDlg.getAttribute('data-i18n-version') || 'Version',
        loading: reportDlg.getAttribute('data-i18n-loading') || 'Loading…',
        error: reportDlg.getAttribute('data-i18n-error') || 'Failed to load report.',
        retry: reportDlg.getAttribute('data-i18n-retry') || 'Retry'
      };

      var reportCache = {};
      var fetchCtrl = null;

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

      function renderDrivers(drivers) {
        driversPanel.replaceChildren();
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

      function renderLog(logText) {
        logPanel.replaceChildren();
        if (logText) {
          logPanel.appendChild(el('pre', 'install-report-log', logText));
        } else {
          logPanel.appendChild(el('pre', 'install-report-log muted', i18n.emptyLog));
        }
      }

      function renderPayload(data) {
        var detail = data.detail || {};
        var problems = Array.isArray(detail.problem_devices) ? detail.problem_devices : [];
        var drivers = Array.isArray(detail.drivers) ? detail.drivers : [];
        var logText = detail.setuperr_log || '';

        if (headingEl) {
          headingEl.textContent = data.hostname ? (i18n.title + ' · ' + data.hostname) : i18n.title;
        }
        if (metaEl) {
          var parts = [data.mac || mac];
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
        if (downloadEl && data.download_url) {
          downloadEl.setAttribute('href', data.download_url);
        }
        renderProblems(problems);
        renderDrivers(drivers);
        renderLog(logText);
        switchReportTab(activeTab);
      }

      function setActiveHistoryButton(id) {
        historyItems.forEach(function(item) {
          var active = item.getAttribute('data-report-id') === String(id);
          item.classList.toggle('is-active', active);
          if (active) item.setAttribute('aria-current', 'true');
          else item.removeAttribute('aria-current');
        });
      }

      function showLoading() {
        var target = reportDlg.querySelector('[data-report-panel="' + activeTab + '"]');
        if (target) {
          target.replaceChildren(el('p', 'muted', i18n.loading));
        }
      }

      function showError(id) {
        var target = reportDlg.querySelector('[data-report-panel="' + activeTab + '"]');
        if (!target) return;
        var box = el('div', 'install-report-error-box');
        box.appendChild(el('span', 'error', i18n.error));
        var retryBtn = el('button', 'btn btn-sm', i18n.retry);
        retryBtn.type = 'button';
        retryBtn.addEventListener('click', function() {
          loadReport(id, true);
        });
        box.appendChild(retryBtn);
        target.replaceChildren(box);
      }

      function loadReport(id, force) {
        var key = String(id);
        if (!force && key === currentId && reportCache[key]) {
          renderPayload(reportCache[key]);
          return;
        }
        setActiveHistoryButton(key);
        currentId = key;
        if (!force && reportCache[key]) {
          renderPayload(reportCache[key]);
          return;
        }
        if (fetchCtrl) {
          fetchCtrl.abort();
        }
        fetchCtrl = typeof AbortController === 'function' ? new AbortController() : null;
        showLoading();
        var url = '/events/machines/' + encodeURIComponent(mac) + '/install-reports/' + encodeURIComponent(key);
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
              renderPayload(data);
            }
          })
          .catch(function(err) {
            if (err && err.name === 'AbortError') return;
            if (currentId === key) {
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

      reportDlg.addEventListener('close', function() {
        if (fetchCtrl) {
          fetchCtrl.abort();
          fetchCtrl = null;
        }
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
