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
  var delBtn = dlg.querySelector('[data-dc-delete]');
  var dupTools = dlg.querySelector('[data-dc-dup-tools]');
  var dupHintEl = dlg.querySelector('[data-dc-hint]');
  var previewEl = dlg.querySelector('[data-dc-preview]');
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

  function itemKey(g, it) {
    if (it.scope === 'os') {
      if (groupDeleteMode(g, it) === 'folder') {
        return 'os:folder:' + it.pack_id + ':' + it.entry_name;
      }
      return 'os:inf:' + it.pack_id + ':' + it.entry_name + ':' + (it.inf_path || '');
    }
    return 'winpe:' + it.pkg_sha256;
  }

  function fmtFiles(n) {
    if (!n || n <= 0) return '';
    if (en) return n === 1 ? '1 file' : n + ' files';
    var mod10 = n % 10, mod100 = n % 100;
    if (mod10 === 1 && mod100 !== 11) return n + ' файл';
    if (mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14)) return n + ' файла';
    return n + ' файлов';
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

  function renderDeletePreview() {
    if (!previewEl) return;
    var keys = Object.keys(state.selected);
    if (state.mode !== 'dups' || keys.length === 0) {
      previewEl.hidden = true;
      previewEl.innerHTML = '';
      return;
    }
    previewEl.hidden = false;
    previewEl.innerHTML = '';
    var title = document.createElement('div');
    title.className = 'dc-del-preview-title';
    title.textContent = tr('Будет удалено', 'Will be deleted') + ' (' + keys.length + '):';
    previewEl.appendChild(title);

    var ul = document.createElement('ul');
    ul.className = 'dc-del-preview-list';
    keys.forEach(function (k) {
      var sel = state.selected[k];
      if (!sel || !sel.item) return;
      var it = sel.item;
      var mode = sel.mode;
      var li = document.createElement('li');
      var filesStr = fmtFiles(it.delete_file_count || it.folder_file_count || 1);
      var sizeStr = fmtSize(it.delete_size_bytes || it.size_bytes);
      var meta = [filesStr, sizeStr].filter(Boolean).join(' · ');
      if (it.scope === 'os' && mode === 'folder') {
        li.appendChild(document.createTextNode(tr('Папка целиком ', 'Entire folder ')));
        var sF = document.createElement('strong');
        sF.className = 'mono';
        sF.textContent = (it.entry_name || it.delete_target || '') + '/';
        li.appendChild(sF);
        if (meta) li.appendChild(document.createTextNode(' (' + meta + ')'));
      } else if (it.scope === 'os' && it.delete_kind === 'dir') {
        li.appendChild(document.createTextNode(tr('Подпапка драйвера ', 'Driver subfolder ')));
        var sD = document.createElement('strong');
        sD.className = 'mono';
        sD.textContent = (it.delete_target || it.inf_path || '') + '/';
        li.appendChild(sD);
        li.appendChild(document.createTextNode(' (' + (meta ? meta + '; ' : '') + tr('остальные драйверы папки останутся', 'other drivers in the folder will remain') + ')'));
      } else if (it.scope === 'os') {
        li.appendChild(document.createTextNode(tr('Только файл ', 'File only ')));
        var sI = document.createElement('strong');
        sI.className = 'mono';
        sI.textContent = it.delete_target || it.inf_path || '';
        li.appendChild(sI);
        li.appendChild(document.createTextNode(' (' + (meta ? meta + '; ' : '') + tr('рядом есть другие INF', 'other INFs share this directory') + ')'));
      } else {
        li.appendChild(document.createTextNode(tr('Пакет WinPE ', 'WinPE package ')));
        var sW = document.createElement('strong');
        sW.textContent = it.pack_title || '';
        li.appendChild(sW);
        if (meta) li.appendChild(document.createTextNode(' (' + meta + ')'));
      }
      ul.appendChild(li);
    });
    previewEl.appendChild(ul);
  }

  function syncButtons() {
    var keys = Object.keys(state.selected);
    var cnt = keys.length;
    if (delBtn) {
      delBtn.disabled = cnt === 0;
      delBtn.textContent = tr('Удалить выбранные', 'Delete selected') + ' (' + cnt + ')';
    }
    if (dupTools) dupTools.hidden = state.mode !== 'dups';
    if (dupHintEl) {
      dupHintEl.textContent = tr(
        'Чекбокс выбирает объект, указанный в колонке «Драйвер и что удалится»',
        'Checkbox selects the target shown in “Driver & delete target”'
      );
    }
    modeBtns.forEach(function (b) {
      b.classList.toggle('is-active', b.dataset.dcMode === state.mode);
    });
    renderDeletePreview();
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
        'Групп совпадений: ' + (s.total_groups || 0) + ' (SHA-256: ' + (s.sha_groups || 0) + ', Hardware ID: ' + (s.hwid_groups || 0) + ') · INF: ' + (s.total_entries || 0),
        'Match groups: ' + (s.total_groups || 0) + ' (SHA-256: ' + (s.sha_groups || 0) + ', Hardware ID: ' + (s.hwid_groups || 0) + ') · INFs: ' + (s.total_entries || 0)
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
      groups.forEach(function (g) {
        var card = document.createElement('div');
        card.className = 'dc-group';
        var head = document.createElement('div');
        head.className = 'dc-group-head';
        var title = document.createElement('div');
        title.className = 'dc-group-title';
        var delMode = groupDeleteMode(g, g.items && g.items[0]);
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
        } else {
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
        if (g.same_pack) {
          var sp = document.createElement('span');
          sp.className = 'chip';
          sp.textContent = tr('внутри пакета', 'same pack');
          title.appendChild(sp);
        }
        head.appendChild(title);

        var rightWrap = document.createElement('div');
        rightWrap.className = 'dc-group-right';
        var scopeHint = document.createElement('span');
        scopeHint.className = 'dc-del-scope';
        var scopeDot = document.createElement('span');
        if (delMode === 'folder') {
          scopeDot.className = 'dot dot-error';
          scopeHint.appendChild(scopeDot);
          scopeHint.appendChild(document.createTextNode(tr('Удаляется вся папка', 'Deletes entire folder')));
        } else if (delMode === 'inf') {
          scopeDot.className = 'dot dot-accent';
          scopeHint.appendChild(scopeDot);
          scopeHint.appendChild(document.createTextNode(tr('Удаляется только этот драйвер (INF)', 'Deletes only this driver (INF)')));
        } else {
          scopeDot.className = 'dot dot-error';
          scopeHint.appendChild(scopeDot);
          scopeHint.appendChild(document.createTextNode(tr('Удаляется пакет WinPE', 'Deletes WinPE package')));
        }
        rightWrap.appendChild(scopeHint);
        var scChip = document.createElement('span');
        scChip.className = 'chip';
        scChip.textContent = g.scope === 'os' ? tr('Драйверы ОС', 'OS drivers') : 'WinPE';
        rightWrap.appendChild(scChip);
        head.appendChild(rightWrap);
        card.appendChild(head);

        var wrap = document.createElement('div');
        wrap.className = 'table-wrap dc-table-wrap';
        var tbl = document.createElement('table');
        tbl.className = 'lib-table dc-table';
        tbl.innerHTML = '<thead><tr>' +
          (canDelete ? '<th class="col-check"></th>' : '') +
          '<th>' + tr('Папка и её состав', 'Folder & contents') + '</th>' +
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
          if (it.is_common) {
            var cm = document.createElement('span');
            cm.className = 'chip chip-accent';
            cm.textContent = '_common';
            tdP.appendChild(document.createTextNode(' '));
            tdP.appendChild(cm);
          }
          if (it.entry_name || it.inf_count > 0) {
            var fMeta = document.createElement('div');
            fMeta.className = 'dc-folder-meta';
            if (it.entry_name) {
              var enSp = document.createElement('span');
              enSp.className = 'mono';
              enSp.textContent = it.entry_name;
              fMeta.appendChild(enSp);
            }
            if (it.inf_count > 0) {
              var cntBadge = document.createElement('span');
              cntBadge.className = 'dc-inf-badge';
              cntBadge.textContent = it.inf_count + ' INF · ' + fmtSize(it.size_bytes);
              fMeta.appendChild(cntBadge);
            }
            tdP.appendChild(fMeta);
          }
          var sharedINFs = it.shared_infs || [];
          var uniqueINFs = it.unique_infs || [];
          if (g.kind === 'folder_duplicate' && sharedINFs.length > 0) {
            var fCompAll = document.createElement('div');
            fCompAll.className = 'dc-folder-comp';
            fCompAll.appendChild(document.createTextNode(tr('Все ' + it.inf_count + ' INF идентичны: ', 'All ' + it.inf_count + ' INFs match: ')));
            var sList = document.createElement('span');
            sList.className = 'dc-comp-shared mono';
            sList.textContent = formatNameList(sharedINFs, 4);
            sList.title = sharedINFs.join('\n');
            fCompAll.appendChild(sList);
            tdP.appendChild(fCompAll);
          } else if (uniqueINFs.length > 0 || sharedINFs.length > 0) {
            var fComp = document.createElement('div');
            fComp.className = 'dc-folder-comp';
            if (uniqueINFs.length > 0) {
              fComp.appendChild(document.createTextNode(tr('уникальны в папке: ', 'unique in folder: ')));
              var uSp = document.createElement('span');
              uSp.className = 'dc-comp-uniq mono';
              uSp.textContent = formatNameList(uniqueINFs, 4);
              uSp.title = uniqueINFs.join('\n');
              fComp.appendChild(uSp);
            } else {
              fComp.appendChild(document.createTextNode(tr('уникальных INF нет', 'no unique INFs')));
            }
            if (sharedINFs.length > 0) {
              fComp.appendChild(document.createTextNode(tr(' · ещё общие: ', ' · also shared: ')));
              var oSp = document.createElement('span');
              oSp.className = 'dc-comp-shared mono';
              oSp.textContent = formatNameList(sharedINFs, 3);
              oSp.title = sharedINFs.join('\n');
              fComp.appendChild(oSp);
            }
            tdP.appendChild(fComp);
          }
          trEl.appendChild(tdP);

          var tdI = document.createElement('td');
          var infMain = document.createElement('div');
          infMain.className = 'dc-inf-main';
          var infSpan = document.createElement('span');
          infSpan.className = 'mono dc-inf-name';
          if (g.kind === 'folder_duplicate' && it.inf_names && it.inf_names.length > 1) {
            infSpan.textContent = it.inf_names.length + ' INF: ' + formatNameList(it.inf_names, 3);
            infSpan.title = it.inf_names.join('\n');
          } else {
            infSpan.textContent = it.inf_path ? it.inf_path.split('/').pop() : '—';
            infSpan.title = it.inf_path || '';
          }
          infMain.appendChild(infSpan);
          var shaVal = g.kind === 'folder_duplicate' ? it.content_sha256 : (it.inf_sha256 || it.content_sha256);
          if (shaVal) {
            infMain.appendChild(makeSHAChip(shaVal));
          }
          tdI.appendChild(infMain);

          var tgtLine = document.createElement('div');
          tgtLine.className = 'dc-target-line';
          var tgtTag = document.createElement('span');
          var tgtPath = document.createElement('span');
          tgtPath.className = 'mono';
          var delFilesStr = fmtFiles(it.delete_file_count || it.folder_file_count || 1);
          var delSizeStr = fmtSize(it.delete_size_bytes || it.size_bytes);
          if (it.scope === 'os' && delMode === 'folder') {
            tgtTag.className = 'dc-target-tag dc-target-tag-bad';
            tgtTag.textContent = tr('вся папка', 'entire folder');
            tgtPath.textContent = (it.entry_name || '') + '/';
          } else if (it.scope === 'os' && it.delete_kind === 'dir') {
            tgtTag.className = 'dc-target-tag';
            tgtTag.textContent = tr('подпапка INF', 'INF subfolder');
            tgtPath.textContent = trimEntryPrefix(it.entry_name, it.delete_target || '') + '/';
            tgtPath.title = (it.delete_target || '') + '/';
          } else if (it.scope === 'os') {
            tgtTag.className = 'dc-target-tag dc-target-tag-accent';
            tgtTag.textContent = tr('только .inf', '.inf only');
            tgtPath.textContent = it.inf_path ? it.inf_path.split('/').pop() : (it.delete_target || '');
            tgtPath.title = it.delete_target || it.inf_path || '';
          } else {
            tgtTag.className = 'dc-target-tag dc-target-tag-bad';
            tgtTag.textContent = tr('пакет WinPE', 'WinPE package');
            tgtPath.textContent = '';
          }
          tgtLine.appendChild(tgtTag);
          if (tgtPath.textContent) tgtLine.appendChild(tgtPath);
          var delMeta = [delFilesStr, delSizeStr].filter(Boolean).join(' · ');
          if (delMeta) {
            var mSp = document.createElement('span');
            mSp.textContent = (tgtPath.textContent ? '· ' : '') + delMeta;
            tgtLine.appendChild(mSp);
          }
          tdI.appendChild(tgtLine);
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
          if (it.uploaded_at) {
            tdM.title = tr('Загружен: ', 'Uploaded: ') + fmtDateTime(it.uploaded_at);
          }
          trEl.appendChild(tdM);

          var tdS = document.createElement('td');
          tdS.className = 'col-mid nowrap';
          var badge = document.createElement('span');
          var reasonText = '';
          if (it.age_reason === 'driver_ver') reasonText = tr('по DriverVer', 'by DriverVer');
          else if (it.age_reason === 'file_mtime') reasonText = tr('по дате файла', 'by file date');
          else if (it.age_reason === 'uploaded_at') reasonText = tr('по загрузке', 'by upload');
          if (it.age_status === 'newest') {
            badge.className = 'chip chip-ok';
            badge.textContent = it.in_use ? tr('новее · используется', 'newer · in use') : tr('новее', 'newer');
          } else if (it.age_status === 'older') {
            badge.className = 'chip chip-accent';
            badge.textContent = it.in_use ? tr('старее · используется', 'older · in use') : tr('старее', 'older');
          } else {
            badge.className = 'chip';
            badge.textContent = tr('дубликат', 'duplicate');
          }
          tdS.appendChild(badge);
          if (reasonText) {
            var rSm = document.createElement('small');
            rSm.textContent = reasonText;
            tdS.appendChild(rSm);
          }
          trEl.appendChild(tdS);
          tbody.appendChild(trEl);
        });
        tbl.appendChild(tbody);
        wrap.appendChild(tbl);
        card.appendChild(wrap);
        bodyEl.appendChild(card);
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
