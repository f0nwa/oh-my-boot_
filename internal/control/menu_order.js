// Drag menu items and folders by their ⋮⋮ handle (or reorder with arrow keys
// on the handle). Visual drop indicators mark exact insertion points without
// mutating DOM during dragover; drop saves keys and folders atomically.
(function initMenuOrder() {
  document.addEventListener('omb:menu-editor-refresh', initMenuOrder);
  var list = document.getElementById("menu-items");
  if (!list) return;
  var csrf = list.dataset.csrf;
  var rootNode = document.querySelector("[data-drop-root]");
  var errorEl = document.getElementById("menu-order-error");
  var en = document.documentElement.lang === "en";
  var dragState = null;
  var dropTarget = null;
  var saving = false;

  function showError(msg) {
    if (!errorEl) return;
    errorEl.textContent = msg || "";
    errorEl.hidden = !msg;
  }

  function readItems() {
    return Array.prototype.map.call(list.querySelectorAll("[data-key]"), function (line) {
      return { key: line.dataset.key, folder: line.dataset.parentFolder || "" };
    });
  }

  function serialize(items) {
    return items.map(function (it) { return it.key + "\x00" + it.folder; }).join("\x01");
  }

  function parentPath(path) {
    if (!path) return "";
    var idx = path.lastIndexOf("/");
    return idx < 0 ? "" : path.slice(0, idx);
  }

  function folderDepth(path) {
    return path ? path.split("/").length : 0;
  }

  function isDescendantOrSelf(srcFolder, dstFolder) {
    return dstFolder === srcFolder || dstFolder.indexOf(srcFolder + "/") === 0;
  }

  function maxSubtreeDepth(items, folderPath) {
    var maxD = 1;
    items.forEach(function (it) {
      if (it.folder === folderPath) {
        if (1 > maxD) maxD = 1;
      } else if (it.folder.indexOf(folderPath + "/") === 0) {
        var rel = it.folder.slice(folderPath.length + 1).split("/").length + 1;
        if (rel > maxD) maxD = rel;
      }
    });
    return maxD;
  }

  function clearDropIndicators() {
    var marked = document.querySelectorAll(".menu-tree .drop-before, .menu-tree .drop-after, .menu-tree .drop-into, .menu-tree .drop-invalid");
    marked.forEach(function (el) {
      el.classList.remove("drop-before", "drop-after", "drop-into", "drop-invalid");
    });
    dropTarget = null;
  }

  function saveOrder(before, after, redirectURL) {
    if (saving) return;
    if (serialize(before) === serialize(after)) return;
    saving = true;
    showError("");
    var data = new URLSearchParams();
    data.append("csrf", csrf);
    after.forEach(function (it) {
      data.append("key", it.key);
      data.append("folder", it.folder);
    });
    fetch("/menu/order", { method: "POST", body: data, credentials: "same-origin" })
      .then(function (res) {
        if (!res.ok) {
          return res.text().then(function (txt) {
            throw new Error((txt || "").trim() || (en ? "Failed to save menu order" : "Не удалось сохранить порядок меню"));
          });
        }
        if (redirectURL) {
          location.href = redirectURL;
        } else {
          location.reload();
        }
      })
      .catch(function (err) {
        saving = false;
        showError(err && err.message ? err.message : (en ? "Failed to save menu order" : "Не удалось сохранить порядок меню"));
      });
  }

  function moveItemByKeyboard(line, up) {
    var key = line.dataset.key;
    var folder = line.dataset.parentFolder || "";
    var before = readItems();
    var after = before.map(function (it) { return { key: it.key, folder: it.folder }; });
    var sameIdx = [];
    after.forEach(function (it, idx) {
      if (it.folder === folder) sameIdx.push(idx);
    });
    var pos = -1;
    for (var i = 0; i < sameIdx.length; i++) {
      if (after[sameIdx[i]].key === key) { pos = i; break; }
    }
    var targetPos = pos + (up ? -1 : 1);
    if (pos < 0 || targetPos < 0 || targetPos >= sameIdx.length) return;
    var a = sameIdx[pos], b = sameIdx[targetPos];
    var tmp = after[a];
    after[a] = after[b];
    after[b] = tmp;
    saveOrder(before, after, "/menu?item=" + encodeURIComponent(key));
  }

  function moveFolderByKeyboard(line, up) {
    var src = line.dataset.folderPath;
    var parent = line.dataset.parentFolder || "";
    var siblingFolders = [];
    list.querySelectorAll("[data-folder-path]").forEach(function (el) {
      if ((el.dataset.parentFolder || "") === parent) {
        siblingFolders.push(el.dataset.folderPath);
      }
    });
    var pos = siblingFolders.indexOf(src);
    var targetPos = pos + (up ? -1 : 1);
    if (pos < 0 || targetPos < 0 || targetPos >= siblingFolders.length) return;
    var targetFolder = siblingFolders[targetPos];
    var before = readItems();
    var after = reorderFolderBlock(before, src, up ? "folder-before" : "folder-after", targetFolder);
    saveOrder(before, after.items, "/menu?folder=" + encodeURIComponent(after.newPrefix));
  }

  function reorderFolderBlock(items, src, mode, targetFolder) {
    var baseName = src.split("/").pop();
    var belongs = function (it) { return it.folder === src || it.folder.indexOf(src + "/") === 0; };
    var movedBlock = [];
    var rest = [];
    items.forEach(function (it) {
      var copy = { key: it.key, folder: it.folder };
      if (belongs(it)) movedBlock.push(copy);
      else rest.push(copy);
    });

    var newPrefix = src;
    if (mode === "into-root") {
      newPrefix = baseName;
    } else if (mode === "folder-into") {
      newPrefix = targetFolder + "/" + baseName;
    } else {
      var targetParent = parentPath(targetFolder);
      newPrefix = targetParent ? targetParent + "/" + baseName : baseName;
    }

    movedBlock.forEach(function (it) {
      if (it.folder === src) it.folder = newPrefix;
      else it.folder = newPrefix + it.folder.slice(src.length);
    });

    var isTarget = function (it) {
      return it.folder === targetFolder || it.folder.indexOf(targetFolder + "/") === 0;
    };
    if (mode === "folder-before") {
      var firstIdx = -1;
      for (var i = 0; i < rest.length; i++) {
        if (isTarget(rest[i])) { firstIdx = i; break; }
      }
      var insertAt = firstIdx >= 0 ? firstIdx : rest.length;
      rest.splice.apply(rest, [insertAt, 0].concat(movedBlock));
    } else if (mode === "folder-after") {
      var lastIdx = -1;
      for (var j = 0; j < rest.length; j++) {
        if (isTarget(rest[j])) lastIdx = j;
      }
      var afterAt = lastIdx >= 0 ? lastIdx + 1 : rest.length;
      rest.splice.apply(rest, [afterAt, 0].concat(movedBlock));
    } else {
      rest = rest.concat(movedBlock);
    }
    return { items: rest, newPrefix: newPrefix };
  }

  list.querySelectorAll(".drag-handle").forEach(function (handle) {
    var line = handle.closest("[data-key], [data-folder-path]");
    if (!line) return;
    handle.addEventListener("pointerdown", function () { line.draggable = true; });
    handle.addEventListener("pointerup", function () { if (!dragState) line.draggable = false; });
    handle.addEventListener("pointercancel", function () { if (!dragState) line.draggable = false; });
    handle.addEventListener("keydown", function (event) {
      if (event.key !== "ArrowUp" && event.key !== "ArrowDown") return;
      event.preventDefault();
      if (line.dataset.key) {
        moveItemByKeyboard(line, event.key === "ArrowUp");
      } else if (line.dataset.folderPath) {
        moveFolderByKeyboard(line, event.key === "ArrowUp");
      }
    });
  });

  function resetDrag() {
    if (dragState && dragState.el) {
      dragState.el.classList.remove("dragging");
      dragState.el.draggable = false;
    }
    clearDropIndicators();
    dragState = null;
  }

  document.addEventListener("keydown", function (event) {
    if (event.key === "Escape" && dragState) {
      resetDrag();
    }
  });

  list.addEventListener("dragstart", function (event) {
    var treeEl = list.closest(".menu-tree");
    if (treeEl && treeEl.classList.contains("is-selecting")) {
      event.preventDefault();
      return;
    }
    var line = event.target.closest("[data-key], [data-folder-path]");
    if (!line) return;
    showError("");
    if (line.dataset.key) {
      dragState = { type: "item", key: line.dataset.key, folder: line.dataset.parentFolder || "", el: line };
      event.dataTransfer.setData("text/plain", line.dataset.key);
    } else if (line.dataset.folderPath) {
      dragState = { type: "folder", folderPath: line.dataset.folderPath, parentFolder: line.dataset.parentFolder || "", el: line };
      event.dataTransfer.setData("text/plain", "folder:" + line.dataset.folderPath);
    } else {
      return;
    }
    line.classList.add("dragging");
    event.dataTransfer.effectAllowed = "move";
  });

  list.addEventListener("dragover", function (event) {
    if (!dragState) return;
    var line = event.target.closest(".tree-line");
    if (!line || line.classList.contains("tree-fixed")) {
      clearDropIndicators();
      return;
    }
    var targetKey = line.dataset.key;
    var targetFolderPath = line.dataset.folderPath;

    if (dragState.type === "item") {
      if (targetKey) {
        if (targetKey === dragState.key) {
          clearDropIndicators();
          return;
        }
        event.preventDefault();
        var box = line.getBoundingClientRect();
        var mode = event.clientY < box.top + box.height / 2 ? "before" : "after";
        clearDropIndicators();
        line.classList.add(mode === "before" ? "drop-before" : "drop-after");
        dropTarget = { mode: mode, targetKey: targetKey, targetFolder: line.dataset.parentFolder || "", el: line };
      } else if (targetFolderPath) {
        event.preventDefault();
        clearDropIndicators();
        line.classList.add("drop-into");
        dropTarget = { mode: "into-folder", targetFolder: targetFolderPath, el: line };
      } else {
        clearDropIndicators();
      }
      return;
    }

    if (dragState.type === "folder") {
      if (!targetFolderPath) {
        clearDropIndicators();
        return;
      }
      if (isDescendantOrSelf(dragState.folderPath, targetFolderPath)) {
        clearDropIndicators();
        line.classList.add("drop-invalid");
        return;
      }
      var fBox = line.getBoundingClientRect();
      var relY = fBox.height > 0 ? (event.clientY - fBox.top) / fBox.height : 0.5;
      var items = readItems();
      var subDepth = maxSubtreeDepth(items, dragState.folderPath);
      clearDropIndicators();
      if (relY < 0.28) {
        if (folderDepth(parentPath(targetFolderPath)) + subDepth > 5) {
          line.classList.add("drop-invalid");
          return;
        }
        event.preventDefault();
        line.classList.add("drop-before");
        dropTarget = { mode: "folder-before", targetFolder: targetFolderPath, el: line };
      } else if (relY > 0.72) {
        if (folderDepth(parentPath(targetFolderPath)) + subDepth > 5) {
          line.classList.add("drop-invalid");
          return;
        }
        event.preventDefault();
        line.classList.add("drop-after");
        dropTarget = { mode: "folder-after", targetFolder: targetFolderPath, el: line };
      } else {
        if (folderDepth(targetFolderPath) + subDepth > 5) {
          line.classList.add("drop-invalid");
          return;
        }
        event.preventDefault();
        line.classList.add("drop-into");
        dropTarget = { mode: "folder-into", targetFolder: targetFolderPath, el: line };
      }
    }
  });

  function applyDrop() {
    if (!dragState || !dropTarget) {
      resetDrag();
      return;
    }
    var state = dragState;
    var target = dropTarget;
    resetDrag();

    var before = readItems();
    var after = before.map(function (it) { return { key: it.key, folder: it.folder }; });

    if (state.type === "item") {
      var idx = -1;
      for (var i = 0; i < after.length; i++) {
        if (after[i].key === state.key) { idx = i; break; }
      }
      if (idx < 0) return;
      var moved = after.splice(idx, 1)[0];
      if (target.mode === "before" || target.mode === "after") {
        moved.folder = target.targetFolder;
        var tIdx = -1;
        for (var j = 0; j < after.length; j++) {
          if (after[j].key === target.targetKey) { tIdx = j; break; }
        }
        if (tIdx < 0) tIdx = after.length;
        else if (target.mode === "after") tIdx++;
        after.splice(tIdx, 0, moved);
      } else if (target.mode === "into-folder") {
        moved.folder = target.targetFolder;
        after.push(moved);
      } else if (target.mode === "into-root") {
        moved.folder = "";
        after.push(moved);
      }
      saveOrder(before, after, "/menu?item=" + encodeURIComponent(state.key));
      return;
    }

    if (state.type === "folder") {
      var res = reorderFolderBlock(after, state.folderPath, target.mode, target.targetFolder);
      saveOrder(before, res.items, "/menu?folder=" + encodeURIComponent(res.newPrefix));
    }
  }

  list.addEventListener("drop", function (event) {
    if (!dragState) return;
    event.preventDefault();
    applyDrop();
  });

  if (rootNode) {
    rootNode.addEventListener("dragover", function (event) {
      if (!dragState) return;
      event.preventDefault();
      clearDropIndicators();
      rootNode.classList.add("drop-into");
      dropTarget = { mode: "into-root", targetFolder: "", el: rootNode };
    });
    rootNode.addEventListener("drop", function (event) {
      if (!dragState) return;
      event.preventDefault();
      applyDrop();
    });
  }

  list.addEventListener("dragend", function () {
    resetDrag();
  });
})();

