(function () {
  var dlg = document.getElementById('driver-compare-dialog');
  if (!dlg) return;

  var en = (document.documentElement.lang || '').toLowerCase().indexOf('en') === 0;
  var canDelete = dlg.dataset.canDelete === '1';
  var csrf = dlg.dataset.csrf || '';

  var modeBtns = dlg.querySelectorAll('[data-dc-mode]');
  var scopeSel = dlg.querySelector('[data-dc-scope]');
  var searchInp = dlg.querySelector('[data-dc-search]');
  var pickOldBtn = dlg.querySelector('[data-dc-pick-old]');
  var pickNewBtn = dlg.querySelector('[data-dc-pick-new]');
  var pickNoneBtn = dlg.querySelector('[data-dc-pick-none]');
  var delBtn = dlg.querySelector('[data-dc-delete]');
  var dupTools = dlg.querySelector('[data-dc-dup-tools]');
  var footSummaryEl = dlg.querySelector('[data-dc-foot-summary]');
  var bodyEl = dlg.querySelector('[data-dc-body]');
  var statusEl = dlg.querySelector('[data-dc-status]');
  var summaryEl = dlg.querySelector('[data-dc-summary]');

  var state = {
    mode: 'dups', // 'dups' | 'search'
    scope: 'all',
    packID: 0,
    data: null,
    selected: {},
    deletedAny: false
  };

  function tr(ru, enText) { return en ? enText : ru; }

  function fmtISO(iso) {
    if (!iso) return '—';
    var m = /^(\d{4})-(\d{2})-(\d{2})/.exec(iso);
    if (!m) return iso;
    return m[3] + '.' + m[2] + '.' + m[1];
  }

  function fmtDateTime(iso) {
    if (!iso) return '—';
    var d = new Date(iso);
    if (isNaN(d.getTime()) || d.getFullYear() < 1980) return '—';
    var dd = String(d.getDate()).padStart(2, '0');
    var mm = String(d.getMonth() + 1).padStart(2, '0');
    return dd + '.' + mm + '.' + d.getFullYear();
  }

  function fmtSize(n) {
    if (!n || n <= 0) return '—';
    var u = en ? ['B', 'KiB', 'MiB', 'GiB'] : ['Б', 'КиБ', 'МиБ', 'ГиБ'];
    var v = n, i = 0;
    while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
    return (i === 0 ? String(Math.round(v)) : v.toFixed(1)) + ' ' + u[i];
  }

  function fmtFiles(n) {
    if (!n || n <= 0) return '';
    if (en) return n === 1 ? '1 file' : n + ' files';
    var mod10 = n % 10, mod100 = n % 100;
    if (mod10 === 1 && mod100 !== 11) return n + ' файл';
    if (mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14)) return n + ' файла';
    return n + ' файлов';
  }

  function makeSHAChip(sha) {
    if (typeof window !== 'undefined' && typeof window.ombCreateSHAChip === 'function') {
      return window.ombCreateSHAChip(sha);
    }
    var sp = document.createElement('span');
    sp.className = 'mono';
    sp.textContent = shortSHA(sha);
    sp.title = sha || '';
    return sp;
  }

  function shortSHA(s) {
    if (!s) return '—';
    return s.length > 8 ? s.slice(0, 4) + '…' + s.slice(-4) : s;
  }

  function groupDeleteMode(g, it) {
    if (g && g.delete_mode) return g.delete_mode;
    if (it && it.scope !== 'os') return 'winpe';
    if (g && g.kind === 'folder_duplicate') return 'folder';
    return 'inf';
  }

  function folderKey(it) {
    if (it.scope === 'os') return 'os:' + it.pack_id + ':' + (it.entry_name || '');
    return 'winpe:' + (it.pkg_sha256 || '');
  }

  function itemKey(g, it) {
    if (it.scope === 'os') {
      if (groupDeleteMode(g, it) === 'folder') {
        return 'os:folder:' + it.pack_id + ':' + it.entry_name;
      }
      return 'os:inf:' + it.pack_id + ':' + it.entry_name + ':' + (it.inf_path || '');
    }
    return 'winpe:' + it.pkg_sha256;
  }

  function trimEntryPrefix(entryName, p) {
    if (!p) return '';
    if (entryName && p.indexOf(entryName + '/') === 0) {
      return p.slice(entryName.length + 1);
    }
    return p;
  }

  function formatNameList(names, maxShow) {
    if (!names || !names.length) return '';
    var shown = names.slice(0, maxShow).join(', ');
    if (names.length > maxShow) shown += ' +' + (names.length - maxShow);
    return shown;
  }

  function makeStatusInline(it) {
    var wrap = document.createElement('span');
    var dot = document.createElement('span');
    if (it.age_status === 'newest') {
      wrap.className = 'dc-status-inline dc-status-ok';
      dot.className = 'dot dot-ok';
      wrap.appendChild(dot);
      wrap.appendChild(document.createTextNode(it.in_use ? tr('новее · используется', 'newer · in use') : tr('новее', 'newer')));
    } else if (it.age_status === 'older') {
      wrap.className = 'dc-status-inline dc-status-old';
      dot.className = 'dot dot-accent';
      wrap.appendChild(dot);
      wrap.appendChild(document.createTextNode(it.in_use ? tr('старее · используется', 'older · in use') : tr('старее', 'older')));
    } else {
      wrap.className = 'dc-status-inline dc-status-muted';
      dot.className = 'dot dot-off';
      wrap.appendChild(dot);
      wrap.appendChild(document.createTextNode(tr('копия', 'copy')));
    }
    return wrap;
  }

  function ageReasonLabel(reason) {
    if (reason === 'driver_ver') return tr('по DriverVer', 'by DriverVer');
    if (reason === 'file_mtime') return tr('по дате файла', 'by file date');
    if (reason === 'uploaded_at') return tr('по загрузке', 'by upload');
    return '';
  }

  function targetDisplayPath(mode, it) {
    if (it.scope === 'os' && mode === 'folder') {
      return (it.entry_name || '') + '/';
    }
    if (it.scope === 'os' && it.delete_kind === 'dir') {
      return (it.delete_target || it.inf_path || '') + '/';
    }
    if (it.scope === 'os') {
      return it.delete_target || it.inf_path || '';
    }
    return it.pack_title || '';
  }

  function renderFootSummary() {
    if (!footSummaryEl) return;
    footSummaryEl.innerHTML = '';
    footSummaryEl.title = '';
    if (state.mode !== 'dups' || !canDelete) return;
    var keys = Object.keys(state.selected);
    if (keys.length === 0) return;
    var totalBytes = 0;
    var labels = [];
    keys.forEach(function (k) {
      var sel = state.selected[k];
      if (!sel || !sel.item) return;
      var it = sel.item;
      totalBytes += (it.delete_size_bytes || it.size_bytes || 0);
      labels.push(targetDisplayPath(sel.mode, it));
    });
    footSummaryEl.appendChild(document.createTextNode(tr('Выбрано: ', 'Selected: ')));
    var st = document.createElement('strong');
    st.textContent = String(keys.length);
    footSummaryEl.appendChild(st);
    if (totalBytes > 0) {
      footSummaryEl.appendChild(document.createTextNode(' · ' + fmtSize(totalBytes)));
    }
    if (labels.length > 0) {
      footSummaryEl.title = labels.join('\n');
    }
  }

  function syncCheckboxes() {
    if (!bodyEl) return;
    bodyEl.querySelectorAll('input[type="checkbox"][data-dc-key]').forEach(function (cb) {
      var checked = !!state.selected[cb.dataset.dcKey];
      cb.checked = checked;
      var opt = cb.closest('.dc-side-opt');
      if (opt) opt.classList.toggle('is-picked', checked);
      var tr = cb.closest('tr');
      if (tr && !opt) tr.classList.toggle('is-checked', checked);
    });
  }

  function syncButtons() {
    var keys = Object.keys(state.selected);
    var cnt = keys.length;
    if (delBtn) {
      delBtn.hidden = state.mode !== 'dups';
      delBtn.disabled = cnt === 0;
      delBtn.textContent = tr('Удалить выбранные', 'Delete selected') + ' (' + cnt + ')';
    }
    if (pickNoneBtn) {
      pickNoneBtn.disabled = cnt === 0;
    }
    if (dupTools) dupTools.hidden = state.mode !== 'dups';
    modeBtns.forEach(function (b) {
      b.classList.toggle('is-active', b.dataset.dcMode === state.mode);
    });
    renderFootSummary();
  }

  function renderPairCard(pair) {
    var card = document.createElement('div');
    card.className = 'dc-pair-card';

    var banner = document.createElement('div');
    banner.className = 'dc-pair-banner';

    var h0 = document.createElement('div');
    h0.className = 'dc-pair-cell-h';
    var h0Strong = document.createElement('strong');
    h0Strong.textContent = pair.isFolderDup
      ? tr('Дубликат папки', 'Folder duplicate')
      : tr('Драйвер (' + pair.groups.length + ')', 'Driver (' + pair.groups.length + ')');
    h0.appendChild(h0Strong);
    banner.appendChild(h0);

    var showPackName = pair.left.pack_id !== pair.right.pack_id || state.packID === 0;
    function makeFolderHeader(side) {
      var cell = document.createElement('div');
      cell.className = 'dc-pair-cell-h';
      var top = document.createElement('div');
      top.className = 'dc-pair-folder-name';
      if (showPackName && side.pack_id) {
        var a = document.createElement('a');
        a.href = '/drivers/os/' + side.pack_id;
        a.textContent = side.pack_title;
        top.appendChild(a);
        top.appendChild(document.createTextNode(' / '));
      }
      top.appendChild(document.createTextNode(side.entry_name || '—'));
      cell.appendChild(top);
      return cell;
    }

    banner.appendChild(makeFolderHeader(pair.left));
    banner.appendChild(makeFolderHeader(pair.right));
    card.appendChild(banner);

    var tbl = document.createElement('table');
    tbl.className = 'dc-pair-table';
    tbl.innerHTML = '<colgroup><col class="dc-pair-col-inf"><col><col></colgroup>';
    var tbody = document.createElement('tbody');

    pair.groups.forEach(function (entry) {
      var g = entry.group;
      var leftIt = entry.left;
      var rightIt = entry.right;
      var delMode = groupDeleteMode(g, leftIt);

      var trEl = document.createElement('tr');
      var tdInf = document.createElement('td');
      var infRow = document.createElement('div');
      infRow.className = 'dc-pair-inf-row';
      var infName = document.createElement('span');
      infName.className = 'dc-pair-inf-name';
      if (g.kind === 'folder_duplicate') {
        var names = leftIt.inf_names || [];
        infName.textContent = names.length > 1
          ? names.length + ' INF: ' + formatNameList(names, 3)
          : (leftIt.inf_path ? leftIt.inf_path.split('/').pop() : '—');
        if (names.length) infName.title = names.join('\n');
      } else {
        infName.textContent = leftIt.inf_path ? leftIt.inf_path.split('/').pop() : '—';
        var tipParts = [];
        if (g.label) tipParts.push(g.label);
        if (g.key) tipParts.push(g.key);
        infName.title = tipParts.join(' · ');
      }
      infRow.appendChild(infName);

      if ((g.kind === 'sha256' || g.kind === 'folder_duplicate') && g.key) {
        infRow.appendChild(makeSHAChip(g.key));
        tdInf.appendChild(infRow);
      } else {
        tdInf.appendChild(infRow);
        if (g.kind === 'hardware_id' && g.key) {
          var infSub = document.createElement('div');
          infSub.className = 'dc-pair-inf-sub mono';
          infSub.textContent = g.key + (g.extra_keys > 0 ? ' +' + g.extra_keys : '');
          infSub.title = g.key;
          tdInf.appendChild(infSub);
        }
      }
      trEl.appendChild(tdInf);

      function makeSideCell(it, otherIt) {
        var td = document.createElement('td');
        var k = itemKey(g, it);
        var otherK = otherIt ? itemKey(g, otherIt) : '';
        var wrap = document.createElement(canDelete ? 'label' : 'div');
        wrap.className = 'dc-side-opt' + (canDelete ? '' : ' is-readonly') + (state.selected[k] ? ' is-picked' : '');
        var tipLines = [targetDisplayPath(delMode, it)];
        if (it.driver_date || it.driver_version) {
          tipLines.push('DriverVer: ' + fmtISO(it.driver_date) + (it.driver_version ? ' (' + it.driver_version + ')' : ''));
        }
        var fCnt = fmtFiles(it.delete_file_count || it.folder_file_count || 1);
        if (fCnt) tipLines.push(fCnt);
        wrap.title = tipLines.join(' · ');

        if (canDelete) {
          var cb = document.createElement('input');
          cb.type = 'checkbox';
          cb.dataset.dcKey = k;
          cb.disabled = !it.can_delete;
          if (!it.can_delete && it.delete_reason) cb.title = it.delete_reason;
          cb.checked = !!state.selected[k];
          cb.addEventListener('change', function () {
            if (cb.checked) {
              state.selected[k] = { mode: delMode, item: it };
              if (otherK && otherK !== k) delete state.selected[otherK];
            } else {
              delete state.selected[k];
            }
            syncCheckboxes();
            syncButtons();
          });
          wrap.appendChild(cb);
        }

        var main = document.createElement('div');
        main.className = 'dc-side-opt-main';
        var primary = document.createElement('span');
        primary.className = 'dc-side-opt-primary mono';
        var sz = fmtSize(it.delete_size_bytes || it.size_bytes);
        if (g.kind === 'hardware_id' || it.age_reason === 'driver_ver') {
          primary.textContent = fmtISO(it.driver_date);
          if (it.driver_version) {
            var vSp = document.createElement('span');
            vSp.className = 'dc-side-opt-dim';
            vSp.textContent = ' · ' + it.driver_version;
            primary.appendChild(vSp);
          }
        } else {
          primary.textContent = fmtDateTime(it.file_mtime);
          if (sz && sz !== '—') {
            var sSp = document.createElement('span');
            sSp.className = 'dc-side-opt-dim';
            sSp.textContent = ' · ' + sz;
            primary.appendChild(sSp);
          }
          if (delMode === 'inf' && it.delete_kind === 'file') {
            var fSp = document.createElement('span');
            fSp.className = 'dc-side-opt-dim';
            fSp.textContent = tr(' · только .inf', ' · .inf only');
            primary.appendChild(fSp);
          }
        }
        main.appendChild(primary);
        main.appendChild(makeStatusInline(it));
        wrap.appendChild(main);
        td.appendChild(wrap);
        return td;
      }

      trEl.appendChild(makeSideCell(leftIt, rightIt));
      trEl.appendChild(makeSideCell(rightIt, leftIt));
      tbody.appendChild(trEl);
    });

    tbl.appendChild(tbody);
    card.appendChild(tbl);
    return card;
  }

  function renderFallbackGroup(g) {
    var delMode = groupDeleteMode(g, g.items && g.items[0]);
    var card = document.createElement('div');
    card.className = 'dc-group';
    var head = document.createElement('div');
    head.className = 'dc-group-head';
    var title = document.createElement('div');
    title.className = 'dc-group-title';
    var kindChip = document.createElement('span');
    var infCnt = (g.items && g.items[0] && g.items[0].inf_count) || 0;
    if (g.kind === 'folder_duplicate') {
      kindChip.className = 'chip chip-bad';
      kindChip.textContent = tr('Полный дубликат папки', 'Exact folder duplicate') + (infCnt > 1 ? ' · ' + infCnt + ' INF' : '');
    } else if (g.kind === 'sha256') {
      kindChip.className = 'chip chip-bad';
      kindChip.textContent = tr('Одинаковый INF · SHA-256', 'Exact INF · SHA-256');
    } else {
      kindChip.className = 'chip chip-accent';
      kindChip.textContent = tr('Разные версии · Hardware ID', 'Different versions · Hardware ID');
    }
    title.appendChild(kindChip);
    if ((g.kind === 'sha256' || g.kind === 'folder_duplicate') && g.key) {
      title.appendChild(makeSHAChip(g.key));
    } else if (g.key) {
      var keyEl = document.createElement('span');
      keyEl.className = 'mono';
      keyEl.textContent = g.key;
      keyEl.title = g.key;
      title.appendChild(keyEl);
    }
    if (g.extra_keys > 0) {
      var ex = document.createElement('span');
      ex.className = 'chip mono';
      ex.textContent = '+' + g.extra_keys;
      title.appendChild(ex);
    }
    if (g.label) {
      var lbl = document.createElement('span');
      lbl.className = 'muted';
      lbl.textContent = g.label;
      title.appendChild(lbl);
    }
    head.appendChild(title);
    var scChip = document.createElement('span');
    scChip.className = 'chip';
    scChip.textContent = g.scope === 'os' ? tr('Драйверы ОС', 'OS drivers') : 'WinPE';
    head.appendChild(scChip);
    card.appendChild(head);

    var wrap = document.createElement('div');
    wrap.className = 'table-wrap dc-table-wrap';
    var tbl = document.createElement('table');
    tbl.className = 'lib-table dc-table';
    tbl.innerHTML = '<thead><tr>' +
      (canDelete ? '<th class="col-check"></th>' : '') +
      '<th>' + tr('Пакет / папка', 'Pack / folder') + '</th>' +
      '<th>' + tr('Драйвер и что удалится', 'Driver & delete target') + '</th>' +
      '<th class="col-mid">' + tr('Версия (DriverVer)', 'DriverVer') + '</th>' +
      '<th class="col-mid">' + tr('Дата файла', 'File date') + '</th>' +
      '<th class="col-mid">' + tr('Статус', 'Status') + '</th>' +
      '</tr></thead>';
    var tbody = document.createElement('tbody');
    (g.items || []).forEach(function (it) {
      var k = itemKey(g, it);
      var trEl = document.createElement('tr');
      if (state.selected[k]) trEl.classList.add('is-checked');
      if (canDelete) {
        var tdC = document.createElement('td');
        tdC.className = 'col-check';
        var cb = document.createElement('input');
        cb.type = 'checkbox';
        cb.dataset.dcKey = k;
        cb.disabled = !it.can_delete;
        if (!it.can_delete && it.delete_reason) cb.title = it.delete_reason;
        cb.checked = !!state.selected[k];
        cb.addEventListener('change', function () {
          if (cb.checked) state.selected[k] = { mode: delMode, item: it };
          else delete state.selected[k];
          syncCheckboxes();
          syncButtons();
        });
        tdC.appendChild(cb);
        trEl.appendChild(tdC);
      }

      var tdP = document.createElement('td');
      if (it.scope === 'os' && it.pack_id) {
        var a = document.createElement('a');
        a.href = '/drivers/os/' + it.pack_id;
        a.textContent = it.pack_title;
        tdP.appendChild(a);
      } else {
        var st = document.createElement('strong');
        st.textContent = it.pack_title;
        tdP.appendChild(st);
      }
      if (it.entry_name) {
        var sm = document.createElement('small');
        sm.className = 'mono';
        sm.textContent = it.entry_name + (it.inf_count > 0 ? ' (' + it.inf_count + ' INF)' : '');
        tdP.appendChild(sm);
      }
      trEl.appendChild(tdP);

      var tdI = document.createElement('td');
      var infSpan = document.createElement('span');
      infSpan.className = 'mono';
      infSpan.textContent = it.inf_path ? it.inf_path.split('/').pop() : '—';
      infSpan.title = it.inf_path || '';
      tdI.appendChild(infSpan);
      var shaVal = g.kind === 'folder_duplicate' ? it.content_sha256 : (it.inf_sha256 || it.content_sha256);
      var shaSm = document.createElement('small');
      shaSm.className = 'dc-sha-meta mono';
      if (shaVal) shaSm.appendChild(makeSHAChip(shaVal));
      var sepSz = document.createElement('span');
      sepSz.textContent = (shaVal ? '· ' : '') + fmtSize(it.delete_size_bytes || it.size_bytes);
      shaSm.appendChild(sepSz);
      tdI.appendChild(shaSm);
      trEl.appendChild(tdI);

      var tdV = document.createElement('td');
      tdV.className = 'col-mid nowrap';
      var dStrong = document.createElement('span');
      dStrong.textContent = fmtISO(it.driver_date);
      tdV.appendChild(dStrong);
      if (it.driver_version) {
        var vSm = document.createElement('small');
        vSm.className = 'mono';
        vSm.textContent = it.driver_version;
        tdV.appendChild(vSm);
      }
      trEl.appendChild(tdV);

      var tdM = document.createElement('td');
      tdM.className = 'col-mid mono nowrap';
      tdM.textContent = fmtDateTime(it.file_mtime);
      trEl.appendChild(tdM);

      var tdS = document.createElement('td');
      tdS.className = 'col-mid nowrap';
      tdS.appendChild(makeStatusInline(it));
      var rLbl = ageReasonLabel(it.age_reason);
      if (rLbl) {
        var rSm = document.createElement('small');
        rSm.textContent = rLbl;
        tdS.appendChild(rSm);
      }
      trEl.appendChild(tdS);
      tbody.appendChild(trEl);
    });
    tbl.appendChild(tbody);
    wrap.appendChild(tbl);
    card.appendChild(wrap);
    return card;
  }

  function render() {
    syncButtons();
    if (!state.data || !bodyEl) return;
    bodyEl.innerHTML = '';

    var q = (searchInp ? searchInp.value : '').trim().toLowerCase();
    var tokens = q ? q.split(/\s+/).filter(Boolean) : [];

    if (summaryEl) {
      var s = state.data.summary || {};
      summaryEl.textContent = tr(
        'Совпадений: ' + (s.total_groups || 0),
        'Matches: ' + (s.total_groups || 0)
      );
    }

    if (state.mode === 'dups') {
      var groups = (state.data.groups || []).filter(function (g) {
        if (!tokens.length) return true;
        var hay = (g.key + ' ' + (g.label || '') + ' ' + (g.items || []).map(function (it) {
          return [it.pack_title, it.entry_name, it.inf_path, it.inf_sha256, it.content_sha256, it.driver_date, it.driver_version, (it.hardware_ids || []).join(' ')].join(' ');
        }).join(' ')).toLowerCase();
        return tokens.every(function (t) { return hay.indexOf(t) !== -1; });
      });
      if (groups.length === 0) {
        var empty = document.createElement('p');
        empty.className = 'muted';
        empty.textContent = tokens.length
          ? tr('По запросу совпадений не найдено.', 'No matches found for this query.')
          : tr('Дубликатов и перекрытий по Hardware ID не найдено.', 'No duplicates or Hardware ID overlaps found.');
        bodyEl.appendChild(empty);
        return;
      }

      // Group 2-folder OS matches into clean side-by-side pair cards; keep 3+/same-folder/WinPE as fallback groups.
      var pairMap = {};
      var pairOrder = [];
      var fallbackGroups = [];
      groups.forEach(function (g) {
        var items = g.items || [];
        if (g.scope === 'os' && items.length === 2 && folderKey(items[0]) !== folderKey(items[1])) {
          var k0 = folderKey(items[0]);
          var k1 = folderKey(items[1]);
          var isFolderDup = g.kind === 'folder_duplicate';
          var pairKey = (isFolderDup ? 'f|' : 'i|') + (k0 < k1 ? k0 + '|' + k1 : k1 + '|' + k0);
          var pair = pairMap[pairKey];
          if (!pair) {
            pair = {
              leftKey: k0,
              rightKey: k1,
              left: items[0],
              right: items[1],
              isFolderDup: isFolderDup,
              hasSHA: false,
              hasHWID: false,
              groups: []
            };
            pairMap[pairKey] = pair;
            pairOrder.push(pair);
          }
          var leftIt = folderKey(items[0]) === pair.leftKey ? items[0] : items[1];
          var rightIt = folderKey(items[0]) === pair.leftKey ? items[1] : items[0];
          if (g.kind === 'sha256') pair.hasSHA = true;
          if (g.kind === 'hardware_id') pair.hasHWID = true;
          pair.groups.push({ group: g, left: leftIt, right: rightIt });
        } else {
          fallbackGroups.push(g);
        }
      });

      pairOrder.forEach(function (pair) {
        bodyEl.appendChild(renderPairCard(pair));
      });
      fallbackGroups.forEach(function (g) {
        bodyEl.appendChild(renderFallbackGroup(g));
      });
      return;
    }

    // Search mode across all INFs
    var entries = (state.data.entries || []).filter(function (e) {
      if (!tokens.length) return true;
      var hay = [
        e.pack_title, e.pack_slug, e.entry_name, e.inf_path,
        e.inf_sha256, e.content_sha256, e.pkg_sha256,
        e.class, e.provider, e.driver_date, e.driver_version,
        (e.hardware_ids || []).join(' ')
      ].join(' ').toLowerCase();
      return tokens.every(function (t) { return hay.indexOf(t) !== -1; });
    });
    if (entries.length === 0) {
      var noRes = document.createElement('p');
      noRes.className = 'muted';
      noRes.textContent = tr('Ничего не найдено.', 'Nothing found.');
      bodyEl.appendChild(noRes);
      return;
    }
    var sw = document.createElement('div');
    sw.className = 'table-wrap dc-table-wrap';
    var stbl = document.createElement('table');
    stbl.className = 'lib-table dc-table';
    stbl.innerHTML = '<thead><tr>' +
      '<th>' + tr('Раздел', 'Scope') + '</th>' +
      '<th>' + tr('Пакет / папка', 'Pack / folder') + '</th>' +
      '<th>INF / Hardware ID</th>' +
      '<th class="col-mid">' + tr('Версия (DriverVer)', 'DriverVer') + '</th>' +
      '<th class="col-mid">' + tr('Дата файла', 'File date') + '</th>' +
      '<th class="col-mid">SHA-256</th>' +
      '</tr></thead>';
    var stb = document.createElement('tbody');
    entries.slice(0, 200).forEach(function (it) {
      var trEl = document.createElement('tr');
      var tdSc = document.createElement('td');
      var sc = document.createElement('span');
      sc.className = 'chip';
      sc.textContent = it.scope === 'os' ? tr('ОС', 'OS') : 'WinPE';
      tdSc.appendChild(sc);
      trEl.appendChild(tdSc);

      var tdP = document.createElement('td');
      if (it.scope === 'os' && it.pack_id) {
        var a = document.createElement('a');
        a.href = '/drivers/os/' + it.pack_id;
        a.textContent = it.pack_title;
        tdP.appendChild(a);
      } else {
        var sName = document.createElement('strong');
        sName.textContent = it.pack_title;
        tdP.appendChild(sName);
      }
      if (it.entry_name) {
        var sm = document.createElement('small');
        sm.className = 'mono';
        sm.textContent = it.entry_name;
        tdP.appendChild(sm);
      }
      trEl.appendChild(tdP);

      var tdI = document.createElement('td');
      var infSp = document.createElement('span');
      infSp.className = 'mono';
      infSp.textContent = it.inf_path ? it.inf_path.split('/').pop() : '—';
      infSp.title = it.inf_path || '';
      tdI.appendChild(infSp);
      if (it.hardware_ids && it.hardware_ids.length) {
        var hwSm = document.createElement('small');
        hwSm.className = 'mono';
        hwSm.textContent = it.hardware_ids[0] + (it.hardware_ids.length > 1 ? ' (+' + (it.hardware_ids.length - 1) + ')' : '');
        hwSm.title = it.hardware_ids.join('\n');
        tdI.appendChild(hwSm);
      }
      trEl.appendChild(tdI);

      var tdV = document.createElement('td');
      tdV.className = 'col-mid nowrap';
      tdV.textContent = fmtISO(it.driver_date);
      if (it.driver_version) {
        var vSm = document.createElement('small');
        vSm.className = 'mono';
        vSm.textContent = it.driver_version;
        tdV.appendChild(vSm);
      }
      trEl.appendChild(tdV);

      var tdM = document.createElement('td');
      tdM.className = 'col-mid mono nowrap';
      tdM.textContent = fmtDateTime(it.file_mtime);
      trEl.appendChild(tdM);

      var tdH = document.createElement('td');
      tdH.className = 'col-mid';
      if (it.inf_sha256) {
        tdH.appendChild(makeSHAChip(it.inf_sha256));
      } else {
        tdH.className = 'col-mid mono muted nowrap';
        tdH.textContent = '—';
      }
      trEl.appendChild(tdH);

      stb.appendChild(trEl);
    });
    stbl.appendChild(stb);
    sw.appendChild(stbl);
    bodyEl.appendChild(sw);
  }

  function load() {
    state.selected = {};
    syncButtons();
    if (statusEl) {
      statusEl.hidden = false;
      statusEl.textContent = tr('Анализ драйверов…', 'Analyzing drivers…');
    }
    if (bodyEl) bodyEl.innerHTML = '';
    var params = new URLSearchParams();
    params.set('scope', state.scope);
    if (state.packID > 0) params.set('pack_id', String(state.packID));
    fetch('/drivers/compare?' + params.toString(), { headers: { 'Accept': 'application/json' } })
      .then(function (r) { if (!r.ok) throw new Error('HTTP ' + r.status); return r.json(); })
      .then(function (data) {
        state.data = data;
        if (statusEl) statusEl.hidden = true;
        render();
      })
      .catch(function (err) {
        if (statusEl) {
          statusEl.hidden = false;
          statusEl.textContent = tr('Не удалось загрузить сравнение: ', 'Failed to load comparison: ') + err.message;
        }
      });
  }

  document.addEventListener('click', function (e) {
    var openBtn = e.target.closest('[data-driver-compare-open]');
    if (openBtn) {
      e.preventDefault();
      state.scope = openBtn.dataset.compareScope || 'all';
      state.packID = parseInt(openBtn.dataset.comparePackId || '0', 10) || 0;
      state.mode = 'dups';
      if (scopeSel) scopeSel.value = state.packID > 0 ? 'pack' : state.scope;
      if (searchInp) searchInp.value = '';
      dlg.showModal();
      load();
      return;
    }
    var closeBtn = e.target.closest('[data-dc-close]');
    if (closeBtn) {
      dlg.close();
      if (state.deletedAny) window.location.reload();
    }
  });

  modeBtns.forEach(function (b) {
    b.addEventListener('click', function () {
      state.mode = b.dataset.dcMode;
      render();
    });
  });

  if (scopeSel) {
    scopeSel.addEventListener('change', function () {
      var v = scopeSel.value;
      if (v === 'pack') {
        state.scope = 'os';
        state.packID = parseInt(dlg.dataset.defaultPackId || '0', 10) || 0;
      } else {
        state.scope = v;
        state.packID = 0;
      }
      load();
    });
  }

  if (searchInp) {
    searchInp.addEventListener('input', function () { render(); });
  }

  function pickByAge(wantOld) {
    if (!state.data) return;
    state.selected = {};
    var groups = state.data.groups || [];
    groups.forEach(function (g) {
      var delMode = groupDeleteMode(g, g.items && g.items[0]);
      (g.items || []).forEach(function (it) {
        if (!it.can_delete) return;
        var match = wantOld ? (it.age_status === 'older' || it.age_status === 'same') : (it.age_status === 'newest');
        if (match) state.selected[itemKey(g, it)] = { mode: delMode, item: it };
      });
    });
    // Never select every copy in a group (e.g. both newer and older sides of a pair):
    // always keep at least one item unselected in each group.
    groups.forEach(function (g) {
      var items = g.items || [];
      if (items.length < 2) return;
      var allSelected = items.every(function (it) { return !!state.selected[itemKey(g, it)]; });
      if (!allSelected) return;
      var keep = wantOld ? items[0] : items[items.length - 1];
      delete state.selected[itemKey(g, keep)];
    });
    render();
  }

  if (pickOldBtn) pickOldBtn.addEventListener('click', function () { pickByAge(true); });
  if (pickNewBtn) pickNewBtn.addEventListener('click', function () { pickByAge(false); });
  if (pickNoneBtn) pickNoneBtn.addEventListener('click', function () { state.selected = {}; render(); });

  if (delBtn) {
    delBtn.addEventListener('click', function () {
      var items = Object.keys(state.selected).map(function (k) {
        var sel = state.selected[k];
        var it = sel.item;
        if (it.scope === 'os') {
          if (sel.mode === 'folder') {
            return { scope: 'os', delete_mode: 'folder', pack_id: it.pack_id, entry_name: it.entry_name };
          }
          return { scope: 'os', delete_mode: 'inf', pack_id: it.pack_id, entry_name: it.entry_name, inf_path: it.inf_path };
        }
        return { scope: 'winpe', pkg_sha256: it.pkg_sha256 };
      });
      if (!items.length) return;
      delBtn.disabled = true;
      fetch('/drivers/compare/delete', {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          'Accept': 'application/json',
          'X-CSRF-Token': csrf
        },
        body: JSON.stringify({ items: items })
      })
        .then(function (r) {
          return r.text().then(function (txt) {
            var d = null;
            try { d = txt ? JSON.parse(txt) : null; } catch (_) {}
            if (!r.ok) throw new Error((d && (d.error || d.detail)) || txt.trim() || ('HTTP ' + r.status));
            return d || {};
          });
        })
        .then(function (res) {
          if (res.deleted > 0) state.deletedAny = true;
          if (res.errors && res.errors.length && statusEl) {
            statusEl.hidden = false;
            statusEl.textContent = res.errors.join('; ');
          }
          load();
        })
        .catch(function (err) {
          if (statusEl) {
            statusEl.hidden = false;
            statusEl.textContent = err.message;
          }
          syncButtons();
        });
    });
  }
  function refreshHeaderCompareBadge() {
    var pageBtn = document.querySelector('#driver-page-actions [data-driver-compare-open], #drivers-header-menu [data-driver-compare-open]');
    if (!pageBtn) return;
    var initScope = pageBtn.dataset.compareScope || 'all';
    fetch('/drivers/compare?scope=' + encodeURIComponent(initScope), { headers: { 'Accept': 'application/json' } })
      .then(function (r) { return r.ok ? r.json() : null; })
      .then(function (data) {
        var cnt = data && data.summary ? (data.summary.total_groups || 0) : 0;
        var badge = pageBtn.querySelector('[data-driver-compare-badge]');
        var dot = document.querySelector('#driver-page-actions [data-drivers-menu-dup-dot]');
        if (badge) {
          badge.textContent = cnt > 0 ? String(cnt) : '';
          badge.hidden = cnt <= 0;
          pageBtn.classList.toggle('row-menu-item-accent', cnt > 0);
          if (dot) dot.hidden = cnt <= 0;
          return;
        }
        if (cnt > 0) {
          pageBtn.classList.add('btn-has-dups');
          if (pageBtn.textContent.indexOf(' · ') === -1) {
            pageBtn.textContent = pageBtn.textContent.trim() + ' · ' + cnt;
          }
        }
      })
      .catch(function () {});
  }
  refreshHeaderCompareBadge();
  document.addEventListener('omb:drivers-header-refreshed', refreshHeaderCompareBadge);
})();
