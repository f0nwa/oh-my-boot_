// Installation creation & edit form: evaluates Windows answer compatibility live
// against the selected image's install.wim metadata, sorts scripts, enforces warning
// confirmation, keeps steps capped at 5 visible items with expand/collapse, and
// activates per-step search only when more than 5 items exist.
(function () {
  var form = document.getElementById("installation-form");
  if (!form) return;
  var en = document.documentElement.lang === "en";
  var title = form.querySelector('input[name="title"]');
  var folder = form.querySelector('input[name="folder"]');
  var titleError = document.getElementById("i-title-error");
  var folderError = document.getElementById("i-folder-error");
  var asciiRe = /^[\x20-\x7E]*$/;
  var submitBtns = Array.from(form.querySelectorAll("#install-submit-menu, #install-submit"));
  if (!submitBtns.length) {
    var fallbackBtn = form.querySelector('button[type="submit"], button.btn-primary');
    if (fallbackBtn) submitBtns.push(fallbackBtn);
  }
  submitBtns.forEach(function (btn) {
    btn.dataset.defaultLabel = btn.textContent;
  });
  var titleEdited = title.value !== "";
  title.addEventListener("input", function () { titleEdited = true; });

  function validateMenuText(val, isFolder) {
    if (!asciiRe.test(val)) {
      return en
        ? "Use Latin letters, digits, and basic punctuation — the boot console cannot show Cyrillic"
        : "Только латиница, цифры и базовые знаки — консоль загрузки не показывает кириллицу";
    }
    if (isFolder) {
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

  function applyFieldValidation(input, errEl, isFolder) {
    if (!input) return true;
    var msg = validateMenuText(input.value, isFolder);
    input.classList.toggle("is-invalid", !!msg);
    input.setAttribute("aria-invalid", msg ? "true" : "false");
    if (errEl) {
      errEl.textContent = msg;
      errEl.hidden = !msg;
    }
    return !msg;
  }

  function composeMenuTitle(osTitle, scriptTitle) {
    osTitle = (osTitle || "").trim();
    scriptTitle = (scriptTitle || "").trim();
    if (!osTitle) return scriptTitle;
    if (!scriptTitle) return osTitle;

    var cleanScript = scriptTitle;
    var osWords = osTitle.split(/\s+/);
    var prefixes = [osTitle.toLowerCase()];
    if (osWords.length >= 2) {
      prefixes.push((osWords[0] + " " + osWords[1]).toLowerCase());
    }
    prefixes.push(osWords[0].toLowerCase());

    for (var i = 0; i < prefixes.length; i++) {
      var p = prefixes[i];
      if (cleanScript.toLowerCase().indexOf(p) === 0) {
        cleanScript = cleanScript.slice(p.length).replace(/^[\s\-–—:_/]+/, "").trim();
        break;
      }
    }

    if (!cleanScript) return osTitle;
    var combined = osTitle + " - " + cleanScript;
    if (combined.length > 80) {
      combined = combined.slice(0, 80).trim();
    }
    return combined;
  }

  var EDITION_ALIASES = {
    home: ["Core"],
    home_n: ["CoreN"],
    home_single: ["CoreSingleLanguage"],
    education: ["Education"],
    education_n: ["EducationN"],
    pro: ["Professional"],
    pro_n: ["ProfessionalN"],
    pro_education: ["ProfessionalEducation"],
    pro_education_n: ["ProfessionalEducationN"],
    pro_workstations: ["ProfessionalWorkstation"],
    pro_workstations_n: ["ProfessionalWorkstationN"],
    enterprise: ["Enterprise"],
    enterprise_n: ["EnterpriseN"]
  };

  var expandedSteps = {};

  function checked(name) { return form.querySelector('input[name="' + name + '"]:checked'); }
  function text(id, value) { var el = document.getElementById(id); if (el) el.textContent = value; }
  function parseJSON(str, fallback) {
    if (!str) return fallback;
    try {
      var val = JSON.parse(str);
      return val === null || val === undefined ? fallback : val;
    } catch (_) {
      return fallback;
    }
  }
  function containsFold(list, val) {
    var want = (val || "").trim().toLowerCase();
    if (!want || !list || !list.length) return false;
    return list.some(function (x) { return (x || "").trim().toLowerCase() === want; });
  }
  function editionMatches(targetEdition, imgEdition) {
    var want = (targetEdition || "").trim().toLowerCase();
    var have = (imgEdition || "").trim().toLowerCase();
    if (!want || !have) return false;
    if (want === have) return true;
    var aliases = EDITION_ALIASES[want] || [];
    return aliases.some(function (a) { return a.toLowerCase() === have; });
  }
  function uniqueNonEmpty(list) {
    var seen = {}, out = [];
    list.forEach(function (v) {
      var s = (v || "").trim();
      var k = s.toLowerCase();
      if (s && !seen[k]) { seen[k] = true; out.push(s); }
    });
    return out;
  }

  function evaluateCompatibility(target, wim) {
    var res = { status: "compatible", errors: [], warnings: [], summary: "" };
    if (!wim || !wim.known || !wim.images || !wim.images.length) {
      return res;
    }
    if ((target.partition_layout || "").toUpperCase() === "MBR") {
      res.warnings.push(en
        ? "Script specifies MBR partitioning; UEFI network boot installation will fail"
        : "В скрипте выбрана разметка MBR; при сетевой загрузке в режиме UEFI установка завершится ошибкой");
    }

    var candidates = wim.images;
    var archs = target.architectures || [];
    if (archs.length) {
      var archMatched = candidates.filter(function (img) { return containsFold(archs, img.architecture); });
      if (!archMatched.length) {
        res.status = "incompatible";
        var haveArchs = uniqueNonEmpty(wim.images.map(function (img) { return img.architecture; })).join(", ");
        res.errors.push(en
          ? "Script targets " + archs.join(", ") + ", image has " + haveArchs
          : "Скрипт рассчитан на " + archs.join(", ") + ", а в образе — " + haveArchs);
        return res;
      }
      candidates = archMatched;
    }

    var matched = candidates;
    var mode = target.image_mode || "any";
    if (mode === "index") {
      matched = candidates.filter(function (img) { return img.index === target.image_index; });
      if (!matched.length) {
        res.status = "incompatible";
        res.errors.push(en
          ? "Image index " + target.image_index + " not found (total editions: " + wim.images.length + ")"
          : "В образе нет индекса " + target.image_index + " (всего редакций: " + wim.images.length + ")");
        return res;
      }
    } else if (mode === "name") {
      var wantName = (target.image_name || "").trim().toLowerCase();
      matched = candidates.filter(function (img) {
        return (img.name || "").trim().toLowerCase() === wantName ||
               (img.display_name || "").trim().toLowerCase() === wantName;
      });
      if (!matched.length) {
        res.status = "incompatible";
        res.errors.push(en
          ? "Edition “" + target.image_name + "” not found in image"
          : "В образе нет редакции «" + target.image_name + "»");
        return res;
      }
    } else if (mode === "edition") {
      matched = candidates.filter(function (img) { return editionMatches(target.edition_id, img.edition_id); });
      if (!matched.length) {
        var edLabel = target.edition_label || target.edition_id;
        var hasEditionMeta = candidates.some(function (img) { return !!(img.edition_id || "").trim(); });
        if (!hasEditionMeta) {
          matched = candidates;
          res.warnings.push(en
            ? "The image metadata does not specify an Edition ID; selecting “" + edLabel + "” may not match — index 1 or no edition filter is recommended for golden images"
            : "В метаданных образа не указана редакция (Edition ID); выбор «" + edLabel + "» может не сработать — для золотых образов рекомендуется выбор по индексу 1 или без привязки к редакции");
        } else {
          var avail = uniqueNonEmpty(candidates.map(function (img) { return img.edition_id; })).join(", ");
          res.status = "incompatible";
          res.errors.push(en
            ? "Edition " + edLabel + " not found in image (available: " + avail + ")"
            : "В образе нет редакции " + edLabel + " (доступно: " + avail + ")");
          return res;
        }
      }
    }

    if (target.win11_only) {
      var knownBuilds = matched.filter(function (img) { return (img.build || 0) > 0; });
      if (knownBuilds.length && knownBuilds.every(function (img) { return img.build < 22000; })) {
        res.warnings.push(en
          ? "Script enables Windows 11 requirement bypasses (TPM/Secure Boot/RAM), while image is build " + knownBuilds[0].build + " (Windows 10)"
          : "Скрипт содержит обход требований Windows 11 (TPM/Secure Boot/RAM), а выбранный образ имеет build " + knownBuilds[0].build + " (Windows 10)");
      }
    }

    var targetLang = (target.image_language || "").trim();
    if (targetLang) {
      var hasLangMeta = matched.some(function (img) { return img.languages && img.languages.length; });
      if (hasLangMeta) {
        var hasLang = matched.some(function (img) {
          return containsFold(img.languages, targetLang) ||
                 (img.default_language || "").trim().toLowerCase() === targetLang.toLowerCase();
        });
        if (!hasLang) {
          var availLangs = uniqueNonEmpty([].concat.apply([], matched.map(function (img) { return img.languages || []; }))).join(", ");
          res.warnings.push(en
            ? "Script language " + targetLang + " not found in image (available: " + availLangs + ")"
            : "Язык скрипта " + targetLang + " не найден в образе (доступны: " + availLangs + ")");
        }
      }
    }

    if (matched.length === 1) {
      var m = matched[0];
      var mName = (m.display_name || m.name || m.edition_id || "").trim();
      res.summary = en
        ? "Index " + m.index + " · " + mName + " · " + m.architecture
        : "Индекс " + m.index + " · " + mName + " · " + m.architecture;
    } else {
      res.summary = en
        ? "Matching editions in image: " + matched.length
        : "Подходит редакций в образе: " + matched.length;
    }
    if (res.warnings.length) res.status = "warning";
    return res;
  }

  function syncPackages() {
    form.querySelectorAll('input[name="package"]').forEach(function (pkg) {
      var infs = form.querySelectorAll('input[name="inf"][data-package="' + pkg.value + '"]');
      var selected = 0;
      infs.forEach(function (inf) { if (inf.checked) selected++; });
      pkg.checked = infs.length > 0 && selected === infs.length;
      pkg.indeterminate = selected > 0 && selected < infs.length;
      var cntEl = form.querySelector('[data-pkg-inf-count="' + pkg.value + '"]');
      if (cntEl) {
        var total = parseInt(cntEl.dataset.pkgInfTotal || String(infs.length), 10) || infs.length;
        cntEl.textContent = selected > 0 ? (selected + " / " + total + " INF") : (total + " INF");
      }
    });
    var drvCountEl = document.getElementById("winpe-drv-count");
    var drvClearBtn = document.getElementById("winpe-drv-clear");
    if (drvCountEl || drvClearBtn) {
      var checkedInfs = form.querySelectorAll('#windows-drivers input[name="inf"]:checked').length;
      if (drvCountEl) {
        drvCountEl.textContent = checkedInfs > 0 ? ((en ? "Selected INF: " : "Выбрано INF: ") + checkedInfs) : "";
      }
      if (drvClearBtn) {
        drvClearBtn.hidden = checkedInfs === 0;
      }
    }
  }
  var winpeDrvClearBtn = document.getElementById("winpe-drv-clear");
  if (winpeDrvClearBtn) {
    winpeDrvClearBtn.addEventListener("click", function () {
      form.querySelectorAll('#windows-drivers input[name="inf"], #windows-drivers input[name="package"]').forEach(function (cb) {
        cb.checked = false;
        cb.indeterminate = false;
      });
      update();
    });
  }

  function updateStepVisibility(stepKey, searchID) {
    var list = form.querySelector('[data-step-list="' + stepKey + '"]');
    if (!list) return;
    var items = Array.from(list.querySelectorAll('[data-step-item="' + stepKey + '"]'));
    var search = document.getElementById(searchID);
    var moreBtn = form.querySelector('[data-step-more="' + stepKey + '"]');
    var hasMany = items.length > 5;
    if (search) {
      search.hidden = !hasMany;
      search.disabled = !hasMany;
    }
    var query = (search && !search.disabled) ? search.value.trim().toLowerCase() : "";
    var expanded = !!expandedSteps[stepKey];

    var hiddenCount = 0;
    items.forEach(function (item, idx) {
      var isChecked = !!item.querySelector('input:checked');
      var haystack = ((item.dataset.search || "") + " " + (item.textContent || "")).toLowerCase();
      var show;
      if (query) {
        show = haystack.indexOf(query) !== -1 || isChecked;
      } else {
        show = expanded || idx < 5 || isChecked;
      }
      item.hidden = !show;
      if (!show) hiddenCount++;
    });

    if (moreBtn) {
      if (!hasMany || query) {
        moreBtn.hidden = true;
      } else if (!expanded && hiddenCount === 0) {
        moreBtn.hidden = true;
      } else {
        moreBtn.hidden = false;
        moreBtn.textContent = expanded
          ? (moreBtn.dataset.lessLabel || (en ? "Show fewer" : "Свернуть"))
          : ((moreBtn.dataset.moreLabel || (en ? "Show more" : "Показать ещё")) + " " + hiddenCount);
      }
    }
  }

  function normalizeWIMArch(arch) {
    var v = (arch || "").trim().toLowerCase();
    if (v === "amd64" || v === "x64" || v === "x86_64") return "amd64";
    if (v === "x86" || v === "i386") return "x86";
    if (v === "arm64" || v === "aarch64") return "arm64";
    return v;
  }

  function uniqueWIMArchs(wim) {
    if (!wim || !wim.images || !wim.images.length) return [];
    var seen = {}, out = [];
    wim.images.forEach(function (img) {
      var a = normalizeWIMArch(img.architecture);
      if (a && !seen[a]) { seen[a] = true; out.push(a); }
    });
    return out;
  }

  function wimServicingBase(build) {
    if (build >= 19041 && build <= 19045) return 19041;
    if (build === 22621 || build === 22631) return 22621;
    if (build >= 26100 && build < 26400) return 26100;
    return build;
  }

  function maxWIMBuild(wim) {
    if (!wim || !wim.images || !wim.images.length) return 0;
    var best = 0;
    wim.images.forEach(function (img) {
      if ((img.build || 0) > best) best = img.build;
    });
    return best;
  }

  var wimPanel = document.getElementById("windows-wim-components");
  var customWinPEPanel = document.getElementById("custom-winpe-panel");
  var customWinPESlot = document.getElementById("custom-winpe-slot");
  var customWinPERadiosWrap = document.getElementById("custom-winpe-profile-radios");
  var bootInput = document.getElementById("boot-image-input");
  var instInput = document.getElementById("install-image-input");
  var isoSection = document.getElementById("iso-source-section");
  var wimRadiosWrap = document.getElementById("wim-profile-radios");
  var bootCatalogRaw = wimPanel ? parseJSON(wimPanel.dataset.bootImages, []) : [];
  var installCatalogRaw = wimPanel ? parseJSON(wimPanel.dataset.installImages, []) : [];
  var bootCatalog = Array.isArray(bootCatalogRaw) ? bootCatalogRaw : [];
  var installCatalog = Array.isArray(installCatalogRaw) ? installCatalogRaw : [];
  var isEditPage = !!(wimPanel && wimPanel.dataset.editMode === "1");
  var initialCheckedProfile = checked("boot_profile_id");
  var sourceMode = (initialCheckedProfile && initialCheckedProfile.dataset.kind === "windows_wim")
    ? "wim"
    : (initialCheckedProfile && initialCheckedProfile.dataset.kind === "custom_winpe_wim")
      ? "custom_winpe"
      : "iso";
  var lastISORadioValue = (initialCheckedProfile && initialCheckedProfile.dataset.kind !== "windows_wim" && initialCheckedProfile.dataset.kind !== "custom_winpe_wim") ? initialCheckedProfile.value : "";

  function el(tag, cls, txt) {
    var node = document.createElement(tag);
    if (cls) node.className = cls;
    if (txt !== undefined && txt !== null) node.textContent = txt;
    return node;
  }

  function findBootByID(idStr) {
    var id = parseInt(idStr || "0", 10);
    if (!id) return null;
    for (var i = 0; i < bootCatalog.length; i++) {
      if (bootCatalog[i].id === id) return bootCatalog[i];
    }
    return null;
  }

  function findInstallByID(idStr) {
    var id = parseInt(idStr || "0", 10);
    if (!id) return null;
    for (var i = 0; i < installCatalog.length; i++) {
      if (installCatalog[i].id === id) return installCatalog[i];
    }
    return null;
  }

  function findISOBootMeta(profile) {
    if (!profile) return null;
    var wpID = parseInt(profile.dataset.windowsProfile || "0", 10);
    if (wpID > 0) {
      for (var i = 0; i < bootCatalog.length; i++) {
        if (bootCatalog[i].source_kind === "iso" && bootCatalog[i].windows_profile_id === wpID) {
          return bootCatalog[i];
        }
      }
    }
    var wim = profile.dataset.wim ? parseJSON(profile.dataset.wim, null) : null;
    var archs = uniqueWIMArchs(wim);
    return {
      title: profile.dataset.isoTitle || profile.dataset.title || "",
      path: profile.dataset.isoPath || "",
      storage_name: profile.dataset.storage || "",
      arch: archs.length ? archs[0] : "",
      build: maxWIMBuild(wim),
      has_setup_exe: true,
      wim_info: wim
    };
  }

  function formatPathStorage(filePath, storageName, sizeText) {
    var parts = [];
    if (filePath) parts.push(filePath);
    if (storageName) parts.push(storageName);
    if (sizeText) parts.push(sizeText);
    return parts.join(" · ");
  }

  function formatArchBuild(arch, build) {
    var parts = [];
    if (arch) parts.push(arch);
    if (build > 0) parts.push("build " + build);
    return parts.join(" · ");
  }

  function editionsLabel(count, summary) {
    if (!summary && !count) return "";
    if (summary && count > 1) {
      return count + (en ? " ed." : " ред.") + " (" + summary + ")";
    }
    return summary || (count + (en ? " ed." : " ред."));
  }

  function selectWIMProfileForInstall(installID) {
    if (!wimRadiosWrap) return null;
    var target = String(installID || "");
    var radios = Array.from(wimRadiosWrap.querySelectorAll('input[type="radio"][name="boot_profile_id"]'));
    var match = radios.find(function (r) { return !r.disabled && r.dataset.installImage === target; });
    if (!match) match = radios.find(function (r) { return !r.disabled; });
    if (match) {
      match.checked = true;
      return match;
    }
    return null;
  }

  function selectCustomWinPEProfileForBoot(bootID) {
    if (!customWinPERadiosWrap) return null;
    var target = String(bootID || "");
    var radios = Array.from(customWinPERadiosWrap.querySelectorAll('input[type="radio"][name="boot_profile_id"]'));
    var match = radios.find(function (r) { return !r.disabled && r.dataset.bootImage === target; });
    if (!match) match = radios.find(function (r) { return !r.disabled; });
    if (match) {
      match.checked = true;
      return match;
    }
    return null;
  }

  function renderSlotCard(container, opts) {
    if (!container) return;
    container.textContent = "";
    container.className = "wim-slot" +
      (opts.isOverride ? " is-override" : "") +
      (opts.isEmpty ? " is-empty" : "");
    container.title = opts.tooltip || "";

    var role = el("div", "wim-slot-role");
    if (opts.roleName) {
      role.appendChild(el("span", "wim-slot-role-name", opts.roleName));
    }
    if (opts.roleFile) {
      role.appendChild(el("span", "wim-slot-role-file", opts.roleFile));
    }
    container.appendChild(role);

    var main = el("div", "wim-slot-main");
    main.appendChild(el("span", "wim-slot-title", opts.title));
    if (opts.fileLine) {
      main.appendChild(el("span", "wim-slot-file", opts.fileLine));
    }
    container.appendChild(main);

    var meta = el("span", "wim-slot-meta" + (opts.metaState === "warn" ? " is-warn" : (opts.metaState === "bad" ? " is-bad" : "")));
    if (opts.metaState === "warn") {
      meta.appendChild(el("span", "dot dot-accent"));
      meta.appendChild(el("span", "", opts.metaText || ""));
    } else if (opts.metaState === "bad") {
      meta.appendChild(el("span", "dot dot-error"));
      meta.appendChild(el("span", "", opts.metaText || ""));
    } else if (opts.metaText) {
      meta.textContent = opts.metaText;
    }
    container.appendChild(meta);

    var actions = el("div", "wim-slot-actions");
    if (opts.canReset) {
      var resetBtn = el("button", "btn btn-sm btn-ghost", en ? "From ISO" : "Из ISO");
      resetBtn.type = "button";
      resetBtn.dataset.wimReset = opts.kind;
      actions.appendChild(resetBtn);
    }
    if (opts.canPick) {
      var pickBtn = el("button", "btn btn-sm", opts.pickLabel);
      pickBtn.type = "button";
      pickBtn.dataset.wimPick = opts.kind;
      actions.appendChild(pickBtn);
    }
    if (opts.emptyLinkHref) {
      var lnk = el("a", "btn btn-sm", opts.emptyLinkLabel);
      lnk.href = opts.emptyLinkHref;
      actions.appendChild(lnk);
    }
    if (opts.fixedNote) {
      actions.appendChild(el("span", "muted wim-slot-fixed", opts.fixedNote));
    }
    container.appendChild(actions);
  }

  function syncModeUI() {
    var modeBtns = form.querySelectorAll("[data-source-mode]");
    modeBtns.forEach(function (btn) {
      var active = btn.dataset.sourceMode === sourceMode;
      btn.classList.toggle("is-active", active);
      if (btn.getAttribute("role") === "tab") {
        btn.setAttribute("aria-selected", active ? "true" : "false");
      } else {
        btn.setAttribute("aria-pressed", active ? "true" : "false");
      }
    });
    if (isoSection) {
      isoSection.hidden = sourceMode !== "iso";
    }
    var isoRadios = isoSection ? isoSection.querySelectorAll('input[type="radio"][name="boot_profile_id"]') : [];
    isoRadios.forEach(function (r) {
      r.required = sourceMode === "iso";
    });
  }

  function setSourceMode(nextMode) {
    if (isEditPage || nextMode === sourceMode) return;
    var cur = checked("boot_profile_id");
    if (cur && cur.dataset.kind !== "windows_wim" && cur.dataset.kind !== "custom_winpe_wim") {
      lastISORadioValue = cur.value;
    }
    if (isoSection) {
      isoSection.querySelectorAll('input[type="radio"][name="boot_profile_id"]:checked').forEach(function (r) {
        r.checked = false;
      });
    }
    if (wimRadiosWrap) {
      wimRadiosWrap.querySelectorAll('input[type="radio"][name="boot_profile_id"]:checked').forEach(function (r) {
        r.checked = false;
      });
    }
    if (customWinPERadiosWrap) {
      customWinPERadiosWrap.querySelectorAll('input[type="radio"][name="boot_profile_id"]:checked').forEach(function (r) {
        r.checked = false;
      });
    }
    if (nextMode === "wim") {
      sourceMode = "wim";
      var pickedInst = findInstallByID(instInput ? instInput.value : "0") || installCatalog[0] || null;
      if (pickedInst) {
        if (instInput) instInput.value = String(pickedInst.id);
        selectWIMProfileForInstall(pickedInst.id);
      } else if (instInput) {
        instInput.value = "0";
      }
      if (bootInput && (!bootInput.value || bootInput.value === "0")) {
        var firstGood = bootCatalog.find(function (b) { return b.has_setup_exe; }) || bootCatalog[0] || null;
        bootInput.value = firstGood ? String(firstGood.id) : "0";
      }
    } else if (nextMode === "custom_winpe") {
      sourceMode = "custom_winpe";
      if (instInput) instInput.value = "0";
      var fileBoots = bootCatalog.filter(function (b) { return b.source_kind === "file"; });
      var pickedBoot = findBootByID(bootInput ? bootInput.value : "0");
      if (!pickedBoot || pickedBoot.source_kind !== "file") {
        pickedBoot = fileBoots[0] || null;
      }
      if (pickedBoot) {
        if (bootInput) bootInput.value = String(pickedBoot.id);
        selectCustomWinPEProfileForBoot(pickedBoot.id);
      } else if (bootInput) {
        bootInput.value = "0";
      }
    } else {
      sourceMode = "iso";
      if (isoSection) {
        var targetRadio = null;
        if (lastISORadioValue) {
          targetRadio = Array.from(isoSection.querySelectorAll('input[type="radio"][name="boot_profile_id"]')).find(function (r) {
            return r.value === lastISORadioValue && !r.disabled;
          });
        }
        if (!targetRadio) {
          targetRadio = Array.from(isoSection.querySelectorAll('input[type="radio"][name="boot_profile_id"]')).find(function (r) {
            return !r.disabled;
          });
        }
        if (targetRadio) targetRadio.checked = true;
      }
      if (bootInput) bootInput.value = "0";
      if (instInput) instInput.value = "0";
    }
    titleEdited = false;
    update();
  }

  function syncCustomWinPESelector(isCustomWim, profile) {
    if (customWinPEPanel) {
      customWinPEPanel.hidden = !isCustomWim;
      customWinPEPanel.disabled = !isCustomWim;
    }
    if (!isCustomWim || !customWinPESlot) return null;
    var bootID = (profile && profile.dataset.bootImage) ? profile.dataset.bootImage : (bootInput ? bootInput.value : "0");
    var bootItem = findBootByID(bootID);
    if (bootItem && bootInput) {
      bootInput.value = String(bootItem.id);
    }
    if (bootItem) {
      var cParts = [];
      var cAB = formatArchBuildShort(bootItem.arch, bootItem.build);
      if (cAB) cParts.push(cAB);
      if (bootItem.storage_name) cParts.push(bootItem.storage_name);
      var cFileParts = [];
      if (bootItem.path) cFileParts.push(bootItem.path);
      if (bootItem.size_text) cFileParts.push(bootItem.size_text);
      renderSlotCard(customWinPESlot, {
        kind: "custom_boot",
        roleName: en ? "Boot environment" : "Среда загрузки",
        roleFile: "boot.wim",
        title: bootItem.title,
        fileLine: cFileParts.join(" · "),
        metaText: cParts.join(" · "),
        tooltip: formatPathStorage(bootItem.path, bootItem.storage_name, bootItem.size_text),
        canPick: !isEditPage,
        pickLabel: en ? "Change…" : "Изменить…",
        fixedNote: isEditPage ? (en ? "Fixed for this entry" : "Закреплён за загрузкой") : ""
      });
    } else {
      renderSlotCard(customWinPESlot, {
        kind: "custom_boot",
        roleName: en ? "Boot environment" : "Среда загрузки",
        roleFile: "boot.wim",
        title: en ? "No standalone boot.wim uploaded" : "Нет загруженных boot.wim",
        metaText: en ? "required" : "обязательно",
        metaState: "bad",
        isEmpty: true,
        emptyLinkHref: "/images?tab=boot",
        emptyLinkLabel: en ? "Upload…" : "Загрузить…"
      });
    }
    return bootItem;
  }

  function syncWIMComponentSelectors(windows, isBareWim, profile) {
    if (wimPanel) {
      wimPanel.hidden = !windows;
      wimPanel.disabled = !windows;
    }
    if (!windows || !bootInput || !instInput) {
      return { bootItem: null, instItem: null, activeWIM: null };
    }
    var targetInstallID = (profile && profile.dataset.installImage) ? profile.dataset.installImage : "";
    if (isBareWim) {
      if (targetInstallID && (!instInput.value || instInput.value === "0" || isEditPage)) {
        instInput.value = targetInstallID;
      }
      if (!bootInput.value || bootInput.value === "0") {
        var firstGood = bootCatalog.find(function (b) { return b.has_setup_exe; }) || bootCatalog[0] || null;
        if (firstGood) bootInput.value = String(firstGood.id);
      }
    } else if (profile) {
      // Avoid redundant self-override when switching ISO to one matching boot_image_id
      var curBoot = findBootByID(bootInput.value);
      var wpID = parseInt(profile.dataset.windowsProfile || "0", 10);
      if (curBoot && curBoot.source_kind === "iso" && wpID > 0 && curBoot.windows_profile_id === wpID) {
        bootInput.value = "0";
      }
    }

    var bootItem = findBootByID(bootInput.value);
    var instItem = findInstallByID(instInput.value);
    var activeWIM = null;
    if (instItem && instItem.wim_info && instItem.wim_info.known) {
      activeWIM = instItem.wim_info;
    } else if (profile && profile.dataset.wim) {
      activeWIM = parseJSON(profile.dataset.wim, null);
    }

    var isoMeta = !isBareWim ? findISOBootMeta(profile) : null;
    var bootSlot = document.getElementById("wim-boot-slot");
    var instSlot = document.getElementById("wim-install-slot");

    if (bootItem) {
      var bMetaParts = [];
      var bAB = formatArchBuildShort(bootItem.arch, bootItem.build);
      if (bAB) bMetaParts.push(bAB);
      bMetaParts.push(bootItem.source_kind === "file" ? (en ? "File" : "Файл") : "ISO");
      if (bootItem.storage_name) bMetaParts.push(bootItem.storage_name);
      var bFileParts = [];
      if (bootItem.path) bFileParts.push(bootItem.path);
      if (bootItem.size_text) bFileParts.push(bootItem.size_text);
      renderSlotCard(bootSlot, {
        kind: "boot",
        roleName: en ? "Boot environment" : "Среда загрузки",
        roleFile: "boot.wim",
        title: bootItem.title,
        fileLine: bFileParts.join(" · "),
        metaText: bootItem.has_setup_exe ? bMetaParts.join(" · ") : (en ? "WinPE only" : "только WinPE"),
        metaState: bootItem.has_setup_exe ? "" : "warn",
        tooltip: formatPathStorage(bootItem.path, bootItem.storage_name, bootItem.size_text),
        isOverride: !isBareWim,
        canPick: true,
        pickLabel: en ? "Change…" : "Изменить…",
        canReset: !isBareWim
      });
    } else if (!isBareWim) {
      var curMetaParts = [];
      var curAB = isoMeta ? formatArchBuildShort(isoMeta.arch, isoMeta.build) : "";
      if (curAB) curMetaParts.push(curAB);
      if (isoMeta && isoMeta.storage_name) curMetaParts.push(isoMeta.storage_name);
      renderSlotCard(bootSlot, {
        kind: "boot",
        roleName: en ? "Boot environment" : "Среда загрузки",
        roleFile: "boot.wim",
        title: (isoMeta && isoMeta.title) ? isoMeta.title : (en ? "From selected ISO" : "Из выбранного ISO"),
        fileLine: isoMeta ? (isoMeta.path || "") : "",
        metaText: curMetaParts.join(" · ") || (en ? "default" : "по умолчанию"),
        tooltip: isoMeta ? formatPathStorage(isoMeta.path, isoMeta.storage_name, "") : "",
        canPick: bootCatalog.length > 0,
        pickLabel: en ? "Replace…" : "Заменить…"
      });
    } else {
      renderSlotCard(bootSlot, {
        kind: "boot",
        roleName: en ? "Boot environment" : "Среда загрузки",
        roleFile: "boot.wim",
        title: en ? "No ready boot.wim available" : "Нет готового boot.wim",
        metaText: en ? "required" : "обязательно",
        metaState: "bad",
        isEmpty: true,
        canPick: bootCatalog.length > 0,
        pickLabel: en ? "Select…" : "Выбрать…",
        emptyLinkHref: bootCatalog.length === 0 ? "/images?tab=boot" : "",
        emptyLinkLabel: en ? "Upload…" : "Загрузить…"
      });
    }

    if (instItem) {
      var iMetaParts = [];
      var iAB = formatArchBuildShort(instItem.arch, instItem.build);
      if (iAB) iMetaParts.push(iAB);
      iMetaParts.push(instItem.install_file === "install.esd" ? ".esd" : ".wim");
      if (instItem.storage_name) iMetaParts.push(instItem.storage_name);
      var edLbl = editionsLabel(instItem.edition_count, instItem.editions_summary);
      var iFileParts = [];
      if (edLbl) iFileParts.push(edLbl);
      if (instItem.path) iFileParts.push(instItem.path);
      if (instItem.size_text) iFileParts.push(instItem.size_text);
      var canPickInst = !(isEditPage && isBareWim);
      renderSlotCard(instSlot, {
        kind: "install",
        roleName: en ? "Install image" : "Образ установки",
        roleFile: instItem.install_file || "install.wim",
        title: instItem.title,
        fileLine: iFileParts.join(" · "),
        metaText: iMetaParts.join(" · "),
        tooltip: formatPathStorage(instItem.path, instItem.storage_name, instItem.size_text),
        isOverride: !isBareWim,
        canPick: canPickInst,
        pickLabel: en ? "Change…" : "Изменить…",
        canReset: !isBareWim,
        fixedNote: (!canPickInst) ? (en ? "Base source of this installation" : "Базовый источник этой загрузки") : ""
      });
    } else if (!isBareWim) {
      var isoWIM = profile && profile.dataset.wim ? parseJSON(profile.dataset.wim, null) : null;
      var isoInstMeta = [];
      var isoArchs = uniqueWIMArchs(isoWIM);
      var isoBuild = maxWIMBuild(isoWIM);
      var isoAB = formatArchBuildShort(isoArchs.length ? isoArchs[0] : "", isoBuild);
      if (isoAB) isoInstMeta.push(isoAB);
      if (isoMeta && isoMeta.storage_name) isoInstMeta.push(isoMeta.storage_name);
      var isoEdLine = [];
      if (isoWIM && isoWIM.images && isoWIM.images.length) {
        var names = uniqueNonEmpty(isoWIM.images.map(function (im) { return im.display_name || im.name || im.edition_id; }));
        var shortNames = names.slice(0, 2).join(", ") + (names.length > 2 ? "…" : "");
        isoEdLine.push(editionsLabel(isoWIM.images.length, shortNames));
      }
      if (isoMeta && isoMeta.path) isoEdLine.push(isoMeta.path);
      renderSlotCard(instSlot, {
        kind: "install",
        roleName: en ? "Install image" : "Образ установки",
        roleFile: "install.wim",
        title: (isoMeta && isoMeta.title) ? isoMeta.title : (en ? "From selected ISO" : "Из выбранного ISO"),
        fileLine: isoEdLine.join(" · "),
        metaText: isoInstMeta.join(" · ") || (en ? "default" : "по умолчанию"),
        tooltip: isoMeta ? formatPathStorage(isoMeta.path, isoMeta.storage_name, "") : "",
        canPick: installCatalog.length > 0,
        pickLabel: en ? "Replace…" : "Заменить…"
      });
    } else {
      renderSlotCard(instSlot, {
        kind: "install",
        roleName: en ? "Install image" : "Образ установки",
        roleFile: "install.wim / .esd",
        title: en ? "No ready install.wim / .esd available" : "Нет загруженных образов",
        metaText: en ? "required" : "обязательно",
        metaState: "bad",
        isEmpty: true,
        canPick: installCatalog.length > 0,
        pickLabel: en ? "Select…" : "Выбрать…",
        emptyLinkHref: installCatalog.length === 0 ? "/images?tab=install" : "",
        emptyLinkLabel: en ? "Upload…" : "Загрузить…"
      });
    }

    return { bootItem: bootItem, instItem: instItem, activeWIM: activeWIM };
  }

  function evaluateWIMPairCompat(windows, isBareWim, profile, bootItem, instItem, activeWIM) {
    var strip = document.getElementById("wim-compat-strip");
    var res = { status: "compatible", errors: [], warnings: [] };
    if (!windows) {
      if (strip) strip.hidden = true;
      return res;
    }
    var hasBootOverride = !!bootItem;
    var hasInstOverride = !!instItem;
    if (isBareWim) {
      if (!hasInstOverride) {
        res.errors.push(en
          ? "Upload and inspect at least one standalone install.wim / .esd in Images"
          : "Загрузите и проверьте хотя бы один отдельный install.wim / .esd в разделе «Образы»");
      }
      if (!hasBootOverride) {
        res.errors.push(en
          ? "Select a ready boot.wim with setup.exe for standalone install.wim deployment"
          : "Выберите готовый boot.wim с setup.exe для установки из отдельного install.wim");
      } else if (!bootItem.has_setup_exe) {
        res.errors.push(en
          ? "Selected boot.wim does not contain X:\\sources\\setup.exe (WinPE only). Choose a boot.wim with Windows Setup or use a base Windows ISO."
          : "Выбранный boot.wim не содержит X:\\sources\\setup.exe (только WinPE). Выберите boot.wim с Windows Setup или используйте базовый Windows ISO.");
      }
    }
    var bootWIM = null;
    if (hasBootOverride && bootItem.wim_info) {
      bootWIM = bootItem.wim_info;
    } else if (!isBareWim && profile && profile.dataset.wim) {
      bootWIM = parseJSON(profile.dataset.wim, null);
    }
    if ((hasBootOverride || hasInstOverride || isBareWim) && bootWIM && activeWIM) {
      var bootArchs = uniqueWIMArchs(bootWIM);
      var instArchs = uniqueWIMArchs(activeWIM);
      if (bootArchs.length && instArchs.length) {
        var overlap = bootArchs.some(function (a) { return instArchs.indexOf(a) !== -1; });
        if (!overlap) {
          res.errors.push(en
            ? "Architecture mismatch: boot.wim (" + bootArchs.join(", ") + ") and install.wim (" + instArchs.join(", ") + ")"
            : "Несовпадение архитектуры: boot.wim (" + bootArchs.join(", ") + ") и install.wim (" + instArchs.join(", ") + ")");
        }
      }
      var bBuild = maxWIMBuild(bootWIM);
      var iBuild = maxWIMBuild(activeWIM);
      if (bBuild > 0 && iBuild > 0 && bBuild < iBuild && wimServicingBase(bBuild) !== wimServicingBase(iBuild)) {
        res.warnings.push(en
          ? "boot.wim build (" + bBuild + ") is older than install.wim build (" + iBuild + "); installation errors may occur"
          : "Версия boot.wim (build " + bBuild + ") ниже версии install.wim (build " + iBuild + "); возможны ошибки установки");
      }
    }
    if (res.errors.length) res.status = "incompatible";
    else if (res.warnings.length) res.status = "warning";

    if (strip) {
      var bannerErrors = res.errors.filter(function (msg) {
        if (!isBareWim) return true;
        if (!hasInstOverride && msg.indexOf("install.wim") !== -1 && (msg.indexOf("Upload") !== -1 || msg.indexOf("Загрузите") !== -1)) return false;
        if (!hasBootOverride && msg.indexOf("boot.wim") !== -1 && (msg.indexOf("Select") !== -1 || msg.indexOf("Выберите") !== -1)) return false;
        return true;
      });
      if (bannerErrors.length) {
        strip.hidden = false;
        strip.className = "compat-strip compat-bad";
        strip.textContent = "✕ " + bannerErrors.join("; ");
      } else if (res.warnings.length) {
        strip.hidden = false;
        strip.className = "compat-strip compat-warn";
        strip.textContent = "⚠ " + res.warnings.join("; ");
      } else {
        strip.hidden = true;
      }
    }
    return res;
  }

  // Inline ISO list search & category filters
  var isoPickerSearch = document.getElementById("iso-picker-search");
  var isoPickerFilters = document.getElementById("iso-picker-filters");
  var isoPickerList = document.getElementById("iso-picker-list");
  var isoPickerEmpty = document.getElementById("iso-picker-empty");
  var isoPickerState = { filter: "all" };

  function syncIsoSelectedRow() {
    if (!isoPickerList) return;
    isoPickerList.querySelectorAll(".iso-picker-row").forEach(function (row) {
      var r = row.querySelector('input[type="radio"]');
      row.classList.toggle("is-selected", !!(r && r.checked));
    });
  }

  function filterIsoList() {
    if (!isoPickerList) return;
    var q = isoPickerSearch ? isoPickerSearch.value.trim().toLowerCase() : "";
    var rows = Array.from(isoPickerList.querySelectorAll("[data-iso-item]"));
    var counts = { all: 0, windows: 0, linux: 0, tools: 0 };
    var shown = 0;

    rows.forEach(function (row) {
      var cat = row.dataset.isoCat || "tools";
      var hay = (row.dataset.search || "").toLowerCase();
      var matchQ = !q || hay.indexOf(q) !== -1;
      if (matchQ) {
        counts.all++;
        if (counts[cat] !== undefined) counts[cat]++;
      }
      var visible = matchQ && (isoPickerState.filter === "all" || cat === isoPickerState.filter);
      row.hidden = !visible;
      if (visible) shown++;
    });

    if (isoPickerFilters) {
      isoPickerFilters.querySelectorAll("[data-iso-cat-cnt]").forEach(function (cntEl) {
        var k = cntEl.dataset.isoCatCnt;
        if (counts[k] !== undefined) cntEl.textContent = String(counts[k]);
      });
      isoPickerFilters.querySelectorAll("[data-iso-cat]").forEach(function (btn) {
        var active = btn.dataset.isoCat === isoPickerState.filter;
        btn.classList.toggle("is-active", active);
        btn.setAttribute("aria-pressed", active ? "true" : "false");
      });
    }
    if (isoPickerEmpty) {
      isoPickerEmpty.hidden = rows.length === 0 || shown > 0;
    }
  }

  if (isoPickerSearch) isoPickerSearch.addEventListener("input", filterIsoList);
  if (isoPickerFilters) {
    isoPickerFilters.addEventListener("click", function (e) {
      var btn = e.target.closest("[data-iso-cat]");
      if (!btn) return;
      isoPickerState.filter = btn.dataset.isoCat || "all";
      filterIsoList();
    });
  }
  filterIsoList();

  // Modal WIM picker dialog
  var pickerDialog = document.getElementById("wim-picker-dialog");
  var pickerSearch = document.getElementById("wim-picker-search");
  var pickerFilters = document.getElementById("wim-picker-filters");
  var pickerList = document.getElementById("wim-picker-list");
  var pickerCount = document.getElementById("wim-picker-count");
  var pickerApply = document.getElementById("wim-picker-apply");
  var pickerState = { kind: "boot", filter: "all", selected: "0", initialSelected: "0" };

  function syncPickerApplyButton() {
    if (pickerApply) pickerApply.disabled = pickerState.selected === pickerState.initialSelected;
  }

  function formatArchBuildShort(arch, build) {
    var parts = [];
    if (arch) parts.push(arch);
    if (build > 0) parts.push(String(build));
    return parts.join(" · ");
  }

  function renderPickerDialog() {
    if (!pickerDialog || !pickerList) return;
    var q = pickerSearch ? pickerSearch.value.trim().toLowerCase() : "";
    var isBare = sourceMode === "wim";
    var profile = checked("boot_profile_id");
    var currentWPID = (!isBare && profile) ? parseInt(profile.dataset.windowsProfile || "0", 10) : 0;
    var isoMeta = !isBare ? findISOBootMeta(profile) : null;

    var allEntries = [];
    if (!isBare && pickerState.kind !== "custom_boot") {
      var defTitle = (isoMeta && isoMeta.title) ? isoMeta.title : (en ? "From selected ISO" : "Из выбранного ISO");
      var defPath = isoMeta ? (isoMeta.path || "") : "";
      var defStorage = isoMeta ? (isoMeta.storage_name || "") : "";
      var defAB = isoMeta ? formatArchBuildShort(isoMeta.arch, isoMeta.build) : "";
      var defHay = (defTitle + " " + defPath + " " + defStorage + " " + defAB + " " + (en ? "default from selected iso" : "по умолчанию из выбранного iso")).toLowerCase();
      allEntries.push({
        filterKey: "default",
        value: "0",
        title: defTitle,
        sub: defPath,
        archBuild: defAB,
        originText: en ? "default" : "по умолчанию",
        originState: "default",
        tooltip: formatPathStorage(defPath, defStorage, "") || defTitle,
        disabled: false,
        hay: defHay
      });
    }

    if (pickerState.kind === "custom_boot") {
      bootCatalog.forEach(function (b) {
        if (b.source_kind !== "file") return;
        var ab = formatArchBuildShort(b.arch, b.build);
        var subParts = [];
        if (b.path) subParts.push(b.path);
        if (b.size_text) subParts.push(b.size_text);
        var originParts = [en ? "File" : "Файл"];
        if (b.storage_name) originParts.push(b.storage_name);
        allEntries.push({
          filterKey: "file",
          value: String(b.id),
          title: b.title,
          sub: subParts.join(" · "),
          archBuild: ab,
          originText: originParts.join(" · "),
          originState: "",
          tooltip: formatPathStorage(b.path, b.storage_name, b.size_text) || b.title,
          disabled: false,
          hay: (b.title + " " + b.path + " " + b.storage_name + " " + b.build + " " + b.arch).toLowerCase()
        });
      });
    } else if (pickerState.kind === "boot") {
      bootCatalog.forEach(function (b) {
        if (!isBare && b.source_kind === "iso" && currentWPID > 0 && b.windows_profile_id === currentWPID) {
          return;
        }
        var ab = formatArchBuildShort(b.arch, b.build);
        var subParts = [];
        if (b.path) subParts.push(b.path);
        if (b.size_text) subParts.push(b.size_text);
        var originLabel = b.source_kind === "file" ? (en ? "File" : "Файл") : "ISO";
        var originParts = [originLabel];
        if (b.storage_name) originParts.push(b.storage_name);
        var tip = formatPathStorage(b.path, b.storage_name, b.size_text) || b.title;
        if (!b.has_setup_exe) {
          tip += " — " + (en ? "WinPE only, ISO required" : "только WinPE, нужен ISO");
        }
        allEntries.push({
          filterKey: b.source_kind,
          value: String(b.id),
          title: b.title,
          sub: subParts.join(" · "),
          archBuild: ab,
          originText: b.has_setup_exe ? originParts.join(" · ") : (en ? "WinPE only" : "только WinPE"),
          originState: b.has_setup_exe ? "" : "warn",
          tooltip: tip,
          disabled: isBare && !b.has_setup_exe,
          hay: (b.title + " " + b.path + " " + b.storage_name + " " + b.build + " " + b.arch + " " + originLabel + (b.has_setup_exe ? " setup.exe" : " winpe")).toLowerCase()
        });
      });
    } else {
      installCatalog.forEach(function (item) {
        var edLbl = editionsLabel(item.edition_count, item.editions_summary);
        var ab = formatArchBuildShort(item.arch, item.build);
        var subParts = [];
        if (edLbl) subParts.push(edLbl);
        if (item.path) subParts.push(item.path);
        if (item.size_text) subParts.push(item.size_text);
        var extShort = item.install_file === "install.esd" ? ".esd" : ".wim";
        var originParts = [extShort];
        if (item.storage_name) originParts.push(item.storage_name);
        allEntries.push({
          filterKey: item.install_file || "install.wim",
          value: String(item.id),
          title: item.title,
          sub: subParts.join(" · "),
          archBuild: ab,
          originText: originParts.join(" · "),
          originState: "",
          tooltip: formatPathStorage(item.path, item.storage_name, item.size_text) || item.title,
          disabled: false,
          hay: (item.title + " " + item.path + " " + item.storage_name + " " + item.build + " " + item.arch + " " + item.install_file + " " + edLbl).toLowerCase()
        });
      });
    }

    function entryMatches(entry, filterKey) {
      if (filterKey !== "all" && entry.filterKey !== filterKey) return false;
      if (q && entry.hay.indexOf(q) === -1) return false;
      return true;
    }

    if (pickerFilters) {
      pickerFilters.textContent = "";
      pickerFilters.hidden = pickerState.kind === "custom_boot";
      var defs = pickerState.kind === "custom_boot"
        ? []
        : pickerState.kind === "boot"
        ? [
            ["all", en ? "All" : "Все"],
            ["file", en ? "Files" : "Файлы"],
            ["iso", en ? "From ISO" : "Из ISO"]
          ]
        : [
            ["all", en ? "All" : "Все"],
            ["install.wim", ".wim"],
            ["install.esd", ".esd"]
          ];
      defs.forEach(function (pair) {
        var cnt = 0;
        allEntries.forEach(function (entry) {
          if (entryMatches(entry, pair[0])) cnt++;
        });
        var btn = el("button", "wim-filter-btn" + (pickerState.filter === pair[0] ? " is-active" : ""));
        btn.type = "button";
        btn.setAttribute("aria-pressed", pickerState.filter === pair[0] ? "true" : "false");
        btn.appendChild(document.createTextNode(pair[1] + " "));
        btn.appendChild(el("span", "wim-filter-cnt", String(cnt)));
        btn.addEventListener("click", function () {
          pickerState.filter = pair[0];
          renderPickerDialog();
        });
        pickerFilters.appendChild(btn);
      });
    }

    pickerList.textContent = "";
    var shown = 0;

    allEntries.forEach(function (entry) {
      if (!entryMatches(entry, pickerState.filter)) return;
      shown++;
      var isSel = pickerState.selected === entry.value;
      var label = el("label", "wim-picker-row" + (isSel ? " is-selected" : "") + (entry.disabled ? " choice-off" : ""));
      if (entry.tooltip) label.title = entry.tooltip;

      var radio = document.createElement("input");
      radio.type = "radio";
      radio.name = "wim-picker-choice";
      radio.value = entry.value;
      radio.checked = isSel;
      radio.disabled = !!entry.disabled;
      radio.addEventListener("change", function () {
        pickerState.selected = entry.value;
        pickerList.querySelectorAll(".wim-picker-row").forEach(function (c) { c.classList.remove("is-selected"); });
        label.classList.add("is-selected");
        syncPickerApplyButton();
      });
      if (!entry.disabled) {
        label.addEventListener("dblclick", function () {
          pickerState.selected = entry.value;
          applyPickerSelection();
        });
      }
      label.appendChild(radio);

      var main = el("span", "wim-picker-main");
      main.appendChild(el("span", "wim-picker-title", entry.title));
      if (entry.sub) {
        main.appendChild(el("span", "wim-picker-file", entry.sub));
      }
      label.appendChild(main);

      label.appendChild(el("span", "wim-picker-build", entry.archBuild || ""));

      var origin = el("span", "wim-picker-origin" + (entry.originState === "default" ? " is-default" : (entry.originState === "warn" ? " is-warn" : "")));
      if (entry.originState === "warn") {
        origin.appendChild(el("span", "dot dot-accent"));
      }
      origin.appendChild(el("span", "", entry.originText));
      label.appendChild(origin);

      pickerList.appendChild(label);
    });

    if (shown === 0) {
      pickerList.appendChild(el("p", "wim-picker-empty", en ? "No matching images found" : "Ничего не найдено"));
    }
    if (pickerCount) {
      var total = allEntries.length;
      pickerCount.textContent = shown < total
        ? (en ? ("Shown " + shown + " of " + total) : ("Показано " + shown + " из " + total))
        : "";
    }
  }

  function openWIMPicker(kind) {
    if (!pickerDialog) return;
    pickerState.kind = kind;
    pickerState.filter = "all";
    pickerState.selected = (kind === "boot" || kind === "custom_boot") ? (bootInput ? bootInput.value : "0") : (instInput ? instInput.value : "0");
    pickerState.initialSelected = pickerState.selected;
    if (pickerSearch) pickerSearch.value = "";
    text("wim-picker-title", (kind === "boot" || kind === "custom_boot")
      ? (en ? "Select boot environment (boot.wim)" : "Выбор среды загрузки (boot.wim)")
      : (en ? "Select install image (install.wim / .esd)" : "Выбор образа установки (install.wim / .esd)"));
    renderPickerDialog();
    syncPickerApplyButton();
    pickerDialog.showModal();
    if (pickerSearch) pickerSearch.focus();
  }

  function applyPickerSelection() {
    if (!pickerDialog) return;
    if (pickerState.kind === "custom_boot") {
      if (bootInput) bootInput.value = pickerState.selected || "0";
      if (pickerState.selected && pickerState.selected !== "0") {
        selectCustomWinPEProfileForBoot(pickerState.selected);
        titleEdited = false;
      }
    } else if (pickerState.kind === "boot") {
      if (bootInput) bootInput.value = pickerState.selected || "0";
    } else {
      if (instInput) instInput.value = pickerState.selected || "0";
      if (sourceMode === "wim" && pickerState.selected && pickerState.selected !== "0") {
        selectWIMProfileForInstall(pickerState.selected);
        titleEdited = false;
      }
    }
    pickerDialog.close();
    update();
  }

  if (pickerDialog) {
    pickerDialog._ombIsDirty = function () { return pickerState.selected !== pickerState.initialSelected; };
    pickerDialog.querySelectorAll("[data-wim-picker-close]").forEach(function (btn) {
      btn.addEventListener("click", function () { pickerDialog.close(); });
    });
    if (pickerSearch) pickerSearch.addEventListener("input", renderPickerDialog);
    if (pickerApply) pickerApply.addEventListener("click", applyPickerSelection);
  }

  function updateWindowsCompatibility(windows, profile, activeWIM, extraWarnings) {
    var wim = windows ? activeWIM : null;
    var winProfileID = profile ? (profile.dataset.windowsProfile || "") : "";
    var wimKnown = !!(wim && wim.known && wim.images && wim.images.length);
    var unknownNote = document.getElementById("windows-wim-unknown-note");
    if (unknownNote) unknownNote.hidden = !windows || wimKnown;

    var list = form.querySelector('[data-step-list="windows-answers"]');
    if (!list) return;
    var items = Array.from(list.querySelectorAll('[data-step-item="windows-answers"]'));
    var defaultChoice = list.querySelector('[data-default-script]');

    var scored = items.map(function (item) {
      var input = item.querySelector('input[name="answer_id"]');
      var target = parseJSON(item.dataset.target, {});
      var checks = parseJSON(item.dataset.checks, {});
      var check = (winProfileID && checks && checks[winProfileID]) ? checks[winProfileID] : null;
      var compat = evaluateCompatibility(target, wim);

      var verifiedMatch = !!(check && check.result === "success" && check.sha256 === input.dataset.sha);
      var verifiedStale = !!(check && check.sha256 && check.sha256 !== input.dataset.sha);
      var verifiedFail = !!(check && check.result === "failure" && check.sha256 === input.dataset.sha);

      var statusEl = item.querySelector('[data-script-status]');
      var note = item.querySelector('[data-compat-note]');
      var checkNote = item.querySelector('[data-check-note]');
      var wipes = input.dataset.wipes === "true";

      function setScriptStatus(cls, dotCls, label) {
        if (!statusEl) return;
        statusEl.className = "script-row-status" + (cls ? " " + cls : "");
        statusEl.textContent = "";
        if (label) {
          var dot = document.createElement("span");
          dot.className = "dot " + dotCls;
          var txt = document.createElement("span");
          txt.textContent = label;
          statusEl.appendChild(dot);
          statusEl.appendChild(txt);
        }
      }

      item.classList.remove("choice-off");
      input.disabled = !windows;

      var wipesTip = en ? "Wipes the disk without asking. The menu item gets the “WIPES DISK” mark." : "Стирает диск без вопросов. Пункт меню получит метку «WIPES DISK».";
      if (wimKnown) {
        if (compat.status === "incompatible") {
          item.classList.add("choice-off");
          if (windows) input.disabled = true;
          if (input.checked) {
            var fallback = list.querySelector('input[name="answer_id"][value="0"]');
            if (fallback) fallback.checked = true;
          }
          setScriptStatus("is-bad", "dot-error", en ? "Incompatible" : "Несовместим");
        } else if (compat.status === "warning") {
          setScriptStatus("is-warn", "dot-accent", en ? "Warning" : "Предупреждение");
        } else if (wipes) {
          setScriptStatus("is-warn", "dot-accent", en ? "wipes the disk" : "стирает диск");
        } else {
          setScriptStatus("", "", "");
        }
        var tipParts = [];
        if (compat.summary) tipParts.push(compat.summary);
        if (wipes) tipParts.push(wipesTip);
        item.title = tipParts.join(" — ");
        if (note) {
          var noteText = compat.status === "incompatible"
            ? compat.errors.join("; ")
            : (compat.status === "warning" ? compat.warnings.join("; ") + (wipes ? (en ? " · wipes the disk" : " · стирает диск") : "") : "");
          note.className = "script-row-sub" + (compat.status === "incompatible" ? " is-bad" : (compat.status === "warning" ? " is-warn" : ""));
          note.textContent = noteText;
          note.hidden = !noteText;
        }
      } else {
        setScriptStatus(wipes ? "is-warn" : "", wipes ? "dot-accent" : "", wipes ? (en ? "wipes the disk" : "стирает диск") : "");
        item.title = wipes ? wipesTip : "";
        if (note) { note.textContent = ""; note.hidden = true; }
      }

      if (checkNote) {
        if (verifiedMatch) {
          var dt = check.created_at ? check.created_at.slice(0, 10) : "";
          checkNote.textContent = (en ? "Verified on this image" : "Проверено на этом образе") + (dt ? " · " + dt : "") + (check.author ? " · " + check.author : "");
          checkNote.className = "script-row-sub is-ok";
          checkNote.hidden = false;
        } else if (verifiedFail) {
          checkNote.textContent = en ? "Previous test on this image failed" : "Ранее была ошибка установки на этом образе";
          checkNote.className = "script-row-sub is-bad";
          checkNote.hidden = false;
        } else if (verifiedStale) {
          checkNote.textContent = en ? "Script changed after previous check on this image" : "Скрипт изменился после проверки на этом образе";
          checkNote.className = "script-row-sub is-warn";
          checkNote.hidden = false;
        } else {
          checkNote.textContent = "";
          checkNote.hidden = true;
        }
      }

      var rank = 1;
      if (wimKnown) {
        if (compat.status === "incompatible") rank = 3;
        else if (compat.status === "warning") rank = 2;
        else rank = verifiedMatch ? 0 : 1;
      } else {
        rank = verifiedMatch ? 0 : 1;
      }
      return { item: item, input: input, compat: compat, rank: rank, orig: parseInt(item.dataset.origIndex || "0", 10) };
    });

    scored.sort(function (a, b) {
      if (a.rank !== b.rank) return a.rank - b.rank;
      return a.orig - b.orig;
    });
    if (defaultChoice && list.firstElementChild !== defaultChoice) {
      list.insertBefore(defaultChoice, list.firstChild);
    }
    scored.forEach(function (entry) { list.appendChild(entry.item); });

    // Warning confirmation block for the currently selected script and/or WIM pair
    var warnBox = document.getElementById("windows-answer-warnings");
    var warnList = document.getElementById("windows-warning-list");
    var warnCheck = warnBox ? warnBox.querySelector('input[name="confirm_warnings"]') : null;
    var selected = checked("answer_id");
    var selectedEntry = scored.find(function (e) { return e.input === selected; });
    var allWarnings = [];
    if (windows && wimKnown && selectedEntry && selectedEntry.compat.status === "warning") {
      allWarnings = allWarnings.concat(selectedEntry.compat.warnings);
    }
    if (windows && extraWarnings && extraWarnings.length) {
      allWarnings = allWarnings.concat(extraWarnings);
    }
    var needsConfirm = allWarnings.length > 0;

    if (warnBox && warnList && warnCheck) {
      warnBox.hidden = !needsConfirm;
      warnCheck.disabled = !needsConfirm;
      if (needsConfirm) {
        warnList.textContent = "";
        allWarnings.forEach(function (msg) {
          var li = document.createElement("li");
          li.textContent = msg;
          warnList.appendChild(li);
        });
      } else {
        warnCheck.checked = false;
      }
    }

    return needsConfirm && warnCheck && !warnCheck.checked;
  }

  function update(e) {
    if (e && e.target && e.target.type === "radio" && title.value.trim() === "") {
      titleEdited = false;
    }
    if (e && e.target && e.target.name === "package") {
      form.querySelectorAll('input[name="inf"][data-package="' + e.target.value + '"]').forEach(function (inf) {
        inf.checked = e.target.checked;
      });
    }
    syncPackages();
    syncModeUI();
    var profile = checked("boot_profile_id");
    syncIsoSelectedRow();
    var kind = profile ? profile.dataset.kind : "";
    var isBareWim = sourceMode === "wim" || kind === "windows_wim";
    var isCustomWim = sourceMode === "custom_winpe" || kind === "custom_winpe_wim";
    var isCustomWinPE = isCustomWim || kind === "custom_winpe_iso";
    var isMemtest = !isBareWim && !isCustomWinPE && kind === "memtest_iso";
    var isLinux = !isBareWim && !isCustomWinPE && !isMemtest && kind === "linux_iso";
    var linuxFamily = (isLinux && profile && profile.dataset.linuxFamily) ? profile.dataset.linuxFamily : "";
    var isLinuxLive = isLinux && linuxFamily.indexOf("live_") === 0;
    var isLinuxRHEL = isLinux && linuxFamily === "rhel_anaconda";
    var isLinuxAstra = isLinux && linuxFamily === "astra_installer";
    var isLinuxALT = isLinux && linuxFamily === "alt_propagator";
    var isLinuxSelfRepo = isLinuxRHEL || isLinuxAstra || isLinuxALT;
    var isLinuxInstaller = isLinux && !isLinuxLive;
    var windows = !isCustomWinPE && !isMemtest && !isLinux && (kind === "windows_iso" || isBareWim);
    var winpe = !isCustomWinPE && !isMemtest && !isLinux && (windows || kind === "winpe_iso");
    var isUbuntu = !isBareWim && !isCustomWinPE && !isMemtest && !isLinux && (kind === "ubuntu_builtin" || kind === "ubuntu_iso");

    ["windows-drivers", "windows-answers"].forEach(function (id) {
      var group = document.getElementById(id);
      if (!group) return;
      var available = id === "windows-drivers" ? winpe : windows;
      group.hidden = !available;
      group.disabled = !available;
    });

    var ubuntu = document.getElementById("ubuntu-autoinstall");
    if (ubuntu) {
      ubuntu.hidden = !isUbuntu;
      ubuntu.disabled = !isUbuntu;
    }
    var memtestStep = document.getElementById("memtest-options-step");
    if (memtestStep) {
      memtestStep.hidden = !isMemtest;
      memtestStep.disabled = !isMemtest;
    }
    ["linux-repo-step", "linux-answers-step"].forEach(function (id) {
      var el = document.getElementById(id);
      if (el) {
        el.hidden = !isLinuxInstaller;
        el.disabled = !isLinuxInstaller;
      }
    });
    var linuxOptStep = document.getElementById("linux-options-step");
    if (linuxOptStep) {
      linuxOptStep.hidden = !isLinux;
      linuxOptStep.disabled = !isLinux;
      text("linux-options-step-no", isLinuxLive ? "2" : "4");
      var flagGroup = linuxFamily === "live_sysrescue" ? "sysrescue" : (isLinuxLive ? "live" : (isLinuxRHEL ? "rhel" : (isLinuxAstra ? "astra" : (isLinuxALT ? "alt" : "netboot"))));
      linuxOptStep.querySelectorAll("[data-linux-flag-for]").forEach(function (btn) {
        var f = btn.dataset.linuxFlagFor;
        btn.hidden = !(f === "all" || f === flagGroup);
      });
    }
    if (isLinuxInstaller) {
      var repoModeEl = checked("linux_repo_mode");
      var isISO = repoModeEl && repoModeEl.value === "iso";
      var isoPanel = document.getElementById("linux-repo-iso-panel");
      var mirPanel = document.getElementById("linux-repo-mirror-panel");
      var debList = document.getElementById("linux-repo-debian-list");
      var rhelNote = document.getElementById("linux-repo-rhel-note");
      if (isoPanel) isoPanel.hidden = !isISO;
      if (mirPanel) mirPanel.hidden = isISO;
      if (debList) debList.hidden = isLinuxSelfRepo;
      if (rhelNote) rhelNote.hidden = !isLinuxSelfRepo;
      var wantFmt = isLinuxRHEL ? "kickstart" : (isLinuxALT ? "alterator" : "preseed");
      document.querySelectorAll("[data-linux-answer-format]").forEach(function (lbl) {
        var match = lbl.dataset.linuxAnswerFormat === wantFmt;
        lbl.hidden = !match;
        var inp = lbl.querySelector("input");
        if (inp) inp.disabled = !match;
      });
    }
    ["summary-memtest-mode-label", "summary-memtest-mode", "summary-memtest-sb-label", "summary-memtest-sb", "summary-memtest-cmd-label", "summary-memtest-cmd", "summary-memtest-after-label", "summary-memtest-after"].forEach(function (id) {
      var el = document.getElementById(id);
      if (el) el.hidden = !isMemtest;
    });
    if (isMemtest) {
      var cmdInput = document.getElementById("i-kernel-cmdline");
      var cmdVal = cmdInput ? cmdInput.value.trim() : "";
      text("summary-memtest-cmd", cmdVal || (en ? "default" : "по умолчанию"));
    }
    ["summary-build-label", "summary-build"].forEach(function (id) {
      var el = document.getElementById(id);
      if (el) el.hidden = !winpe;
    });
    ["summary-custom-mode-label", "summary-custom-mode", "summary-custom-autostart-label", "summary-custom-autostart"].forEach(function (id) {
      var el = document.getElementById(id);
      if (el) el.hidden = !isCustomWinPE;
    });
    ["summary-boot-label", "summary-boot-wim"].forEach(function (id) {
      var el = document.getElementById(id);
      if (el) el.hidden = !(windows || isCustomWinPE);
    });
    ["summary-install-label", "summary-install-wim", "summary-setup-label", "summary-setup-cmd"].forEach(function (id) {
      var el = document.getElementById(id);
      if (el) el.hidden = !windows;
    });

    var customBootItem = syncCustomWinPESelector(isCustomWim, profile);
    var wimSel = syncWIMComponentSelectors(windows, isBareWim, profile);
    var pairCompat = evaluateWIMPairCompat(windows, isBareWim, profile, wimSel.bootItem, wimSel.instItem, wimSel.activeWIM);
    var blockedByUnconfirmedWarning = updateWindowsCompatibility(windows, profile, wimSel.activeWIM, pairCompat.warnings);
    var blockedByWIMCompat = pairCompat.status === "incompatible" || (isCustomWim && !customBootItem);

    if (isCustomWinPE) {
      var customBootLabel = "—";
      if (isCustomWim && customBootItem) {
        customBootLabel = customBootItem.path || customBootItem.title;
      } else if (kind === "custom_winpe_iso" && profile) {
        customBootLabel = (profile.dataset.isoTitle || profile.dataset.title || "ISO") + " → sources/boot.wim";
      }
      text("summary-boot-wim", customBootLabel);
    } else if (windows) {
      var isoLabel = en ? "From selected ISO" : "Из выбранного ISO";
      var bootSum = isoLabel;
      if (wimSel.bootItem) {
        var bOrig = wimSel.bootItem.source_kind === "file" ? (en ? "file" : "файл") : "ISO";
        bootSum = wimSel.bootItem.title + " (" + bOrig + ")";
      } else if (isBareWim) {
        bootSum = "—";
      }
      var instSum = isoLabel;
      if (wimSel.instItem) {
        instSum = wimSel.instItem.title + " (" + (wimSel.instItem.install_file || "install.wim") + ")";
      } else if (isBareWim) {
        instSum = "—";
      }
      text("summary-boot-wim", bootSum);
      text("summary-install-wim", instSum);
      var wpID = profile ? (profile.dataset.windowsProfile || "<id>") : "<id>";
      text("summary-setup-cmd", isBareWim ? "X:\\sources\\setup.exe" : ("Y:\\" + (wpID && wpID !== "0" ? wpID : "<id>") + "\\sources\\setup.exe"));
    }

    if (wimPanel) {
      var hasWimCompatIssue = pairCompat.status === "warning" || pairCompat.status === "incompatible";
      wimPanel.classList.toggle("wim-panel-iso-collapsed", windows && !isBareWim && !hasWimCompatIssue);
    }

    var summaryKV = document.getElementById("install-summary-kv");
    if (summaryKV) {
      var hasCustomWim = !!(wimSel.bootItem || wimSel.instItem);
      var needsWinPEBuild = winpe && (form.querySelectorAll('input[name="package"]:checked, input[name="inf"]:checked').length > 0 || (profile && profile.dataset.prepare === "true"));
      if (windows && !isBareWim && !hasCustomWim) {
        ["summary-boot-label", "summary-boot-wim", "summary-install-label", "summary-install-wim", "summary-setup-label", "summary-setup-cmd"].forEach(function (id) {
          var el = document.getElementById(id);
          if (el) el.hidden = true;
        });
      }
      if (winpe && !needsWinPEBuild) {
        ["summary-build-label", "summary-build"].forEach(function (id) {
          var el = document.getElementById(id);
          if (el) el.hidden = true;
        });
      }
      var anyVisibleDT = Array.from(summaryKV.querySelectorAll("dt")).some(function (dt) { return !dt.hidden; });
      summaryKV.hidden = !anyVisibleDT;
    }

    updateStepVisibility("windows-drivers", "windows-driver-search");
    updateStepVisibility("windows-answers", "windows-answer-search");
    updateStepVisibility("ubuntu-autoinstall", "ubuntu-answer-search");

    text("menu-step-no", windows ? "4" : winpe ? "3" : isUbuntu ? "3" : isMemtest ? "3" : "2");
    var answer = windows ? checked("answer_id") : null;
    var autoinstall = isUbuntu ? checked("autoinstall_id") : null;

    var osDrvStep = document.getElementById("os-drivers-step");
    if (osDrvStep) {
      osDrvStep.hidden = !windows;
      osDrvStep.disabled = !windows;
      var osDrvVal = checked("os_drivers_mode");
      var manualList = document.getElementById("os-drivers-manual-list");
      if (manualList) {
        manualList.hidden = !osDrvVal || osDrvVal.value !== "manual";
      }
    }

    var swStep = document.getElementById("software-packages-step");
    if (swStep) {
      var showSW = !!(windows || isUbuntu || isLinuxInstaller);
      swStep.hidden = !showSW;
      swStep.disabled = !showSW;
      text("software-packages-step-no", windows ? "6" : (isLinuxInstaller ? "6" : "4"));
      var swCatList = document.getElementById("sw-catalog-list");
      var swList = document.getElementById("sw-order-list");
      var swSearch = document.getElementById("sw-catalog-search");
      var targetOS = windows ? "windows" : ((isUbuntu || isLinuxInstaller) ? "ubuntu" : "");
      var selectedSet = {};
      if (swList) {
        swList.querySelectorAll("[data-sw-row]").forEach(function (row) {
          selectedSet[row.dataset.swRow] = true;
        });
      }
      if (swCatList && targetOS) {
        var qTokens = swSearch ? swSearch.value.trim().toLowerCase().split(/\s+/).filter(Boolean) : [];
        var cntBundles = 0, cntAll = 0, cntSys = 0, cntUser = 0, visibleCat = 0;
        swCatList.querySelectorAll("[data-sw-cat]").forEach(function (catRow) {
          var rowKind = catRow.dataset.swKind || "package";
          var rowOS = catRow.dataset.os || "any";
          var rowCtx = catRow.dataset.ctx || "system";
          var compat = rowOS === "any" || rowOS === targetOS;
          if (compat) {
            if (rowKind === "bundle") {
              cntBundles++;
            } else {
              cntAll++;
              if (rowCtx === "user") cntUser++; else cntSys++;
            }
          }
          var hay = (catRow.dataset.search || "").toLowerCase();
          var matchesQ = qTokens.every(function (tok) { return hay.indexOf(tok) >= 0; });
          var matchesMode = (swCatalogMode === "bundles" && rowKind === "bundle") || (swCatalogMode === "packages" && rowKind === "package");
          var matchesCtx = rowKind !== "package" || swCtxFilter === "all" || rowCtx === swCtxFilter;
          var vis = compat && matchesMode && matchesCtx && matchesQ;
          catRow.hidden = !vis;
          if (vis) visibleCat++;
          var picked = !!selectedSet[catRow.dataset.swCat];
          catRow.classList.toggle("is-picked", picked);
          var cb = catRow.querySelector("[data-sw-check]");
          if (cb) {
            cb.checked = picked;
            cb.disabled = !compat;
          }
        });
        var modeCounts = { bundles: cntBundles, packages: cntAll };
        swStep.querySelectorAll("[data-sw-mode-cnt]").forEach(function (el) {
          el.textContent = String(modeCounts[el.dataset.swModeCnt] || 0);
        });
        var ctxFiltersEl = document.getElementById("sw-ctx-filters");
        if (ctxFiltersEl) ctxFiltersEl.hidden = swCatalogMode !== "packages";
        var catEmptyEl = document.getElementById("sw-catalog-empty");
        if (catEmptyEl) catEmptyEl.hidden = visibleCat > 0;
        var ctxCounts = { all: cntAll, system: cntSys, user: cntUser };
        swStep.querySelectorAll("[data-sw-ctx-cnt]").forEach(function (el) {
          el.textContent = String(ctxCounts[el.dataset.swCtxCnt] || 0);
        });
      }
      if (swList) {
        var rows = swList.querySelectorAll("[data-sw-row]");
        rows.forEach(function (row, idx) {
          populateSoftwareOrderMain(row);
          var numEl = row.querySelector("[data-sw-num]");
          if (numEl) numEl.textContent = String(idx + 1);
          var upBtn = row.querySelector("[data-sw-up]");
          var downBtn = row.querySelector("[data-sw-down]");
          if (upBtn) upBtn.disabled = idx === 0;
          if (downBtn) downBtn.disabled = idx === rows.length - 1;
        });
        var ordCountEl = document.getElementById("sw-ord-count");
        if (ordCountEl) {
          ordCountEl.textContent = String(rows.length);
          ordCountEl.classList.toggle("tab-count-accent", rows.length > 0);
        }
        var clearBtn = document.getElementById("sw-clear-all");
        if (clearBtn) clearBtn.hidden = rows.length === 0;
        renderSoftwareResolved(rows);
      }
    }

    var aiStep = document.getElementById("after-install-step");
    if (aiStep) {
      var isServiceWinPE = kind === "winpe_iso" || isCustomWinPE || isMemtest;
      aiStep.hidden = isServiceWinPE;
      aiStep.disabled = isServiceWinPE;
      text("after-install-step-no", windows ? "7" : isUbuntu ? "5" : "3");
      var winNoAnswer = !!(windows && (!answer || answer.value === "0"));
      var aiClientRow = document.getElementById("after-install-client-row");
      var aiWinHint = document.getElementById("after-install-win-no-answer-hint");
      if (aiClientRow) aiClientRow.classList.toggle("is-disabled", winNoAnswer);
      if (aiWinHint) aiWinHint.hidden = !winNoAnswer;
      var cliRadios = form.querySelectorAll('input[name="after_install_client"]');
      for (var ci = 0; ci < cliRadios.length; ci++) {
        cliRadios[ci].disabled = winNoAnswer;
      }
      var srvVal = checked("after_install_server");
      var cliVal = checked("after_install_client");
      var srvBadge = form.querySelector('[data-ai-override-badge="server"]');
      var cliBadge = form.querySelector('[data-ai-override-badge="client"]');
      if (srvBadge) srvBadge.hidden = !srvVal || srvVal.value === "inherit";
      if (cliBadge) cliBadge.hidden = winNoAnswer || !cliVal || cliVal.value === "inherit";
    }
    var scriptTitle = "";
    if (answer && answer.value !== "0") {
      scriptTitle = answer.dataset.title || "";
    } else if (autoinstall && autoinstall.value !== "0") {
      scriptTitle = autoinstall.dataset.title || "";
    }
    var osTitle = profile ? (profile.dataset.title || "") : "";

    if (!titleEdited) {
      title.value = composeMenuTitle(osTitle, scriptTitle);
    }
    var titleValid = applyFieldValidation(title, titleError, false);
    var folderValid = applyFieldValidation(folder, folderError, true);
    var hasInvalidMenuFields = !titleValid || !folderValid;
    var drivers = winpe && form.querySelectorAll('input[name="package"]:checked, input[name="inf"]:checked').length > 0;
    text("summary-build", (drivers || profile && profile.dataset.prepare === "true") ? (en ? "needed, a few minutes" : "нужна, несколько минут") : (en ? "not needed" : "не нужна"));

    function setExtraRow(rowId, valId, visible, label, active) {
      var row = document.getElementById(rowId);
      if (row) row.hidden = !visible;
      var val = document.getElementById(valId);
      if (val) {
        val.textContent = label;
        val.classList.toggle("is-active", !!active);
      }
    }
    var wimChanged = !!(wimSel.bootItem || wimSel.instItem);
    var wimLabel = en ? "boot.wim and install.wim from ISO" : "boot.wim и install.wim из ISO";
    if (wimChanged) {
      var wParts = [];
      if (wimSel.bootItem) wParts.push("boot.wim: " + wimSel.bootItem.title);
      if (wimSel.instItem) wParts.push((wimSel.instItem.install_file || "install.wim") + ": " + wimSel.instItem.title);
      wimLabel = wParts.join(" · ");
    }
    setExtraRow("extra-row-wim", "extra-val-wim", windows && !isBareWim, wimLabel, wimChanged);

    var selectedInfs = winpe ? form.querySelectorAll('input[name="inf"]:checked').length : 0;
    var winpeLabel = selectedInfs > 0 ? (en ? ("selected INF: " + selectedInfs) : ("выбрано INF: " + selectedInfs)) : (en ? "none selected" : "не выбраны");
    setExtraRow("extra-row-winpe", "extra-val-winpe", winpe, winpeLabel, selectedInfs > 0);

    var osDrvMode = checked("os_drivers_mode");
    var osDrvModeVal = osDrvMode ? osDrvMode.value : "off";
    var osDrvLabel = en ? "off" : "выключено";
    if (osDrvModeVal === "auto") {
      osDrvLabel = en ? "auto by model" : "авто по модели";
    } else if (osDrvModeVal === "manual") {
      var manCnt = form.querySelectorAll('input[name="os_driver_pack_ids"]:checked').length;
      osDrvLabel = en ? ("manual (" + manCnt + ")") : ("вручную (" + manCnt + ")");
    }
    setExtraRow("extra-row-osdrv", "extra-val-osdrv", windows, osDrvLabel, osDrvModeVal !== "off");

    var swShow = !!(windows || isUbuntu || isLinuxInstaller);
    var swOrderRows = document.querySelectorAll("#sw-order-list [data-sw-row]");
    var swBundleCnt = 0, swPkgCnt = 0;
    swOrderRows.forEach(function (r) {
      if (r.dataset.swKind === "bundle") swBundleCnt++;
      else swPkgCnt++;
    });
    var swRes = resolveSoftwareRows(swOrderRows);
    var swLabel = en ? "none selected" : "не выбрано";
    if (swOrderRows.length > 0) {
      var parts = [];
      if (swBundleCnt > 0) parts.push((en ? "bundles: " : "наборов: ") + swBundleCnt);
      if (swPkgCnt > 0) parts.push((en ? "packages: " : "пакетов: ") + swPkgCnt);
      swLabel = parts.join(", ");
      if (swBundleCnt > 0) {
        swLabel += (en ? " · total " : " · итого ") + swRes.resolved.length;
      }
    }
    setExtraRow("extra-row-sw", "extra-val-sw", swShow, swLabel, swOrderRows.length > 0);

    var afterShow = !(kind === "winpe_iso" || isCustomWinPE || isMemtest);
    var srvV = checked("after_install_server");
    var cliV = checked("after_install_client");
    var winNoAnsNow = !!(windows && (!answer || answer.value === "0"));
    var afterOverrides = [];
    if (srvV && srvV.value !== "inherit") afterOverrides.push((en ? "server: " : "сервер: ") + (srvV.value === "on" ? (en ? "on" : "вкл") : (en ? "off" : "выкл")));
    if (!winNoAnsNow && cliV && cliV.value !== "inherit") afterOverrides.push("UEFI: " + (cliV.value === "on" ? (en ? "on" : "вкл") : (en ? "off" : "выкл")));
    setExtraRow("extra-row-after", "extra-val-after", afterShow, afterOverrides.length ? afterOverrides.join(" · ") : (en ? "same as all machines" : "как для всех машин"), afterOverrides.length > 0);

    var mtCmdEl = document.getElementById("i-kernel-cmdline");
    var mtCmd = mtCmdEl ? mtCmdEl.value.trim() : "";
    setExtraRow("extra-row-memtest", "extra-val-memtest", isMemtest, mtCmd || (en ? "default" : "по умолчанию"), !!mtCmd);

    var lxCmdEl = document.getElementById("i-linux-kernel-cmdline");
    var lxCmd = lxCmdEl ? lxCmdEl.value.trim() : "";
    setExtraRow("extra-row-linux-opts", "extra-val-linux-opts", isLinux, lxCmd || (en ? "default" : "по умолчанию"), !!lxCmd);

    var extraCard = document.getElementById("extra-options-card");
    if (extraCard) {
      var extraRows = Array.from(extraCard.querySelectorAll(".extra-opt-row"));
      var firstVis = true;
      extraRows.forEach(function (r) {
        if (!r.hidden) {
          r.classList.toggle("is-first-visible", firstVis);
          firstVis = false;
        } else {
          r.classList.remove("is-first-visible");
        }
      });
      extraCard.hidden = firstVis;
    }

    var isEditMode = !form.querySelector("#install-submit-menu");
    var unchangedEdit = isEditMode && installInitialSnap !== null && captureInstallFormSnap() === installInitialSnap;
    submitBtns.forEach(function (btn) {
      if (!btn.dataset.submitting) {
        btn.disabled = blockedByWIMCompat || blockedByUnconfirmedWarning || hasInvalidMenuFields || unchangedEdit;
        btn.textContent = btn.dataset.defaultLabel || btn.textContent;
      }
    });
    syncOptDialogApplyButtons();
  }

  var installInitialSnap = null;
  function captureInstallFormSnap() {
    var fd = new FormData(form);
    var pairs = [];
    fd.forEach(function (v, k) {
      if (k === "csrf" || k === "add_to_menu") return;
      pairs.push(k + "=" + String(v));
    });
    return pairs.join("\n");
  }

  var swCtxFilter = "all";
  var swCatalogMode = (function () {
    var activeModeBtn = document.querySelector("[data-sw-mode].is-on");
    return activeModeBtn ? (activeModeBtn.dataset.swMode || "packages") : "packages";
  })();
  var swShowResolved = false;

  var swCatalogData = (function () {
    var step = document.getElementById("software-packages-step");
    var parsed = { packages: [], bundles: [] };
    if (step) {
      try {
        parsed = JSON.parse(step.getAttribute("data-sw-catalog") || "{}") || parsed;
      } catch (_) {}
    }
    var pkgById = {};
    (parsed.packages || []).forEach(function (p) { pkgById[String(p.id)] = p; });
    var bundleById = {};
    (parsed.bundles || []).forEach(function (b) { bundleById[String(b.id)] = b; });
    // Hydrate bundle previews & search text in catalog rows.
    document.querySelectorAll("[data-sw-bundle-preview]").forEach(function (el) {
      var bid = el.getAttribute("data-sw-bundle-preview");
      var b = bundleById[bid];
      if (!b) return;
      var names = (b.package_ids || []).map(function (pid) {
        var p = pkgById[String(pid)];
        return p ? p.name : "";
      }).filter(Boolean);
      el.textContent = names.length ? names.join(", ") : (en ? "Empty bundle" : "Пустой набор");
      el.title = names.join(", ");
      var catRow = el.closest("[data-sw-cat]");
      if (catRow && names.length) {
        catRow.dataset.search = (catRow.dataset.search || "") + " " + names.join(" ");
      }
      var metaEl = document.querySelector('[data-sw-bundle-meta="' + bid + '"]');
      if (metaEl) {
        var bytes = 0;
        (b.package_ids || []).forEach(function (pid) {
          var p = pkgById[String(pid)];
          if (p) bytes += Number(p.total_bytes) || 0;
        });
        metaEl.textContent = String((b.package_ids || []).length) + " · " + formatSWBytes(bytes);
      }
    });
    return { pkgById: pkgById, bundleById: bundleById };
  })();

  function formatSWBytes(n) {
    if (!n || n <= 0) return en ? "0 B" : "0 Б";
    var units = en ? ["B", "KB", "MB", "GB"] : ["Б", "КБ", "МБ", "ГБ"];
    var idx = 0, val = n;
    while (val >= 1024 && idx < units.length - 1) { val /= 1024; idx++; }
    return (idx === 0 ? String(Math.round(val)) : val.toFixed(1)) + " " + units[idx];
  }

  function resolveSoftwareRows(rows) {
    var seen = {};
    var resolved = [];
    var skipped = 0;
    var totalBytes = 0;
    Array.from(rows || []).forEach(function (row) {
      var kind = row.dataset.swKind || "package";
      var id = row.dataset.swId || "";
      if (kind === "bundle") {
        var b = swCatalogData.bundleById[id];
        if (!b) return;
        (b.package_ids || []).forEach(function (pid) {
          var p = swCatalogData.pkgById[String(pid)];
          if (!p) return;
          if (seen[String(pid)]) {
            skipped++;
          } else {
            seen[String(pid)] = true;
            totalBytes += Number(p.total_bytes) || 0;
            resolved.push({ pkg: p, from: (en ? "Bundle «" : "Набор «") + b.name + "»" });
          }
        });
      } else {
        var p = swCatalogData.pkgById[id];
        if (!p) return;
        if (seen[id]) {
          skipped++;
        } else {
          seen[id] = true;
          totalBytes += Number(p.total_bytes) || 0;
          resolved.push({ pkg: p, from: en ? "individual" : "отдельно" });
        }
      }
    });
    return { resolved: resolved, skipped: skipped, totalBytes: totalBytes };
  }

  function renderSoftwareResolved(rows) {
    var bar = document.getElementById("sw-resolved-bar");
    var sumEl = document.getElementById("sw-resolved-summary");
    var toggleBtn = document.getElementById("sw-toggle-resolved");
    var preview = document.getElementById("sw-resolved-preview");
    if (!bar || !sumEl || !preview) return;
    if (!rows || rows.length === 0) {
      bar.hidden = true;
      preview.hidden = true;
      return;
    }
    var res = resolveSoftwareRows(rows);
    bar.hidden = false;
    var textVal = (en ? "Total packages: " : "Итого пакетов: ") + res.resolved.length + " (" + formatSWBytes(res.totalBytes) + ")";
    if (res.skipped > 0) {
      textVal += (en ? " · duplicates skipped: " : " · повторов пропущено: ") + res.skipped;
    }
    sumEl.textContent = textVal;
    if (toggleBtn) {
      toggleBtn.hidden = res.resolved.length === 0;
      toggleBtn.textContent = swShowResolved ? (en ? "Hide result" : "Скрыть итог") : (en ? "Show result" : "Показать итог");
    }
    preview.hidden = !swShowResolved || res.resolved.length === 0;
    if (!preview.hidden) {
      preview.textContent = "";
      res.resolved.forEach(function (item, idx) {
        var r = document.createElement("div");
        r.className = "sw-resolved-item";
        var n = document.createElement("span");
        n.className = "sw-num";
        n.textContent = String(idx + 1);
        var nm = document.createElement("span");
        nm.textContent = item.pkg.name || item.pkg.slug;
        var src = document.createElement("span");
        src.className = "sw-resolved-src";
        src.textContent = item.from;
        r.appendChild(n);
        r.appendChild(nm);
        r.appendChild(src);
        preview.appendChild(r);
      });
    }
  }

  function populateSoftwareOrderMain(row) {
    var main = row.querySelector("[data-sw-order-main]");
    if (!main || main.childNodes.length > 0) return;
    var kind = row.dataset.swKind || "package";
    var id = row.dataset.swId || "";
    if (kind === "bundle") {
      var b = swCatalogData.bundleById[id];
      var titleWrap = document.createElement("strong");
      titleWrap.textContent = b ? b.name : ("#" + id);
      titleWrap.title = b ? b.name : "";
      var chip = document.createElement("span");
      chip.className = "chip chip-accent sw-bundle-tag";
      var cnt = b && b.package_ids ? b.package_ids.length : 0;
      chip.textContent = (en ? "Bundle · " : "Набор · ") + cnt;
      titleWrap.appendChild(document.createTextNode(" "));
      titleWrap.appendChild(chip);
      var sub = document.createElement("span");
      sub.className = "sw-order-sub";
      var names = b ? (b.package_ids || []).map(function (pid) {
        var p = swCatalogData.pkgById[String(pid)];
        return p ? p.name : "";
      }).filter(Boolean) : [];
      sub.textContent = names.length ? names.join(" → ") : (en ? "Empty bundle" : "Пустой набор");
      main.appendChild(titleWrap);
      main.appendChild(sub);
    } else {
      var p = swCatalogData.pkgById[id];
      var strong = document.createElement("strong");
      strong.textContent = p ? p.name : ("#" + id);
      strong.title = p ? p.name : "";
      var subP = document.createElement("span");
      var isUser = p && p.exec_context === "user";
      subP.className = "sw-order-sub" + (isUser ? " is-user" : "");
      subP.textContent = (isUser ? (en ? "On logon" : "При входе") : (en ? "System" : "Система")) + (p && p.size_label ? (" · " + p.size_label) : "");
      main.appendChild(strong);
      main.appendChild(subP);
    }
  }

  function createSoftwareOrderRow(catRow) {
    var token = catRow.dataset.swCat;
    var kind = catRow.dataset.swKind || "package";
    var id = catRow.dataset.swId || "";
    var row = document.createElement("div");
    row.className = "sw-order-row";
    row.dataset.swRow = token;
    row.dataset.swKind = kind;
    row.dataset.swId = id;
    row.dataset.os = catRow.dataset.os || "any";
    var hid = document.createElement("input");
    hid.type = "hidden";
    hid.name = "software_items";
    hid.value = token;
    var num = document.createElement("span");
    num.className = "sw-num";
    num.setAttribute("data-sw-num", "");
    var main = document.createElement("div");
    main.className = "sw-order-main";
    main.setAttribute("data-sw-order-main", "");
    var acts = document.createElement("div");
    acts.className = "sw-order-actions";
    var bUp = document.createElement("button");
    bUp.type = "button";
    bUp.className = "btn btn-sm";
    bUp.setAttribute("data-sw-up", "");
    bUp.title = en ? "Move up" : "Выше";
    bUp.textContent = "↑";
    var bDown = document.createElement("button");
    bDown.type = "button";
    bDown.className = "btn btn-sm";
    bDown.setAttribute("data-sw-down", "");
    bDown.title = en ? "Move down" : "Ниже";
    bDown.textContent = "↓";
    var bRem = document.createElement("button");
    bRem.type = "button";
    bRem.className = "btn btn-sm";
    bRem.setAttribute("data-sw-remove", "");
    bRem.title = en ? "Remove" : "Убрать";
    bRem.textContent = "×";
    acts.appendChild(bUp);
    acts.appendChild(bDown);
    acts.appendChild(bRem);
    row.appendChild(hid);
    row.appendChild(num);
    row.appendChild(main);
    row.appendChild(acts);
    populateSoftwareOrderMain(row);
    return row;
  }

  var optDialogSnapshots = new WeakMap();

  function captureOptDialogSnapshot(dlg) {
    var controls = [];
    dlg.querySelectorAll("input, select, textarea").forEach(function (el) {
      if (el.type === "search" || el.type === "hidden" || el.hasAttribute("data-sw-check")) return;
      controls.push({
        el: el,
        isToggle: el.type === "checkbox" || el.type === "radio",
        checked: !!el.checked,
        value: el.value
      });
    });
    var swList = dlg.querySelector("#sw-order-list");
    var swOrder = swList ? Array.from(swList.querySelectorAll("[data-sw-row]")).map(function (r) { return r.dataset.swRow; }) : null;
    return { controls: controls, swOrder: swOrder };
  }

  function isOptDialogDirty(dlg) {
    var snap = optDialogSnapshots.get(dlg);
    if (!snap) return false;
    for (var i = 0; i < snap.controls.length; i++) {
      var c = snap.controls[i];
      if (c.isToggle ? (!!c.el.checked !== c.checked) : (c.el.value !== c.value)) return true;
    }
    if (snap.swOrder !== null) {
      var swList = dlg.querySelector("#sw-order-list");
      var curOrder = swList ? Array.from(swList.querySelectorAll("[data-sw-row]")).map(function (r) { return r.dataset.swRow; }) : [];
      if (curOrder.length !== snap.swOrder.length) return true;
      for (var j = 0; j < curOrder.length; j++) {
        if (curOrder[j] !== snap.swOrder[j]) return true;
      }
    }
    return false;
  }

  function restoreOptDialogSnapshot(dlg) {
    var snap = optDialogSnapshots.get(dlg);
    if (!snap) return;
    snap.controls.forEach(function (c) {
      if (c.isToggle) c.el.checked = c.checked;
      else c.el.value = c.value;
    });
    if (snap.swOrder !== null) {
      var swList = dlg.querySelector("#sw-order-list");
      var swCat = dlg.querySelector("#sw-catalog-list");
      if (swList && swCat) {
        swList.querySelectorAll("[data-sw-row]").forEach(function (r) { r.remove(); });
        snap.swOrder.forEach(function (id) {
          var catRow = swCat.querySelector('[data-sw-cat="' + id + '"]');
          if (catRow) swList.appendChild(createSoftwareOrderRow(catRow));
        });
      }
    }
    optDialogSnapshots.delete(dlg);
    syncMemtestFlagButtons();
    update();
  }

  function syncOptDialogApplyButtons() {
    form.querySelectorAll("dialog.opt-dialog").forEach(function (dlg) {
      var btn = dlg.querySelector("[data-opt-dialog-apply]");
      if (btn) btn.disabled = !isOptDialogDirty(dlg);
    });
  }

  form.querySelectorAll("dialog.opt-dialog").forEach(function (dlg) {
    dlg._ombIsDirty = function () { return isOptDialogDirty(dlg); };
    dlg.addEventListener("cancel", function () {
      restoreOptDialogSnapshot(dlg);
    });
  });

  form.addEventListener("click", function (e) {
    var openOptBtn = e.target.closest("[data-opt-dialog-open]");
    if (openOptBtn) {
      e.preventDefault();
      var optDlg = document.getElementById(openOptBtn.dataset.optDialogOpen);
      if (optDlg && typeof optDlg.showModal === "function") {
        optDialogSnapshots.set(optDlg, captureOptDialogSnapshot(optDlg));
        syncOptDialogApplyButtons();
        optDlg.showModal();
      }
      return;
    }
    var applyOptBtn = e.target.closest("[data-opt-dialog-apply]");
    if (applyOptBtn) {
      e.preventDefault();
      var applyDlg = applyOptBtn.closest("dialog");
      if (applyDlg) {
        optDialogSnapshots.delete(applyDlg);
        applyDlg.close();
      }
      syncMemtestFlagButtons();
      update();
      return;
    }
    var cancelOptBtn = e.target.closest("[data-opt-dialog-cancel]");
    if (cancelOptBtn) {
      e.preventDefault();
      var cancelDlg = cancelOptBtn.closest("dialog");
      if (cancelDlg) {
        restoreOptDialogSnapshot(cancelDlg);
        cancelDlg.close();
      }
      return;
    }
    var modeBtn = e.target.closest("[data-source-mode]");
    if (modeBtn) {
      e.preventDefault();
      setSourceMode(modeBtn.dataset.sourceMode);
      return;
    }
    var pickBtn = e.target.closest("[data-wim-pick]");
    if (pickBtn) {
      e.preventDefault();
      openWIMPicker(pickBtn.dataset.wimPick);
      return;
    }
    var resetBtn = e.target.closest("[data-wim-reset]");
    if (resetBtn) {
      e.preventDefault();
      if (resetBtn.dataset.wimReset === "boot" && bootInput) bootInput.value = "0";
      if (resetBtn.dataset.wimReset === "install" && instInput) instInput.value = "0";
      update();
      return;
    }
    var swModeBtn = e.target.closest("[data-sw-mode]");
    if (swModeBtn) {
      e.preventDefault();
      swCatalogMode = swModeBtn.dataset.swMode || "packages";
      form.querySelectorAll("[data-sw-mode]").forEach(function (b) {
        b.classList.toggle("is-on", b.dataset.swMode === swCatalogMode);
      });
      update();
      return;
    }
    var swToggleRes = e.target.closest("#sw-toggle-resolved");
    if (swToggleRes) {
      e.preventDefault();
      swShowResolved = !swShowResolved;
      update();
      return;
    }
    var swCtxBtn = e.target.closest("[data-sw-ctx]");
    if (swCtxBtn) {
      e.preventDefault();
      swCtxFilter = swCtxBtn.dataset.swCtx || "all";
      form.querySelectorAll("[data-sw-ctx]").forEach(function (b) {
        b.classList.toggle("is-on", b.dataset.swCtx === swCtxFilter);
      });
      update();
      return;
    }
    var swClearBtn = e.target.closest("#sw-clear-all");
    if (swClearBtn) {
      e.preventDefault();
      var swListClr = document.getElementById("sw-order-list");
      if (swListClr) {
        swListClr.querySelectorAll("[data-sw-row]").forEach(function (r) { r.remove(); });
        update();
      }
      return;
    }
    var swUp = e.target.closest("[data-sw-up]");
    if (swUp) {
      e.preventDefault();
      var rUp = swUp.closest("[data-sw-row]");
      if (rUp && rUp.previousElementSibling) {
        rUp.parentNode.insertBefore(rUp, rUp.previousElementSibling);
        update();
      }
      return;
    }
    var swDown = e.target.closest("[data-sw-down]");
    if (swDown) {
      e.preventDefault();
      var rDown = swDown.closest("[data-sw-row]");
      if (rDown && rDown.nextElementSibling) {
        rDown.parentNode.insertBefore(rDown.nextElementSibling, rDown);
        update();
      }
      return;
    }
    var swRem = e.target.closest("[data-sw-remove]");
    if (swRem) {
      e.preventDefault();
      var rRem = swRem.closest("[data-sw-row]");
      if (rRem) {
        rRem.remove();
        update();
      }
      return;
    }
    var moreBtn = e.target.closest("[data-step-more]");
    if (moreBtn) {
      e.preventDefault();
      var stepKey = moreBtn.dataset.stepMore;
      expandedSteps[stepKey] = !expandedSteps[stepKey];
      update();
      return;
    }
    var flagBtn = e.target.closest("[data-memtest-flag]");
    if (flagBtn) {
      e.preventDefault();
      var cmdInput = document.getElementById("i-kernel-cmdline");
      if (!cmdInput) return;
      var flag = flagBtn.dataset.memtestFlag;
      var tokens = cmdInput.value.trim().split(/\s+/).filter(Boolean);
      var idx = tokens.indexOf(flag);
      if (idx >= 0) tokens.splice(idx, 1); else tokens.push(flag);
      cmdInput.value = tokens.join(" ");
      update();
    }
    var linuxFlagBtn = e.target.closest("[data-linux-flag]");
    if (linuxFlagBtn) {
      e.preventDefault();
      var lCmdInput = document.getElementById("i-linux-kernel-cmdline");
      if (!lCmdInput) return;
      var lFlag = linuxFlagBtn.dataset.linuxFlag;
      var lTokens = lCmdInput.value.trim().split(/\s+/).filter(Boolean);
      var lIdx = lTokens.indexOf(lFlag);
      if (lIdx >= 0) lTokens.splice(lIdx, 1); else lTokens.push(lFlag);
      lCmdInput.value = lTokens.join(" ");
      syncMemtestFlagButtons();
      update();
    }
  });

  function syncMemtestFlagButtons() {
    var cmdInput = document.getElementById("i-kernel-cmdline");
    if (cmdInput) {
      var tokens = cmdInput.value.trim().split(/\s+/).filter(Boolean);
      form.querySelectorAll("[data-memtest-flag]").forEach(function (btn) {
        btn.classList.toggle("is-active", tokens.indexOf(btn.dataset.memtestFlag) >= 0);
      });
    }
    var lCmdInput = document.getElementById("i-linux-kernel-cmdline");
    if (lCmdInput) {
      var lTokens = lCmdInput.value.trim().split(/\s+/).filter(Boolean);
      form.querySelectorAll("[data-linux-flag]").forEach(function (btn) {
        btn.classList.toggle("is-active", lTokens.indexOf(btn.dataset.linuxFlag) >= 0);
      });
    }
  }

  function toggleSoftwareCheckbox(cb) {
    var id = cb.dataset.swCheck;
    var swListEl = document.getElementById("sw-order-list");
    var catRow = cb.closest("[data-sw-cat]");
    if (!swListEl || !catRow) return;
    var existing = swListEl.querySelector('[data-sw-row="' + id + '"]');
    if (cb.checked && !existing) {
      swListEl.appendChild(createSoftwareOrderRow(catRow));
    } else if (!cb.checked && existing) {
      existing.remove();
    }
  }

  form.addEventListener("change", function (e) {
    if (e.target && e.target.matches && e.target.matches("[data-sw-check]")) {
      toggleSoftwareCheckbox(e.target);
    }
    syncMemtestFlagButtons();
    update();
  });
  form.addEventListener("input", function (e) {
    if (e.target && e.target.matches && e.target.matches("[data-sw-check]")) {
      toggleSoftwareCheckbox(e.target);
    }
    syncMemtestFlagButtons();
    update();
  });
  syncMemtestFlagButtons();
  form.addEventListener("submit", function (e) {
    var titleValid = applyFieldValidation(title, titleError, false);
    var folderValid = applyFieldValidation(folder, folderError, true);
    if (!titleValid || !folderValid) {
      e.preventDefault();
      if (!titleValid) title.focus(); else folder.focus();
      return;
    }
    var activeBtn = e.submitter && submitBtns.indexOf(e.submitter) >= 0 ? e.submitter : submitBtns[0];
    var hiddenAdd = form.querySelector('input[type="hidden"][data-submitter-add-menu="1"]');
    if (activeBtn && activeBtn.name === "add_to_menu" && activeBtn.value) {
      if (!hiddenAdd) {
        hiddenAdd = document.createElement("input");
        hiddenAdd.type = "hidden";
        hiddenAdd.name = "add_to_menu";
        hiddenAdd.dataset.submitterAddMenu = "1";
        form.appendChild(hiddenAdd);
      }
      hiddenAdd.value = activeBtn.value;
    } else if (hiddenAdd) {
      hiddenAdd.remove();
    }
    submitBtns.forEach(function (btn) {
      btn.dataset.submitting = "1";
      btn.disabled = true;
      if (btn === activeBtn) {
        btn.textContent = en ? "Saving…" : "Сохранение…";
      }
    });
  });
  update();
  if (!form.querySelector("#install-submit-menu")) {
    installInitialSnap = captureInstallFormSnap();
    update();
  }
})();