// Live ASCII validation for menu inspector forms (item title/folder and Diagnostics).
(function initMenuInspector() {
  document.addEventListener('omb:menu-editor-refresh', initMenuInspector);
  var fields = document.querySelectorAll(".inspector [data-ascii-field]");
  if (!fields.length) return;
  var en = document.documentElement.lang === "en";
  var asciiRe = /^[\x20-\x7E]*$/;

  function validateValue(val, kind) {
    if (!asciiRe.test(val)) {
      return en
        ? "Use Latin letters, digits, and basic punctuation — the boot console cannot show Cyrillic"
        : "Только латиница, цифры и базовые знаки — консоль загрузки не показывает кириллицу";
    }
    if (kind === "folder") {
      var trimmed = val.trim();
      if (trimmed !== "") {
        var parts = trimmed.split("/");
        for (var i = 0; i < parts.length; i++) {
          var seg = parts[i].trim();
          if (!seg || seg === "." || seg === "..") {
            return en
              ? "Invalid folder path (use names separated by “/”, without “..” or empty segments)"
              : "Некорректный путь каталога (используйте имена через «/», без «..» и пустых сегментов)";
          }
        }
      }
    }
    return "";
  }

  var forms = [];
  fields.forEach(function (input) {
    var form = input.form;
    if (form && forms.indexOf(form) === -1) forms.push(form);
  });

  forms.forEach(function (form) {
    var formFields = Array.prototype.slice.call(form.querySelectorAll("[data-ascii-field]"));
    var saveBtn = form.querySelector("button");

    function checkForm() {
      var firstBad = null;
      formFields.forEach(function (input) {
        var msg = validateValue(input.value, input.dataset.asciiField);
        input.classList.toggle("is-invalid", !!msg);
        input.setAttribute("aria-invalid", msg ? "true" : "false");
        var errId = input.id ? input.id + "-error" : "";
        var errEl = errId ? document.getElementById(errId) : null;
        if (errEl) {
          errEl.textContent = msg;
          errEl.hidden = !msg;
        }
        if (msg && !firstBad) firstBad = input;
      });
      if (saveBtn) saveBtn.disabled = !!firstBad;
      return firstBad;
    }

    form.addEventListener("input", checkForm);
    form.addEventListener("submit", function (e) {
      var bad = checkForm();
      if (bad) {
        e.preventDefault();
        bad.focus();
      }
    });
    checkForm();
  });
})();

