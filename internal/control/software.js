(function () {
  "use strict";

  var en = (document.documentElement.lang || "").toLowerCase().indexOf("en") === 0;

  function formatBytes(n) {
    if (!n || n <= 0) return "0 B";
    var units = en ? ["B", "KB", "MB", "GB"] : ["Б", "КБ", "МБ", "ГБ"];
    var idx = 0;
    var val = n;
    while (val >= 1024 && idx < units.length - 1) {
      val /= 1024;
      idx++;
    }
    return (idx === 0 ? String(Math.round(val)) : val.toFixed(1)) + " " + units[idx];
  }

  function showError(msg) {
    var box = document.getElementById("sw-inline-error");
    if (!box) {
      window.alert(msg);
      return;
    }
    box.textContent = msg;
    box.hidden = false;
    box.scrollIntoView({ behavior: "smooth", block: "nearest" });
  }

  function clearError() {
    var box = document.getElementById("sw-inline-error");
    if (box) {
      box.textContent = "";
      box.hidden = true;
    }
  }

  function bindDialogDismiss(dlg) {
    if (!dlg) return;
    dlg.querySelectorAll("[data-dialog-close]").forEach(function (btn) {
      btn.addEventListener("click", function () { dlg.close(); });
    });
    var pressedOutside = false;
    function isOutside(ev) {
      var r = dlg.getBoundingClientRect();
      return ev.clientX < r.left || ev.clientX > r.right || ev.clientY < r.top || ev.clientY > r.bottom;
    }
    dlg.addEventListener("pointerdown", function (ev) {
      pressedOutside = isOutside(ev);
    });
    dlg.addEventListener("pointerup", function (ev) {
      if (pressedOutside && isOutside(ev)) dlg.close();
      pressedOutside = false;
    });
  }

  // Delete confirmation dialog on /software and /software/{id}
  bindDialogDismiss(document.getElementById("software-bulk-delete-dialog"));
  bindDialogDismiss(document.getElementById("software-bundle-bulk-delete-dialog"));
  var bundleDelDlg = document.getElementById("software-bundle-delete-dialog");
  if (bundleDelDlg) {
    bindDialogDismiss(bundleDelDlg);
    var bundleDelName = bundleDelDlg.querySelector("[data-sw-bundle-del-name]");
    var bundleDelForm = bundleDelDlg.querySelector("[data-sw-bundle-del-form]");
    document.querySelectorAll("[data-sw-bundle-delete]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        var id = btn.getAttribute("data-sw-bundle-delete") || "";
        if (!id) return;
        if (bundleDelName) bundleDelName.textContent = btn.getAttribute("data-sw-bundle-name") || "";
        if (bundleDelForm) bundleDelForm.setAttribute("action", "/software-bundles/" + encodeURIComponent(id) + "/delete");
        if (typeof bundleDelDlg.showModal === "function") bundleDelDlg.showModal();
      });
    });
  }

  // Modal two-column bundle editor on /software?tab=bundles
  var bundleDlg = document.getElementById("software-bundle-dialog");
  if (bundleDlg) {
    var bundleCatalog = { packages: [], bundles: [] };
    try {
      bundleCatalog = JSON.parse(bundleDlg.getAttribute("data-catalog") || "{}") || bundleCatalog;
    } catch (_) {}
    var bPkgs = Array.isArray(bundleCatalog.packages) ? bundleCatalog.packages : [];
    var bBundles = Array.isArray(bundleCatalog.bundles) ? bundleCatalog.bundles : [];
    var bPkgById = {};
    bPkgs.forEach(function (p) { bPkgById[String(p.id)] = p; });
    var bBundleById = {};
    bBundles.forEach(function (b) { bBundleById[String(b.id)] = b; });

    var bForm = document.getElementById("sw-bundle-form");
    var bTitle = document.getElementById("sw-bundle-dlg-title");
    var bName = document.getElementById("sw-bundle-name");
    var bOS = document.getElementById("sw-bundle-os");
    var bDesc = document.getElementById("sw-bundle-desc");
    var bSearch = document.getElementById("sw-bundle-search");
    var bCatCount = document.getElementById("sw-bundle-cat-count");
    var bOrdCount = document.getElementById("sw-bundle-ord-count");
    var bCatList = document.getElementById("sw-bundle-cat-list");
    var bOrdList = document.getElementById("sw-bundle-ord-list");
    var bClearBtn = document.getElementById("sw-bundle-clear");
    var bHidden = document.getElementById("sw-bundle-hidden-inputs");
    var bFootMeta = document.getElementById("sw-bundle-foot-meta");

    var bSelected = [];
    var bInitialSnap = "";

    function bundleAllowsOS(bundleOS, pkgOS) {
      if (bundleOS === "windows") return pkgOS === "windows" || pkgOS === "any";
      if (bundleOS === "ubuntu") return pkgOS === "ubuntu" || pkgOS === "any";
      return pkgOS === "any";
    }

    function currentBundleSnap() {
      return JSON.stringify({
        name: bName ? bName.value : "",
        os: bOS ? bOS.value : "windows",
        desc: bDesc ? bDesc.value : "",
        ids: bSelected
      });
    }

    bundleDlg._ombIsDirty = function () {
      return currentBundleSnap() !== bInitialSnap;
    };

    function syncBundleHidden() {
      if (!bHidden) return;
      bHidden.textContent = "";
      bSelected.forEach(function (id) {
        var inp = document.createElement("input");
        inp.type = "hidden";
        inp.name = "package_id";
        inp.value = String(id);
        bHidden.appendChild(inp);
      });
    }

    function renderBundleEditor() {
      var os = bOS ? bOS.value : "windows";
      var eligible = bPkgs.filter(function (p) { return bundleAllowsOS(os, p.target_os); });
      var eligSet = {};
      eligible.forEach(function (p) { eligSet[String(p.id)] = true; });
      bSelected = bSelected.filter(function (id) { return !!eligSet[String(id)]; });

      var q = bSearch ? bSearch.value.trim().toLowerCase() : "";
      var filtered = eligible.filter(function (p) {
        if (!q) return true;
        return (p.name || "").toLowerCase().indexOf(q) >= 0 || (p.slug || "").toLowerCase().indexOf(q) >= 0;
      });

      if (bCatCount) bCatCount.textContent = String(filtered.length);
      if (bOrdCount) bOrdCount.textContent = String(bSelected.length);
      if (bClearBtn) bClearBtn.disabled = bSelected.length === 0;

      if (bCatList) {
        bCatList.textContent = "";
        if (!filtered.length) {
          var empty = document.createElement("div");
          empty.className = "sw-empty-msg";
          empty.textContent = en ? "No compatible packages found." : "Подходящих пакетов не найдено.";
          bCatList.appendChild(empty);
        } else {
          filtered.forEach(function (p) {
            var idStr = String(p.id);
            var on = bSelected.indexOf(idStr) >= 0;
            var lbl = document.createElement("label");
            lbl.className = "sw-cat-row" + (on ? " is-picked" : "");
            var cb = document.createElement("input");
            cb.type = "checkbox";
            cb.checked = on;
            cb.addEventListener("change", function () {
              var idx = bSelected.indexOf(idStr);
              if (cb.checked) {
                if (idx < 0) bSelected.push(idStr);
              } else if (idx >= 0) {
                bSelected.splice(idx, 1);
              }
              renderBundleEditor();
            });
            var main = document.createElement("span");
            main.className = "sw-cat-main";
            var nm = document.createElement("span");
            nm.className = "sw-cat-name";
            nm.textContent = p.name || p.slug;
            var sl = document.createElement("span");
            sl.className = "sw-cat-slug mono";
            sl.textContent = p.slug || "";
            main.appendChild(nm);
            main.appendChild(sl);
            var meta = document.createElement("span");
            meta.className = "sw-cat-meta";
            meta.textContent = (p.exec_context === "user" ? (en ? "At logon" : "При входе") : (en ? "System" : "Система")) + " · " + (p.size_label || "0 B");
            lbl.appendChild(cb);
            lbl.appendChild(main);
            lbl.appendChild(meta);
            bCatList.appendChild(lbl);
          });
        }
      }

      if (bOrdList) {
        bOrdList.textContent = "";
        if (!bSelected.length) {
          var emptyOrd = document.createElement("div");
          emptyOrd.className = "sw-empty-msg";
          emptyOrd.textContent = en ? "Select packages on the left." : "Отметьте пакеты ПО слева.";
          bOrdList.appendChild(emptyOrd);
        } else {
          bSelected.forEach(function (idStr, idx) {
            var p = bPkgById[idStr];
            if (!p) return;
            var row = document.createElement("div");
            row.className = "sw-ord-row";
            var num = document.createElement("span");
            num.className = "sw-ord-num mono";
            num.textContent = String(idx + 1);
            var main = document.createElement("span");
            main.className = "sw-ord-main";
            var nm = document.createElement("span");
            nm.className = "sw-ord-name";
            nm.textContent = p.name || p.slug;
            var sub = document.createElement("span");
            sub.className = "sw-ord-sub";
            sub.textContent = (p.exec_context === "user" ? (en ? "At logon" : "При входе") : (en ? "System" : "Система")) + " · " + (p.size_label || "0 B");
            main.appendChild(nm);
            main.appendChild(sub);
            var acts = document.createElement("span");
            acts.className = "sw-ord-acts";
            var up = document.createElement("button");
            up.type = "button";
            up.className = "btn btn-sm";
            up.textContent = "↑";
            up.disabled = idx === 0;
            up.addEventListener("click", function () {
              var tmp = bSelected[idx - 1];
              bSelected[idx - 1] = bSelected[idx];
              bSelected[idx] = tmp;
              renderBundleEditor();
            });
            var dn = document.createElement("button");
            dn.type = "button";
            dn.className = "btn btn-sm";
            dn.textContent = "↓";
            dn.disabled = idx === bSelected.length - 1;
            dn.addEventListener("click", function () {
              var tmp = bSelected[idx + 1];
              bSelected[idx + 1] = bSelected[idx];
              bSelected[idx] = tmp;
              renderBundleEditor();
            });
            var rm = document.createElement("button");
            rm.type = "button";
            rm.className = "btn btn-sm";
            rm.textContent = "×";
            rm.addEventListener("click", function () {
              bSelected.splice(idx, 1);
              renderBundleEditor();
            });
            acts.appendChild(up);
            acts.appendChild(dn);
            acts.appendChild(rm);
            row.appendChild(num);
            row.appendChild(main);
            row.appendChild(acts);
            bOrdList.appendChild(row);
          });
        }
      }

      if (bFootMeta) {
        var totalBytes = 0;
        bSelected.forEach(function (idStr) {
          var p = bPkgById[idStr];
          if (p) totalBytes += Number(p.total_bytes) || 0;
        });
        bFootMeta.textContent = bSelected.length
          ? (en ? "In bundle: " : "В наборе: ") + bSelected.length + " · " + formatBytes(totalBytes)
          : (en ? "Bundle is empty" : "Набор пока пустой");
      }
      syncBundleHidden();
      syncBundleSave();
    }

    var bSubmit = document.getElementById("sw-bundle-submit");
    function syncBundleSave() {
      if (!bSubmit) return;
      var hasName = bName ? bName.value.trim() !== "" : false;
      bSubmit.disabled = !hasName || currentBundleSnap() === bInitialSnap;
    }

    function openBundleDialog(bundleId) {
      if (bSearch) bSearch.value = "";
      if (bundleId && bBundleById[String(bundleId)]) {
        var b = bBundleById[String(bundleId)];
        if (bForm) bForm.setAttribute("action", "/software-bundles/" + encodeURIComponent(b.id) + "/edit");
        if (bTitle) bTitle.textContent = (en ? "Edit bundle · " : "Редактировать набор · ") + (b.name || "");
        if (bName) bName.value = b.name || "";
        if (bOS) bOS.value = b.target_os || "windows";
        if (bDesc) bDesc.value = b.description || "";
        bSelected = (b.package_ids || []).map(String);
      } else {
        if (bForm) bForm.setAttribute("action", "/software-bundles/create");
        if (bTitle) bTitle.textContent = en ? "Create software bundle" : "Создать набор ПО";
        if (bName) bName.value = "";
        if (bOS) bOS.value = "windows";
        if (bDesc) bDesc.value = "";
        bSelected = [];
      }
      renderBundleEditor();
      bInitialSnap = currentBundleSnap();
      syncBundleSave();
      if (typeof bundleDlg.showModal === "function") bundleDlg.showModal();
      if (bName) bName.focus();
    }

    document.querySelectorAll("[data-sw-bundle-create]").forEach(function (btn) {
      btn.addEventListener("click", function () { openBundleDialog(0); });
    });
    document.querySelectorAll("[data-sw-bundle-edit]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        openBundleDialog(btn.getAttribute("data-sw-bundle-edit"));
      });
    });
    bundleDlg.querySelectorAll("[data-sw-bundle-close]").forEach(function (btn) {
      btn.addEventListener("click", function () { bundleDlg.close(); });
    });
    if (bOS) bOS.addEventListener("change", renderBundleEditor);
    if (bName) bName.addEventListener("input", syncBundleSave);
    if (bDesc) bDesc.addEventListener("input", syncBundleSave);
    if (bSearch) bSearch.addEventListener("input", renderBundleEditor);
    if (bClearBtn) bClearBtn.addEventListener("click", function () {
      bSelected = [];
      renderBundleEditor();
    });

    var autoEditId = Number(bundleDlg.getAttribute("data-edit-bundle-id") || "0");
    if (autoEditId > 0 && bBundleById[String(autoEditId)]) {
      openBundleDialog(autoEditId);
    }
  }

  var pkgEditForm = document.querySelector('form[data-sw-form][action$="/update"]');
  if (pkgEditForm) {
    var pkgEditSubmit = pkgEditForm.querySelector('button[type="submit"]');
    if (pkgEditSubmit) {
      var snapPkgForm = function () {
        var fd = new FormData(pkgEditForm);
        var pairs = [];
        fd.forEach(function (v, k) {
          if (k === "csrf") return;
          pairs.push(k + "=" + String(v));
        });
        return pairs.join("\n");
      };
      var initPkgSnap = snapPkgForm();
      var syncPkgSave = function () {
        var nameIn = pkgEditForm.querySelector('input[name="name"]');
        var hasName = !nameIn || nameIn.value.trim() !== "";
        pkgEditSubmit.disabled = !hasName || snapPkgForm() === initPkgSnap;
      };
      syncPkgSave();
      pkgEditForm.addEventListener("input", syncPkgSave);
      pkgEditForm.addEventListener("change", syncPkgSave);
    }
  }

  var delDlg = document.getElementById("software-delete-dialog");
  if (delDlg) {
    bindDialogDismiss(delDlg);
    document.querySelectorAll("[data-sw-delete-open]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        if (typeof delDlg.showModal === "function") delDlg.showModal();
      });
    });
    var pkgDelName = delDlg.querySelector("[data-sw-pkg-del-name]");
    var pkgDelForm = delDlg.querySelector("[data-sw-pkg-del-form]");
    document.querySelectorAll("[data-sw-pkg-delete]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        var id = btn.getAttribute("data-sw-pkg-delete") || "";
        if (!id) return;
        if (pkgDelName) pkgDelName.textContent = btn.getAttribute("data-sw-pkg-name") || "";
        if (pkgDelForm) pkgDelForm.setAttribute("action", "/software/" + encodeURIComponent(id) + "/delete");
        if (typeof delDlg.showModal === "function") delDlg.showModal();
      });
    });
  }

  // File delete confirmation dialog on /software/{id}
  var fileDelDlg = document.getElementById("software-file-delete-dialog");
  if (fileDelDlg) {
    bindDialogDismiss(fileDelDlg);
    var fileDelName = fileDelDlg.querySelector("[data-sw-file-del-name]");
    var fileDelPath = fileDelDlg.querySelector("[data-sw-file-del-path]");
    document.querySelectorAll("[data-sw-file-delete]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        var path = btn.getAttribute("data-sw-file-delete") || "";
        if (!path) return;
        if (fileDelName) fileDelName.textContent = path;
        if (fileDelPath) fileDelPath.value = path;
        if (typeof fileDelDlg.showModal === "function") fileDelDlg.showModal();
      });
    });
  }

  // Dynamic visibility of OS / action / context fields
  function syncFormVisibility(root) {
    if (!root) return;
    var actionSel = root.querySelector('select[name="action_mode"]');
    var ctxSel = root.querySelector('select[name="exec_context"]');
    var osSel = root.querySelector('select[name="target_os"]');
    var destWin = root.querySelector("[data-sw-dest-win]");
    var destUbu = root.querySelector("[data-sw-dest-ubu]");
    var cmdBlock = root.querySelector("[data-sw-cmd-block]");
    var firstUserBlock = root.querySelector("[data-sw-first-user]");

    var act = actionSel ? actionSel.value : "install";
    var ctx = ctxSel ? ctxSel.value : "system";
    var targetOS = osSel ? osSel.value : "windows";
    var needsDest = act === "copy" || act === "copy_and_install";
    var needsCmd = act === "install" || act === "copy_and_install";

    if (destWin) destWin.hidden = !(needsDest && (targetOS === "windows" || targetOS === "any"));
    if (destUbu) destUbu.hidden = !(needsDest && (targetOS === "ubuntu" || targetOS === "any"));
    if (cmdBlock) cmdBlock.hidden = !needsCmd;
    if (firstUserBlock) firstUserBlock.hidden = ctx !== "user";
  }

  document.querySelectorAll("[data-sw-form]").forEach(function (form) {
    syncFormVisibility(form);
    form.addEventListener("change", function () {
      syncFormVisibility(form);
    });
  });

  // Auto-generate slug from name on /software/new
  var createForm = document.getElementById("software-create-form");
  if (createForm) {
    var nameInput = createForm.querySelector('input[name="name"]');
    var slugInput = createForm.querySelector('input[name="slug"]');
    if (nameInput && slugInput) {
      var slugTouched = false;
      slugInput.addEventListener("input", function () {
        slugTouched = slugInput.value.trim() !== "";
      });
      nameInput.addEventListener("input", function () {
        if (slugTouched) return;
        slugInput.value = nameInput.value
          .toLowerCase()
          .replace(/[^a-z0-9._-]+/g, "-")
          .replace(/^-+|-+$/g, "")
          .slice(0, 48);
      });
    }
  }

  // Embedded uploader (shared by /software/new and /software/{id})
  var uploader = document.querySelector("[data-sw-uploader]");
  if (!uploader) return;

  var mode = uploader.dataset.mode || "detail";
  var dropzone = uploader.querySelector("[data-sw-dropzone]");
  var fileInput = uploader.querySelector("[data-sw-pick-files]");
  var dirInput = uploader.querySelector("[data-sw-pick-dir]");
  var unpackCheck = uploader.querySelector("[data-sw-unpack-zip]");
  var listEl = uploader.querySelector("[data-sw-picked-list]");
  var countEl = uploader.querySelector("[data-sw-picked-count]");
  var clearBtn = uploader.querySelector("[data-sw-clear-files]");
  var uploadBar = uploader.querySelector("[data-sw-upload-bar]");
  var startUploadBtn = uploader.querySelector("[data-sw-start-upload]");
  var progressBox = uploader.querySelector("[data-sw-progress]");
  var progressPct = uploader.querySelector("[data-sw-progress-pct]");
  var progressFill = uploader.querySelector("[data-sw-progress-fill]");
  var submitBtn = createForm ? createForm.querySelector("[data-sw-submit]") : null;

  var pickedFiles = [];
  var maxUploadBytes = Number(uploader.dataset.maxBytes) || 0;

  function fileKey(f) {
    return (f.webkitRelativePath && f.webkitRelativePath.length > 0 ? f.webkitRelativePath : f.name);
  }

  function totalPickedBytes() {
    var total = 0;
    pickedFiles.forEach(function (f) { total += Number(f.size) || 0; });
    return total;
  }

  function getOversizedError() {
    if (!maxUploadBytes || maxUploadBytes <= 0) return "";
    var total = totalPickedBytes();
    if (total <= maxUploadBytes) return "";
    var tpl = uploader.dataset.errTooLarge || (en
      ? "Selected files ({size}) exceed the web upload limit (16 GB). Copy large files via SMB [software] or SFTP /software and click \"Refresh from disk\"."
      : "Размер выбранных файлов ({size}) превышает лимит веб-загрузки (16 ГБ). Скопируйте тяжёлые файлы через SMB [software] или SFTP /software и нажмите «Обновить с диска».");
    return tpl.replace("{size}", formatBytes(total));
  }

  function addFiles(fileList) {
    if (!fileList || !fileList.length) return;
    clearError();
    var seen = {};
    pickedFiles.forEach(function (f) { seen[fileKey(f)] = true; });
    for (var i = 0; i < fileList.length; i++) {
      var f = fileList[i];
      var key = fileKey(f);
      if (!key || seen[key]) continue;
      seen[key] = true;
      pickedFiles.push(f);
    }
    renderPicked();
  }

  function renderPicked() {
    var n = pickedFiles.length;
    if (countEl) countEl.textContent = String(n);
    if (clearBtn) clearBtn.hidden = n === 0;
    if (uploadBar) uploadBar.hidden = n === 0;
    if (submitBtn) {
      submitBtn.textContent = n > 0 ? (submitBtn.dataset.labelFiles || submitBtn.textContent) : (submitBtn.dataset.labelEmpty || submitBtn.textContent);
    }
    var sizeErr = getOversizedError();
    if (sizeErr) {
      showError(sizeErr);
      if (startUploadBtn) startUploadBtn.disabled = true;
      if (submitBtn && n > 0) submitBtn.disabled = true;
    } else {
      if (startUploadBtn) startUploadBtn.disabled = false;
      if (submitBtn) submitBtn.disabled = false;
    }
    if (!listEl) return;
    listEl.textContent = "";
    listEl.hidden = n === 0;
    if (n === 0) return;

    var limit = Math.min(n, 40);
    var totalSize = 0;
    pickedFiles.forEach(function (f) { totalSize += f.size || 0; });
    for (var i = 0; i < limit; i++) {
      var f = pickedFiles[i];
      var row = document.createElement("div");
      row.className = "sw-picked-row";
      var nameSpan = document.createElement("span");
      nameSpan.className = "mono";
      nameSpan.textContent = fileKey(f);
      var sizeSpan = document.createElement("span");
      sizeSpan.className = "muted mono";
      sizeSpan.textContent = formatBytes(f.size);
      row.appendChild(nameSpan);
      row.appendChild(sizeSpan);
      listEl.appendChild(row);
    }
    if (n > limit) {
      var more = document.createElement("div");
      more.className = "sw-picked-row muted";
      more.textContent = (en ? "+ " : "+ ещё ") + (n - limit) + (en ? " file(s)" : " файл.");
      listEl.appendChild(more);
    }
    var sumRow = document.createElement("div");
    sumRow.className = "sw-picked-row sw-picked-sum";
    var l = document.createElement("strong");
    l.textContent = (en ? "Total: " : "Всего: ") + n;
    var r = document.createElement("strong");
    r.className = "mono";
    r.textContent = formatBytes(totalSize);
    sumRow.appendChild(l);
    sumRow.appendChild(r);
    listEl.appendChild(sumRow);
  }

  if (fileInput) {
    fileInput.addEventListener("change", function () {
      addFiles(fileInput.files);
      fileInput.value = "";
    });
  }
  if (dirInput) {
    dirInput.addEventListener("change", function () {
      addFiles(dirInput.files);
      dirInput.value = "";
    });
  }
  if (clearBtn) {
    clearBtn.addEventListener("click", function () {
      pickedFiles = [];
      clearError();
      renderPicked();
    });
  }
  if (dropzone) {
    dropzone.addEventListener("dragover", function (ev) {
      ev.preventDefault();
      dropzone.classList.add("is-drag");
    });
    dropzone.addEventListener("dragleave", function () {
      dropzone.classList.remove("is-drag");
    });
    dropzone.addEventListener("drop", function (ev) {
      ev.preventDefault();
      dropzone.classList.remove("is-drag");
      if (ev.dataTransfer && ev.dataTransfer.files) {
        addFiles(ev.dataTransfer.files);
      }
    });
  }

  function uploadFilesXHR(url, csrf, onDone) {
    var fd = new FormData();
    if (unpackCheck && unpackCheck.checked) {
      fd.append("unpack_zip", "1");
    }
    pickedFiles.forEach(function (f) {
      fd.append("file", f, fileKey(f));
    });
    if (progressBox) progressBox.hidden = false;
    if (progressPct) progressPct.textContent = "0%";
    if (progressFill) progressFill.style.width = "0%";

    var xhr = new XMLHttpRequest();
    xhr.open("POST", url, true);
    xhr.setRequestHeader("X-CSRF-Token", csrf);
    xhr.setRequestHeader("Accept", "application/json");
    xhr.upload.addEventListener("progress", function (ev) {
      if (ev.lengthComputable && ev.total > 0) {
        var pct = Math.min(100, Math.round((ev.loaded / ev.total) * 100));
        if (progressPct) progressPct.textContent = pct + "% · " + formatBytes(ev.loaded) + " / " + formatBytes(ev.total);
        if (progressFill) progressFill.style.width = pct + "%";
      }
    });
    xhr.addEventListener("load", function () {
      var data = {};
      try { data = JSON.parse(xhr.responseText || "{}"); } catch (_) {}
      if (xhr.status >= 200 && xhr.status < 300) {
        onDone(null, data);
      } else {
        onDone(data.error || ("HTTP " + xhr.status));
      }
    });
    xhr.addEventListener("error", function () {
      onDone(en ? "Network error while uploading files." : "Сетевая ошибка при загрузке файлов.");
    });
    xhr.send(fd);
  }

  // Detail page direct upload
  if (mode === "detail" && startUploadBtn) {
    startUploadBtn.addEventListener("click", function () {
      if (!pickedFiles.length) return;
      var sizeErr = getOversizedError();
      if (sizeErr) {
        showError(sizeErr);
        return;
      }
      clearError();
      startUploadBtn.disabled = true;
      var uploadUrl = uploader.dataset.uploadUrl;
      var csrf = uploader.dataset.csrf || "";
      uploadFilesXHR(uploadUrl, csrf, function (err, data) {
        startUploadBtn.disabled = false;
        if (err) {
          if (progressBox) progressBox.hidden = true;
          showError(err);
          return;
        }
        window.location.href = (data && data.redirect) ? data.redirect : window.location.pathname;
      });
    });
  }

  // Create page: create package first, then upload picked files with progress
  if (mode === "create" && createForm) {
    createForm.addEventListener("submit", function (ev) {
      if (!pickedFiles.length) return; // normal form POST when no files selected
      ev.preventDefault();
      var sizeErr = getOversizedError();
      if (sizeErr) {
        showError(sizeErr);
        return;
      }
      clearError();
      if (submitBtn) submitBtn.disabled = true;
      var csrf = createForm.dataset.csrf || "";
      var body = new URLSearchParams(new FormData(createForm));
      fetch("/software/create", {
        method: "POST",
        headers: {
          "Accept": "application/json",
          "Content-Type": "application/x-www-form-urlencoded; charset=UTF-8"
        },
        body: body.toString()
      })
        .then(function (resp) {
          return resp.json().catch(function () { return {}; }).then(function (data) {
            if (!resp.ok) throw new Error(data.error || ("HTTP " + resp.status));
            return data;
          });
        })
        .then(function (created) {
          var uploadUrl = "/software/" + created.id + "/upload";
          uploadFilesXHR(uploadUrl, csrf, function (err, upData) {
            if (err) {
              if (submitBtn) submitBtn.disabled = false;
              if (progressBox) progressBox.hidden = true;
              showError((en ? "Package created, but file upload failed: " : "Пакет создан, но не удалось загрузить файлы: ") + err);
              return;
            }
            window.location.href = (upData && upData.redirect) ? upData.redirect : ("/software/" + created.id);
          });
        })
        .catch(function (err) {
          if (submitBtn) submitBtn.disabled = false;
          showError(err.message || String(err));
        });
    });
  }
})();
