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