// Multi-select mode for removing items and folders from the menu draft.
(function () {
  var activeCancel = null;

  function initMenuSelect() {
    activeCancel = null;
    var tree = document.querySelector(".menu-tree");
    var list = document.getElementById("menu-items");
    if (!tree || !list) return;
    var defaultFoot = tree.querySelector("[data-menu-select-default]");
    var enterBtn = tree.querySelector("[data-menu-select-enter]");
    var bar = tree.querySelector("[data-menu-select-bar]");
    if (!defaultFoot || !enterBtn || !bar) return;

    var countEl = bar.querySelector("[data-menu-select-count]");
    var inputsBox = bar.querySelector("[data-menu-select-inputs]");
    var allBtn = bar.querySelector("[data-menu-select-all]");
    var clearBtn = bar.querySelector("[data-menu-select-clear]");
    var cancelBtn = bar.querySelector("[data-menu-select-cancel]");
    var submitBtn = bar.querySelector("[data-menu-select-submit]");
    var baseLabel = submitBtn ? (submitBtn.dataset.label || submitBtn.textContent) : "";

    var selecting = false;
    var selected = Object.create(null);

    function getItemLines() {
      return Array.prototype.slice.call(list.querySelectorAll(".tree-line[data-key]"));
    }

    function getFolderLines() {
      return Array.prototype.slice.call(list.querySelectorAll(".tree-line[data-folder-path]"));
    }

    function folderDescendantKeys(folderPath) {
      var prefix = folderPath + "/";
      var keys = [];
      getItemLines().forEach(function (line) {
        var f = line.dataset.parentFolder || "";
        if (f === folderPath || f.indexOf(prefix) === 0) {
          keys.push(line.dataset.key);
        }
      });
      return keys;
    }

    function selectedKeys() {
      return Object.keys(selected);
    }

    function syncUI() {
      tree.classList.toggle("is-selecting", selecting);
      defaultFoot.hidden = selecting;
      bar.hidden = !selecting;

      getItemLines().forEach(function (line) {
        var key = line.dataset.key;
        var on = !!selected[key];
        line.classList.toggle("is-checked", selecting && on);
        var cb = line.querySelector("[data-tree-check-item]");
        if (cb) cb.checked = on;
      });

      getFolderLines().forEach(function (line) {
        var path = line.dataset.folderPath;
        var keys = folderDescendantKeys(path);
        var cnt = 0;
        keys.forEach(function (k) { if (selected[k]) cnt++; });
        var allOn = keys.length > 0 && cnt === keys.length;
        var partial = cnt > 0 && cnt < keys.length;
        line.classList.toggle("is-checked", selecting && allOn);
        line.classList.toggle("is-partial", selecting && partial);
        var cb = line.querySelector("[data-tree-check-folder]");
        if (cb) {
          cb.checked = allOn;
          cb.indeterminate = partial;
        }
      });

      var count = selectedKeys().length;
      if (countEl) countEl.textContent = String(count);
      if (submitBtn) {
        submitBtn.disabled = count === 0;
        submitBtn.textContent = count > 0 ? baseLabel + " (" + count + ")" : baseLabel;
      }
    }

    function enterMode() {
      if (enterBtn.disabled) return;
      selecting = true;
      selected = Object.create(null);
      activeCancel = exitMode;
      syncUI();
    }

    function exitMode() {
      selecting = false;
      selected = Object.create(null);
      if (activeCancel === exitMode) activeCancel = null;
      syncUI();
    }

    function toggleItem(key) {
      if (selected[key]) delete selected[key];
      else selected[key] = true;
      syncUI();
    }

    function toggleFolder(folderPath) {
      var keys = folderDescendantKeys(folderPath);
      if (!keys.length) return;
      var allOn = keys.every(function (k) { return !!selected[k]; });
      keys.forEach(function (k) {
        if (allOn) delete selected[k];
        else selected[k] = true;
      });
      syncUI();
    }

    enterBtn.addEventListener("click", enterMode);
    if (cancelBtn) cancelBtn.addEventListener("click", exitMode);
    if (allBtn) {
      allBtn.addEventListener("click", function () {
        getItemLines().forEach(function (line) { selected[line.dataset.key] = true; });
        syncUI();
      });
    }
    if (clearBtn) {
      clearBtn.addEventListener("click", function () {
        selected = Object.create(null);
        syncUI();
      });
    }

    list.addEventListener("click", function (event) {
      if (!selecting) return;
      var line = event.target.closest(".tree-line[data-key], .tree-line[data-folder-path]");
      if (!line) return;
      if (event.target.matches("[data-tree-check-item], [data-tree-check-folder]")) return;
      event.preventDefault();
      if (line.dataset.key) toggleItem(line.dataset.key);
      else if (line.dataset.folderPath) toggleFolder(line.dataset.folderPath);
    });

    list.addEventListener("change", function (event) {
      if (!selecting) return;
      var target = event.target;
      if (target.matches("[data-tree-check-item]")) {
        toggleItem(target.dataset.treeCheckItem);
      } else if (target.matches("[data-tree-check-folder]")) {
        toggleFolder(target.dataset.treeCheckFolder);
      }
    });

    bar.addEventListener("submit", function (event) {
      var keys = selectedKeys();
      if (!keys.length) {
        event.preventDefault();
        return;
      }
      if (inputsBox) {
        inputsBox.innerHTML = "";
        keys.forEach(function (k) {
          var inp = document.createElement("input");
          inp.type = "hidden";
          inp.name = "key";
          inp.value = k;
          inputsBox.appendChild(inp);
        });
      }
    });

    syncUI();
  }

  document.addEventListener("keydown", function (event) {
    if (event.key === "Escape" && activeCancel) {
      activeCancel();
    }
  });
  function initMenuDirtyForms() {
    document.querySelectorAll("form[data-menu-dirty-form]").forEach(function (f) {
      if (f._ombDirtyBound) return;
      f._ombDirtyBound = true;
      var btn = f.querySelector('button:not([type]), button[type="submit"]');
      if (!btn) return;
      function snap() {
        var fd = new FormData(f);
        var pairs = [];
        fd.forEach(function (v, k) {
          if (k === "csrf") return;
          pairs.push(k + "=" + String(v));
        });
        return pairs.join("\n");
      }
      var init = snap();
      function sync() {
        var unchanged = snap() === init;
        var invalid = false;
        f.querySelectorAll("input[required], select[required], textarea[required]").forEach(function (el) {
          if (!el.disabled && !String(el.value || "").trim()) invalid = true;
        });
        btn.disabled = unchanged || invalid;
      }
      sync();
      f.addEventListener("input", sync);
      f.addEventListener("change", sync);
    });
  }

  document.addEventListener("omb:menu-editor-refresh", function () {
    initMenuSelect();
    initMenuDirtyForms();
  });
  initMenuSelect();
  initMenuDirtyForms();
})();
