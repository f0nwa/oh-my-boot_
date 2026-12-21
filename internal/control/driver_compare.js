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
      wrap.appendChild(document.createTextNode(tr('дубликат', 'duplicate')));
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
    if (state.mode !== 'dups' || !canDelete) return;
    var keys = Object.keys(state.selected);
    if (keys.length === 0) {
      footSummaryEl.textContent = tr(
        'Отметьте ненужные копии или нажмите «Выбрать старые».',
        'Select redundant copies or click “Select older”.'
      );
      return;
    }
    var totalBytes = 0;
    var folderCnt = 0, subCnt = 0, fileCnt = 0, pkgCnt = 0;
    var labels = [];
    keys.forEach(function (k) {
      var sel = state.selected[k];
      if (!sel || !sel.item) return;
      var it = sel.item;
      totalBytes += (it.delete_size_bytes || it.size_bytes || 0);
      if (it.scope === 'os' && sel.mode === 'folder') folderCnt++;
      else if (it.scope === 'os' && it.delete_kind === 'dir') subCnt++;
      else if (it.scope === 'os') fileCnt++;
      else pkgCnt++;
      labels.push(targetDisplayPath(sel.mode, it));
    });

    var noun;
    if (folderCnt === keys.length) noun = tr(folderCnt + ' папок', folderCnt + ' folders');
    else if (subCnt === keys.length) noun = tr(subCnt + ' подпапок драйверов', subCnt + ' driver subfolders');
    else if (fileCnt === keys.length) noun = tr(fileCnt + ' INF-файлов', fileCnt + ' INF files');
    else if (pkgCnt === keys.length) noun = tr(pkgCnt + ' пакетов WinPE', pkgCnt + ' WinPE packages');
    else noun = tr(keys.length + ' объектов', keys.length + ' items');

    footSummaryEl.appendChild(document.createTextNode(tr('К удалению: ', 'To delete: ')));
    var st = document.createElement('strong');
    st.textContent = noun;
    footSummaryEl.appendChild(st);
    if (totalBytes > 0) {
      footSummaryEl.appendChild(document.createTextNode(' (' + fmtSize(totalBytes) + ')'));
    }
    if (labels.length > 0) {
      footSummaryEl.appendChild(document.createTextNode(' — '));
      var shown = labels.slice(0, 3);
      shown.forEach(function (lbl, idx) {
        if (idx > 0) footSummaryEl.appendChild(document.createTextNode(', '));
        var sp = document.createElement('span');
        sp.className = 'mono';
        sp.textContent = lbl;
        footSummaryEl.appendChild(sp);
      });
      if (labels.length > 3) {
        footSummaryEl.appendChild(document.createTextNode(tr(' и ещё ' + (labels.length - 3), ' and ' + (labels.length - 3) + ' more')));
      }
    }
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
    if (pair.isFolderDup) {
      h0Strong.textContent = tr('Полный дубликат папки', 'Exact folder duplicate');
    } else {
      h0Strong.textContent = tr('Совпавшие драйверы (' + pair.groups.length + ')', 'Matching drivers (' + pair.groups.length + ')');
    }
    h0.appendChild(h0Strong);
    var h0Sub = document.createElement('span');
    h0Sub.className = 'dc-pair-folder-sub';
    if (pair.isFolderDup) {
      var cntInf = pair.left.inf_count || 0;
      h0Sub.textContent = cntInf > 0 ? tr('Идентичны все ' + cntInf + ' INF', 'All ' + cntInf + ' INFs match') : tr('Одинаковое содержимое', 'Identical contents');
    } else if (pair.hasSHA && pair.hasHWID) {
      h0Sub.textContent = tr('SHA-256 и разные версии', 'SHA-256 & versions');
    } else if (pair.hasHWID) {
      h0Sub.textContent = tr('Разные версии · Hardware ID', 'Different versions · Hardware ID');
    } else {
      h0Sub.textContent = tr('Одинаковый SHA-256', 'Exact SHA-256');
    }
    h0.appendChild(h0Sub);
    banner.appendChild(h0);

    var showPackName = pair.left.pack_id !== pair.right.pack_id || state.packID === 0;
    function makeFolderHeader(side, otherSideLabel) {
      var cell = document.createElement('div');
      cell.className = 'dc-pair-cell-h';
      var top = document.createElement('div');
      top.className = 'dc-pair-folder-name';
      var nameWrap = document.createElement('span');
      if (showPackName && side.pack_id) {
        var a = document.createElement('a');
        a.href = '/drivers/os/' + side.pack_id;
        a.textContent = side.pack_title;
        nameWrap.appendChild(a);
        nameWrap.appendChild(document.createTextNode(' / '));
      }
      nameWrap.appendChild(document.createTextNode(side.entry_name || '—'));
      top.appendChild(nameWrap);
      var metaChip = document.createElement('span');
      metaChip.className = 'chip';
      metaChip.textContent = (side.inf_count || 0) + ' INF · ' + fmtSize(side.size_bytes);
      top.appendChild(metaChip);
      cell.appendChild(top);

      var sub = document.createElement('div');
      sub.className = 'dc-pair-folder-sub';
      var uniq = side.unique_infs || [];
      if (pair.isFolderDup) {
        sub.textContent = tr('Удаляется вся папка целиком', 'Deletes the entire folder');
      } else if (uniq.length > 0) {
        sub.appendChild(document.createTextNode(tr('Уникальные: ', 'Unique: ')));
        var uStrong = document.createElement('strong');
        uStrong.className = 'mono';
        uStrong.textContent = formatNameList(uniq, 4);
        uStrong.title = uniq.join('\n');
        sub.appendChild(uStrong);
        sub.appendChild(document.createTextNode(tr(' (не затронутся)', ' (untouched)')));
      } else {
        sub.textContent = tr('Уникальных нет — все драйверы есть в папке ' + otherSideLabel, 'No unique INFs — all drivers exist on the ' + otherSideLabel);
      }
      cell.appendChild(sub);
      return cell;
    }

    banner.appendChild(makeFolderHeader(pair.left, tr('справа', 'right')));
    banner.appendChild(makeFolderHeader(pair.right, tr('слева', 'left')));
    card.appendChild(banner);

    var tbl = document.createElement('table');
    tbl.className = 'dc-pair-table';
    tbl.innerHTML = '<colgroup><col class="dc-pair-col-inf"><col><col></colgroup>';
    var tbody = document.createElement('tbody');

    var reasonsSeen = {};
    pair.groups.forEach(function (entry) {
      var g = entry.group;
      var leftIt = entry.left;
      var rightIt = entry.right;
      var delMode = groupDeleteMode(g, leftIt);
      if (leftIt.age_reason && leftIt.age_reason !== 'same') reasonsSeen[leftIt.age_reason] = true;
      if (rightIt.age_reason && rightIt.age_reason !== 'same') reasonsSeen[rightIt.age_reason] = true;

      var trEl = document.createElement('tr');
      var tdInf = document.createElement('td');
      var infName = document.createElement('div');
      infName.className = 'dc-pair-inf-name';
      if (g.kind === 'folder_duplicate') {
        var names = leftIt.inf_names || [];
        infName.textContent = names.length > 1
          ? names.length + ' INF: ' + formatNameList(names, 3)
          : (leftIt.inf_path ? leftIt.inf_path.split('/').pop() : '—');
        if (names.length) infName.title = names.join('\n');
      } else {
        infName.textContent = leftIt.inf_path ? leftIt.inf_path.split('/').pop() : '—';
        infName.title = leftIt.inf_path || '';
      }
      tdInf.appendChild(infName);

      var infSub = document.createElement('div');
      infSub.className = 'dc-pair-inf-sub';
      if (g.label) {
        var clsSp = document.createElement('span');
        clsSp.textContent = g.label.split(' · ')[0];
        clsSp.title = g.label;
        infSub.appendChild(clsSp);
      }
      if ((g.kind === 'sha256' || g.kind === 'folder_duplicate') && g.key) {
        infSub.appendChild(makeSHAChip(g.key));
      } else if (g.key) {
        var hwSp = document.createElement('span');
        hwSp.className = 'mono';
        hwSp.textContent = g.key + (g.extra_keys > 0 ? ' +' + g.extra_keys : '');
        hwSp.title = g.key;
        infSub.appendChild(hwSp);
      }
      tdInf.appendChild(infSub);
      trEl.appendChild(tdInf);

      function makeSideCell(it) {
        var td = document.createElement('td');
        var k = itemKey(g, it);
        var wrap = document.createElement(canDelete ? 'label' : 'div');
        wrap.className = 'dc-side-opt' + (canDelete ? '' : ' is-readonly') + (state.selected[k] ? ' is-picked' : '');
        if (canDelete) {
          var cb = document.createElement('input');
          cb.type = 'checkbox';
          cb.disabled = !it.can_delete;
          if (!it.can_delete && it.delete_reason) cb.title = it.delete_reason;
          cb.checked = !!state.selected[k];
          cb.addEventListener('change', function () {
            if (cb.checked) state.selected[k] = { mode: delMode, item: it };
            else delete state.selected[k];
            wrap.classList.toggle('is-picked', cb.checked);
            syncButtons();
          });
          wrap.appendChild(cb);
        }
        var body = document.createElement('div');
        body.className = 'dc-side-opt-body';
        var top = document.createElement('div');
        top.className = 'dc-side-opt-top';
        var pathEl = document.createElement('span');
        pathEl.className = 'dc-side-opt-path';
        if (delMode === 'folder') {
          pathEl.textContent = (it.entry_name || '') + '/';
        } else if (it.delete_kind === 'dir') {
          pathEl.textContent = trimEntryPrefix(it.entry_name, it.delete_target || '') + '/';
          pathEl.title = (it.delete_target || '') + '/';
        } else {
          pathEl.textContent = tr('только ', 'only ') + (it.inf_path ? it.inf_path.split('/').pop() : '');
          pathEl.title = it.delete_target || it.inf_path || '';
        }
        top.appendChild(pathEl);
        top.appendChild(makeStatusInline(it));
        body.appendChild(top);

        var meta = document.createElement('div');
        meta.className = 'dc-side-opt-meta';
        var parts = [];
        if (g.kind === 'hardware_id') {
          parts.push('DriverVer ' + fmtISO(it.driver_date) + (it.driver_version ? ' (' + it.driver_version + ')' : ''));
          parts.push(tr('файл ', 'file ') + fmtDateTime(it.file_mtime));
        } else {
          parts.push(tr('файл ', 'file ') + fmtDateTime(it.file_mtime));
          if (it.driver_date) parts.push('DriverVer ' + fmtISO(it.driver_date));
        }
        var fCnt = fmtFiles(it.delete_file_count || it.folder_file_count || 1);
        if (fCnt) parts.push(fCnt);
        var sz = fmtSize(it.delete_size_bytes || it.size_bytes);
        if (sz && sz !== '—') parts.push(sz);
        meta.textContent = parts.join(' · ');
        body.appendChild(meta);

        wrap.appendChild(body);
        td.appendChild(wrap);
        return td;
      }

      trEl.appendChild(makeSideCell(leftIt));
      trEl.appendChild(makeSideCell(rightIt));
      tbody.appendChild(trEl);
    });

    tbl.appendChild(tbody);
    card.appendChild(tbl);

    var foot = document.createElement('div');
    foot.className = 'dc-pair-foot';
    var footL = document.createElement('span');
    footL.textContent = pair.isFolderDup
      ? tr('Отметьте лишнюю копию — удалится выбранная папка целиком', 'Select the redundant copy — the entire selected folder will be deleted')
      : tr('Отметьте ненужные копии — удалятся только выбранные подпапки драйверов', 'Select redundant copies — only the selected driver subfolders will be deleted');
    foot.appendChild(footL);

    var reasonKeys = Object.keys(reasonsSeen);
    if (reasonKeys.length > 0) {
      var footR = document.createElement('span');
      footR.textContent = tr('Сравнение ', 'Compared ') + reasonKeys.map(ageReasonLabel).filter(Boolean).join(', ');
      foot.appendChild(footR);
    }
    card.appendChild(foot);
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
        cb.disabled = !it.can_delete;
        if (!it.can_delete && it.delete_reason) cb.title = it.delete_reason;
        cb.checked = !!state.selected[k];
        cb.addEventListener('change', function () {
          if (cb.checked) state.selected[k] = { mode: delMode, item: it };
          else delete state.selected[k];
          trEl.classList.toggle('is-checked', cb.checked);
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
        'Совпадений: ' + (s.total_groups || 0) + ' (SHA-256: ' + (s.sha_groups || 0) + ', Hardware ID: ' + (s.hwid_groups || 0) + ') · всего INF: ' + (s.total_entries || 0),
        'Matches: ' + (s.total_groups || 0) + ' (SHA-256: ' + (s.sha_groups || 0) + ', Hardware ID: ' + (s.hwid_groups || 0) + ') · total INFs: ' + (s.total_entries || 0)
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
    (state.data.groups || []).forEach(function (g) {
      var delMode = groupDeleteMode(g, g.items && g.items[0]);
      (g.items || []).forEach(function (it) {
        if (!it.can_delete) return;
        var match = wantOld ? (it.age_status === 'older' || it.age_status === 'same') : (it.age_status === 'newest');
        if (match) state.selected[itemKey(g, it)] = { mode: delMode, item: it };
      });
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
      var body = new URLSearchParams();
      body.set('csrf', csrf);
      body.set('items', JSON.stringify(items));
      fetch('/drivers/compare/delete', {
        method: 'POST',
        headers: { 'Content-Type': 'application/x-www-form-urlencoded;charset=UTF-8' },
        body: body.toString()
      })
        .then(function (r) { return r.json().then(function (d) { if (!r.ok) throw new Error(d.error || ('HTTP ' + r.status)); return d; }); })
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
  var pageBtn = document.querySelector('#driver-page-actions [data-driver-compare-open]');
  if (pageBtn) {
    var initScope = pageBtn.dataset.compareScope || 'all';
    fetch('/drivers/compare?scope=' + encodeURIComponent(initScope), { headers: { 'Accept': 'application/json' } })
      .then(function (r) { return r.ok ? r.json() : null; })
      .then(function (data) {
        var cnt = data && data.summary ? (data.summary.total_groups || 0) : 0;
        if (cnt > 0) {
          pageBtn.classList.add('btn-has-dups');
          pageBtn.textContent = pageBtn.textContent.trim() + ' · ' + cnt;
        }
      })
      .catch(function () {});
  }
})();
