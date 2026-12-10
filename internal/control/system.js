(function () {
  var card = document.getElementById("server-resources-card");
  var elSysTimeNow = document.getElementById("sys-time-now");
  var elSysTimeTz = document.getElementById("sys-time-tz");
  var elSysTimeSync = document.getElementById("sys-time-sync");
  var elDialogClock = document.getElementById("sys-time-dialog-clock");

  if (card) {
    var elCpuVal = document.getElementById("mon-cpu-val");
    var elCpuFill = document.getElementById("mon-cpu-fill");
    var elLoadAvg = document.getElementById("mon-loadavg");
    var elMemActive = document.getElementById("mon-mem-active");
    var elMemPct = document.getElementById("mon-mem-pct");
    var elMemFillUsed = document.getElementById("mon-mem-fill-used");
    var elMemFillCache = document.getElementById("mon-mem-fill-cache");
    var elMemUsed = document.getElementById("mon-mem-used");
    var elMemCache = document.getElementById("mon-mem-cache");
    var elMemFree = document.getElementById("mon-mem-free");
    var elNetRxRate = document.getElementById("mon-net-rx-rate");
    var elNetTxRate = document.getElementById("mon-net-tx-rate");
    var elNetTotals = document.getElementById("mon-net-totals");
    var elUptime = document.getElementById("mon-uptime");

    var timer = null;
    var inflight = false;

    function updateMetrics() {
      if (document.hidden || inflight) return;
      inflight = true;
      fetch("/api/system/metrics", {
        method: "GET",
        credentials: "same-origin",
        headers: { Accept: "application/json" }
      })
        .then(function (res) {
          if (!res.ok) throw new Error("status " + res.status);
          return res.json();
        })
        .then(function (d) {
          if (!d) return;
          if (d.server_time) {
            if (elSysTimeNow) elSysTimeNow.textContent = d.server_time;
            if (elDialogClock) elDialogClock.textContent = d.server_time;
          }
          if (d.time_status) {
            var ts = d.time_status;
            if (elSysTimeTz && ts.timezone) {
              elSysTimeTz.textContent = ts.timezone;
            }
            if (elSysTimeSync && typeof elSysTimeSync.replaceChildren === "function") {
              var dot = document.createElement("span");
              dot.className = ts.ntp_enabled && ts.ntp_synchronized ? "dot dot-ok" : "dot dot-accent";
              if (ts.ntp_enabled) {
                var label = document.createTextNode((ts.status_label || "NTP") + " · ");
                var tail = document.createElement("span");
                if (ts.servers_text) {
                  tail.className = "mono";
                  tail.textContent = ts.servers_text;
                } else {
                  tail.className = "muted";
                  tail.textContent = ts.default_label || "";
                }
                elSysTimeSync.replaceChildren(dot, label, tail);
              } else {
                elSysTimeSync.replaceChildren(dot, document.createTextNode(ts.status_label || ""));
              }
            }
          }
          if (!d.available) return;
          var cpuPct = Math.round(d.cpu_percent || 0);
          if (elCpuVal) elCpuVal.textContent = cpuPct + "%";
          if (elCpuFill) {
            elCpuFill.style.width = cpuPct + "%";
            if (d.cpu_percent > 90) {
              elCpuFill.classList.add("meter-danger");
            } else {
              elCpuFill.classList.remove("meter-danger");
            }
          }
          if (elLoadAvg && d.load_avg_str) {
            elLoadAvg.textContent = "LA: " + d.load_avg_str;
          }
          if (elMemActive && d.mem_active_human && d.mem_total_human) {
            elMemActive.textContent = d.mem_active_human + " / " + d.mem_total_human;
          }
          if (elMemPct) {
            elMemPct.textContent = "(" + Math.round(d.mem_percent || 0) + "%)";
          }
          if (elMemFillUsed) {
            elMemFillUsed.style.width = (d.mem_used_percent || 0).toFixed(1) + "%";
          }
          if (elMemFillCache) {
            elMemFillCache.style.width = (d.mem_cache_percent || 0).toFixed(1) + "%";
          }
          if (elMemUsed && d.mem_used_human) elMemUsed.textContent = d.mem_used_human;
          if (elMemCache && d.mem_cache_human) elMemCache.textContent = d.mem_cache_human;
          if (elMemFree && d.mem_free_human) elMemFree.textContent = d.mem_free_human;
          if (elNetRxRate && d.rx_rate_human) elNetRxRate.textContent = d.rx_rate_human;
          if (elNetTxRate && d.tx_rate_human) elNetTxRate.textContent = d.tx_rate_human;
          if (elNetTotals && d.rx_total_human && d.tx_total_human) {
            elNetTotals.textContent = "↓ " + d.rx_total_human + " · ↑ " + d.tx_total_human;
          }
          if (elUptime && d.uptime_human) {
            elUptime.textContent = d.uptime_human;
          }
        })
        .catch(function () {})
        .finally(function () {
          inflight = false;
        });
    }

    function startPolling() {
      if (timer) return;
      timer = setInterval(updateMetrics, 2500);
    }

    function stopPolling() {
      if (!timer) return;
      clearInterval(timer);
      timer = null;
    }

    document.addEventListener("visibilitychange", function () {
      if (document.hidden) {
        stopPolling();
      } else {
        updateMetrics();
        startPolling();
      }
    });

    if (!document.hidden) {
      startPolling();
    }
  }

  var timeDialog = document.getElementById("system-time-dialog");
  if (!timeDialog) return;

  var form = timeDialog.querySelector("form");
  var tzSelect = timeDialog.querySelector('select[name="timezone"]');
  var radioNtp = timeDialog.querySelector('input[name="mode"][value="ntp"]');
  var radioManual = timeDialog.querySelector('input[name="mode"][value="manual"]');
  var ntpInput = timeDialog.querySelector('input[name="ntp_servers"]');
  var manualInput = timeDialog.querySelector('input[name="manual_time"]');
  var browserBtn = timeDialog.querySelector("[data-time-browser-now]");
  var submitBtn = timeDialog.querySelector("button.btn-primary");
  var cancelBtn = timeDialog.querySelector("[data-dialog-cancel]");
  var modeCards = timeDialog.querySelectorAll("[data-time-mode-card]");

  if (!form || !tzSelect || !radioNtp || !radioManual || !submitBtn) return;

  var initialTZ = form.getAttribute("data-initial-tz") || "";
  var initialMode = form.getAttribute("data-initial-mode") || "ntp";
  var initialNTP = normalizeServers(form.getAttribute("data-initial-ntp") || "");
  var initialManual = form.getAttribute("data-initial-manual") || "";

  function normalizeServers(raw) {
    return String(raw || "")
      .split(/[\s,]+/)
      .filter(Boolean)
      .join(" ");
  }

  function currentMode() {
    return radioManual.checked ? "manual" : "ntp";
  }

  function syncModeUI() {
    var mode = currentMode();
    var isNtp = mode === "ntp";
    if (ntpInput) ntpInput.disabled = !isNtp;
    if (manualInput) manualInput.disabled = isNtp;
    if (browserBtn) browserBtn.disabled = isNtp;
    modeCards.forEach(function (el) {
      var kind = el.getAttribute("data-time-mode-card");
      el.classList.toggle("is-selected", kind === mode);
    });
  }

  function updateSubmitGate() {
    var mode = currentMode();
    var tzChanged = tzSelect.value !== initialTZ;
    var modeChanged = mode !== initialMode;
    var ntpChanged = mode === "ntp" && ntpInput && normalizeServers(ntpInput.value) !== initialNTP;
    var manualChanged = mode === "manual" && manualInput && manualInput.value !== initialManual;
    var dirty = tzChanged || modeChanged || ntpChanged || manualChanged;
    submitBtn.disabled = !dirty;
  }

  function resetDialog() {
    tzSelect.value = initialTZ;
    radioNtp.checked = initialMode === "ntp";
    radioManual.checked = initialMode === "manual";
    if (ntpInput) ntpInput.value = form.getAttribute("data-initial-ntp") || "";
    if (manualInput) manualInput.value = initialManual;
    syncModeUI();
    updateSubmitGate();
  }

  document.querySelectorAll("[data-system-time-open]").forEach(function (btn) {
    btn.addEventListener("click", function () {
      resetDialog();
      timeDialog.showModal();
    });
  });

  modeCards.forEach(function (el) {
    el.addEventListener("click", function (e) {
      if (e.target && (e.target.tagName === "INPUT" && e.target.type !== "radio" || e.target.tagName === "BUTTON")) {
        return;
      }
      var kind = el.getAttribute("data-time-mode-card");
      if (kind === "ntp") {
        radioNtp.checked = true;
        radioManual.checked = false;
      } else {
        radioNtp.checked = false;
        radioManual.checked = true;
      }
      syncModeUI();
      updateSubmitGate();
    });
  });

  form.addEventListener("change", function () {
    syncModeUI();
    updateSubmitGate();
  });

  form.addEventListener("input", function () {
    updateSubmitGate();
  });

  form.addEventListener("submit", function (e) {
    if (submitBtn.disabled) {
      e.preventDefault();
    }
  });

  if (browserBtn && manualInput) {
    browserBtn.addEventListener("click", function () {
      var d = new Date();
      var pad = function (n) { return String(n).padStart(2, "0"); };
      manualInput.value =
        d.getFullYear() + "-" + pad(d.getMonth() + 1) + "-" + pad(d.getDate()) +
        "T" + pad(d.getHours()) + ":" + pad(d.getMinutes());
      updateSubmitGate();
    });
  }

  if (cancelBtn) {
    cancelBtn.addEventListener("click", function () {
      timeDialog.close();
    });
  }
})();

(function () {
  "use strict";
  const dialog = document.getElementById("omb-update-dialog");
  if (!dialog) return;

  const byID = (name) => document.getElementById("omb-update-" + name);
  const trigger = byID("open");
  const openLabel = trigger.textContent;
  const tabsBar = byID("tabs");
  const tabOnline = byID("tab-online");
  const tabArchive = byID("tab-archive");
  const onlinePane = byID("online-pane");
  const onlineIdle = byID("online-idle");
  const onlineRelease = byID("online-release");
  const onlineVer = byID("online-ver");
  const onlineMeta = byID("online-meta");
  const onlineLink = byID("online-link");
  const onlineMsg = byID("online-msg");
  const onlineSigHint = byID("online-sig-hint");
  const onlineShowLastBtn = byID("online-show-last");
  const goArchiveBtn = byID("go-archive");
  const checkBtn = byID("check");
  const fetchBtn = byID("fetch");
  const progressBox = byID("progress");
  const progressLabel = byID("progress-label");
  const progressMeta = byID("progress-meta");
  const progressFill = byID("progress-fill");
  const form = byID("form");
  const file = byID("file");
  const upload = byID("upload");
  const install = byID("install");
  const status = byID("status");
  const cardStatus = byID("card-status");
  const confirm = byID("confirm");
  const consoleBox = byID("console");
  const logBody = byID("log");
  const logBadge = byID("log-badge");
  const logCount = byID("log-count");
  const logToggle = byID("log-toggle");
  const logCopy = byID("log-copy");
  const showLastBtn = byID("show-last");
  const csrf = form.elements.csrf.value;
  let state = { state: "idle" };
  let activeTab = "online";
  let onlineChecking = false;
  let onlineResult = null;
  let pending = false;
  let polling = false;
  let choosing = false;
  let reloadPending = false;
  let observedInstall = "";
  let generation = 0;
  let logID = "";
  let logOffset = 0;
  let logLines = [];
  let logFetching = false;
  let logCollapsed = false;
  let showLastLog = false;
  let reconnectLine = null;
  let pollTimer = null;
  const rejectionReasons = ["invalid_archive", "verification_failed", "download_failed", "too_large"];
  const maxArchiveBytes = 1024 ** 3;

  function label(key) {
    return dialog.getAttribute("data-" + key.replaceAll("_", "-"));
  }

  function formatMiB(bytes) {
    if (!bytes || bytes <= 0) return "";
    return (bytes / (1024 * 1024)).toFixed(1) + " MiB";
  }

  function formatISODate(raw) {
    if (!raw) return "";
    const d = new Date(raw);
    if (Number.isNaN(d.getTime())) return "";
    const pad = (n) => String(n).padStart(2, "0");
    return pad(d.getDate()) + "." + pad(d.getMonth() + 1) + "." + d.getFullYear();
  }

  function changeMessage(out, reconnecting) {
    let text = label(out.state) || label("unavailable");
    if (out.state === "rejected" && rejectionReasons.includes(out.reason)) text = label(out.reason);
    if ((out.state === "installing" || out.state === "checking") && out.phase) text = label(out.phase) || text;
    if (reconnecting) text = label("reconnect");
    else if (out.detail && ["failed", "rolled_back", "rejected", "recovery_required"].includes(out.state)) {
      text = text + " " + out.detail;
    }
    return text;
  }

  function displayVersion(version) {
    return "v" + version.replace("~dev.", "-dev.");
  }

  function resetLogView() {
    logID = "";
    logOffset = 0;
    logLines = [];
    reconnectLine = null;
    if (logBody) logBody.textContent = "";
    updateLogMeta();
  }

  function appendLogElement(ts, kind, text) {
    if (!logBody) return;
    const row = document.createElement("div");
    row.className = "omb-update-line" +
      (kind === "phase" ? " omb-update-line-phase"
        : kind === "err" ? " omb-update-line-err"
        : kind === "ok" ? " omb-update-line-ok"
        : kind === "dim" ? " omb-update-line-dim"
        : "");
    const tsSpan = document.createElement("span");
    tsSpan.className = "omb-update-line-ts";
    tsSpan.textContent = ts || "";
    const textSpan = document.createElement("span");
    textSpan.textContent = kind === "phase" ? "▸ " + text : text;
    row.appendChild(tsSpan);
    row.appendChild(textSpan);
    logBody.appendChild(row);
    return row;
  }

  function setReconnectLine(visible) {
    if (!logBody) return;
    if (visible) {
      if (!reconnectLine) {
        const atBottom = logBody.scrollHeight - logBody.scrollTop - logBody.clientHeight < 36;
        const now = new Date();
        const ts = now.toTimeString().slice(0, 8);
        reconnectLine = appendLogElement(ts, "dim", label("reconnect") || "");
        if (atBottom) logBody.scrollTop = logBody.scrollHeight;
      }
      return;
    }
    if (reconnectLine) {
      reconnectLine.remove();
      reconnectLine = null;
    }
  }

  function updateLogMeta() {
    if (logCount) {
      logCount.textContent = logLines.length > 0 ? (logLines.length + " " + (label("log-lines") || "")) : "";
    }
    if (logCopy) {
      logCopy.disabled = logLines.length === 0;
    }
    if (logBadge) {
      let badgeKey = "";
      let badgeCls = "pill";
      if (state.state === "checking" || state.state === "installing") {
        badgeKey = "log-running";
        badgeCls = "pill pill-accent";
      } else if (state.state === "installed" || state.state === "ready") {
        badgeKey = "log-done";
        badgeCls = "pill pill-ok";
      } else if (state.state === "rolled_back") {
        badgeKey = "log-rolled-back";
        badgeCls = "pill pill-bad";
      } else if (["rejected", "failed", "recovery_required"].includes(state.state)) {
        badgeKey = "log-error";
        badgeCls = "pill pill-bad";
      }
      logBadge.hidden = !badgeKey;
      if (badgeKey) {
        logBadge.className = badgeCls;
        logBadge.textContent = label(badgeKey) || "";
      }
    }
    if (consoleBox && logBody && logToggle) {
      consoleBox.classList.toggle("is-collapsed", logCollapsed);
      logBody.hidden = logCollapsed;
      logToggle.setAttribute("aria-expanded", logCollapsed ? "false" : "true");
      logToggle.textContent = label(logCollapsed ? "log-expand" : "log-collapse") || "";
    }
  }

  async function fetchLog() {
    if (logFetching || !dialog.open || !consoleBox) return;
    const expectedID = state.id || "";
    const serverBytes = state.log_bytes || 0;
    if (expectedID && expectedID !== logID && logID !== "") {
      resetLogView();
    }
    if (serverBytes === 0 && logLines.length === 0 && state.state !== "checking" && state.state !== "installing") {
      return;
    }
    if (serverBytes > 0 && serverBytes <= logOffset && expectedID === logID) {
      return;
    }
    logFetching = true;
    try {
      const res = await fetch("/api/system/update/log?offset=" + encodeURIComponent(String(logOffset)), {
        headers: { Accept: "application/json" },
        redirect: "error"
      });
      if (!res.ok) return;
      const data = await res.json();
      if (!data || typeof data.next_offset !== "number") return;
      if (data.reset || (data.id && logID && data.id !== logID)) {
        resetLogView();
      }
      if (data.id) logID = data.id;
      if (data.chunk) {
        setReconnectLine(false);
        const atBottom = logBody.scrollHeight - logBody.scrollTop - logBody.clientHeight < 36;
        const parts = data.chunk.split("\n");
        for (let i = 0; i < parts.length; i++) {
          const raw = parts[i];
          if (!raw) continue;
          const firstTab = raw.indexOf("\t");
          const secondTab = firstTab >= 0 ? raw.indexOf("\t", firstTab + 1) : -1;
          let ts = "", kind = "info", text = raw;
          if (firstTab >= 0 && secondTab >= 0) {
            ts = raw.slice(0, firstTab);
            kind = raw.slice(firstTab + 1, secondTab);
            text = raw.slice(secondTab + 1);
          }
          logLines.push({ ts, kind, text });
          appendLogElement(ts, kind, text);
        }
        if (atBottom && !logCollapsed) {
          logBody.scrollTop = logBody.scrollHeight;
        }
      }
      logOffset = data.next_offset;
      updateLogMeta();
      if (data.next_offset < data.size) {
        window.setTimeout(fetchLog, 50);
      }
    } catch {
      // Ignore transient log poll errors during omb-control restart.
    } finally {
      logFetching = false;
    }
  }

  function schedulePoll() {
    if (pollTimer) {
      window.clearTimeout(pollTimer);
      pollTimer = null;
    }
    const active = state.state === "checking" || state.state === "installing";
    const interval = dialog.open && active ? 1000 : 2500;
    pollTimer = window.setTimeout(refresh, interval);
  }

  function setTab(nextTab) {
    activeTab = nextTab === "archive" ? "archive" : "online";
    if (tabOnline) {
      tabOnline.classList.toggle("is-active", activeTab === "online");
      tabOnline.setAttribute("aria-selected", activeTab === "online" ? "true" : "false");
    }
    if (tabArchive) {
      tabArchive.classList.toggle("is-active", activeTab === "archive");
      tabArchive.setAttribute("aria-selected", activeTab === "archive" ? "true" : "false");
    }
  }

  function renderOnlinePane(hiddenAll, hasLog, showConsole) {
    if (!onlinePane) return;
    onlinePane.hidden = hiddenAll || activeTab !== "online";
    if (onlinePane.hidden) return;

    const r = onlineResult;
    const isAvailable = Boolean(r && r.state === "available");
    const isUpToDate = Boolean(r && r.state === "up_to_date");
    const isNoAsset = Boolean(r && r.state === "no_asset");
    const isUnreachable = Boolean(r && r.state === "unreachable");

    if (onlineIdle) onlineIdle.hidden = onlineChecking || isAvailable || isUpToDate || isNoAsset || isUnreachable;
    if (onlineRelease) onlineRelease.hidden = !isAvailable || onlineChecking;
    if (onlineSigHint) onlineSigHint.hidden = !isAvailable || onlineChecking;

    if (isAvailable && onlineVer && onlineMeta && onlineLink) {
      const curDisp = r.current_version ? displayVersion(r.current_version) : displayVersion(dialog.dataset.version || "");
      const tgtDisp = r.tag || (r.target_version ? displayVersion(r.target_version) : "");
      onlineVer.textContent = curDisp + " → " + tgtDisp;
      const parts = [];
      if (r.asset_name) parts.push((label("upd-online-archive-label") || "Archive") + ": " + r.asset_name);
      if (r.asset_size) parts.push((label("upd-online-size-label") || "Size") + ": " + formatMiB(r.asset_size));
      const dt = formatISODate(r.published_at);
      if (dt) parts.push((label("upd-online-date-label") || "Published") + ": " + dt);
      onlineMeta.textContent = parts.join(" · ");
      if (r.release_url) {
        onlineLink.href = r.release_url;
        onlineLink.hidden = false;
      } else {
        onlineLink.hidden = true;
      }
    }

    if (onlineMsg) {
      if (onlineChecking) {
        onlineMsg.hidden = false;
        onlineMsg.dataset.tone = "";
        onlineMsg.textContent = label("upd-online-checking") || "";
      } else if (isUpToDate) {
        onlineMsg.hidden = false;
        onlineMsg.dataset.tone = "ok";
        onlineMsg.textContent = (label("upd-online-up-to-date") || "") + (r.current_version ? " (" + displayVersion(r.current_version) + ")" : "");
      } else if (isNoAsset) {
        onlineMsg.hidden = false;
        onlineMsg.dataset.tone = "error";
        onlineMsg.textContent = (label("upd-online-no-asset") || "") + (r.os_version ? " (Ubuntu " + r.os_version + ")" : "");
      } else if (isUnreachable) {
        onlineMsg.hidden = false;
        onlineMsg.dataset.tone = "error";
        onlineMsg.textContent = label("upd-online-unreachable") || "";
      } else {
        onlineMsg.hidden = true;
        onlineMsg.textContent = "";
      }
    }

    if (checkBtn) {
      checkBtn.disabled = pending || onlineChecking;
      checkBtn.className = isAvailable || isNoAsset || isUnreachable ? "btn" : "btn btn-primary";
      checkBtn.textContent = onlineChecking
        ? (label("upd-online-checking-btn") || "…")
        : (r ? (label("upd-online-recheck-btn") || label("upd-online-check-btn")) : label("upd-online-check-btn"));
    }
    if (fetchBtn) {
      fetchBtn.hidden = !isAvailable || onlineChecking;
      fetchBtn.disabled = pending || onlineChecking;
    }
    if (goArchiveBtn) {
      goArchiveBtn.hidden = onlineChecking || (!isNoAsset && !isUnreachable);
      goArchiveBtn.className = isNoAsset || isUnreachable ? "btn btn-primary" : "btn";
    }
    if (onlineShowLastBtn) {
      onlineShowLastBtn.hidden = onlineChecking || showConsole || !hasLog || isNoAsset || isUnreachable;
    }
  }

  function render(reconnecting = false) {
    const installing = state.state === "installing";
    const active = state.state === "checking" || installing;
    if (dialog.open && installing) observedInstall = state.id || "";
    const completed = state.state === "installed" && observedInstall !== "" && state.id === observedInstall;
    const ready = state.state === "ready" && !choosing;
    const recover = state.state === "recovery_required";
    const release = state.release || {};
    const message = changeMessage(state, reconnecting);
    const hasLog = logLines.length > 0 || (state.log_bytes || 0) > 0;
    const autoConsole = active || ready || recover || completed ||
      ["rejected", "failed", "rolled_back"].includes(state.state);
    const showConsole = Boolean(consoleBox) && ((autoConsole && (active || hasLog)) || (showLastLog && hasLog));
    const hideInputs = active || ready || recover || completed;

    const showAvailableCard = state.state === "idle" && onlineResult && onlineResult.state === "available" && onlineResult.tag;
    cardStatus.hidden = !showAvailableCard && (state.state === "idle" || state.state === "installed");
    if (!cardStatus.hidden) {
      const cardText = showAvailableCard
        ? (label("upd-online-card-available") || "") + " " + onlineResult.tag
        : message;
      if (cardStatus.textContent !== cardText) cardStatus.textContent = cardText;
    }

    if (status.textContent !== message) status.textContent = message;
    status.dataset.tone = ["installed", "ready"].includes(state.state) ? "ok"
      : ["rejected", "failed", "rolled_back", "recovery_required", "unavailable"].includes(state.state) ? "error"
      : "";
    status.hidden = state.state === "idle" || state.state === "installed" && !completed ||
      choosing && state.state === "ready";
    trigger.textContent = active || ready || recover ? label("open-update") : openLabel;

    if (tabsBar) tabsBar.hidden = hideInputs;
    setTab(activeTab);
    renderOnlinePane(hideInputs, hasLog, showConsole);

    form.hidden = hideInputs || activeTab !== "archive";
    upload.disabled = pending || file.files.length === 0;
    confirm.hidden = !ready;
    install.disabled = pending || !ready;
    byID("background").hidden = !installing;
    byID("recovery").hidden = !recover;

    if (progressBox && progressFill && progressLabel && progressMeta) {
      const downloading = state.state === "checking" && state.phase === "downloading" && (state.download_total || 0) > 0;
      progressBox.hidden = !downloading;
      if (downloading) {
        const done = state.download_done || 0;
        const total = state.download_total || 1;
        const pct = Math.min(100, Math.round((done / total) * 100));
        progressLabel.textContent = label("downloading") || "";
        progressMeta.textContent = formatMiB(done) + " / " + formatMiB(total) + " · " + pct + "%";
        progressFill.style.width = pct + "%";
      }
    }

    if (consoleBox) {
      consoleBox.hidden = !showConsole;
      dialog.classList.toggle("has-console", showConsole);
      setReconnectLine(reconnecting && showConsole);
      updateLogMeta();
    }
    if (showLastBtn) {
      showLastBtn.hidden = form.hidden || showConsole || !hasLog;
    }
    if (ready && release.current && release.target) {
      byID("transition").textContent = displayVersion(release.current) + " → " + displayVersion(release.target) +
        " · " + release.channel;
    }
  }

  async function request(path, body, contentType) {
    const options = {headers: {Accept: "application/json"}, redirect: "error"};
    if (body !== undefined) {
      options.method = "POST";
      options.body = body;
      options.headers["Content-Type"] = contentType;
      options.headers["X-CSRF-Token"] = csrf;
      if (path === "/system/update/upload" && body.name) {
        const encodedName = encodeURIComponent(body.name).replace(/['()*]/g,
          (character) => "%" + character.charCodeAt(0).toString(16));
        options.headers["Content-Disposition"] = "attachment; filename*=UTF-8''" + encodedName;
      }
    }
    const res = await fetch(path, options);
    const data = await res.json();
    if (!data || typeof data.state !== "string") throw new Error("update service returned no status");
    return data;
  }

  async function refresh() {
    if (pending || polling || document.hidden || reloadPending) {
      schedulePoll();
      return;
    }
    polling = true;
    const expected = generation;
    try {
      const next = await request("/api/system/update");
      if (pending || generation !== expected) return;
      if (next.state === "unavailable" && state.state === "installing") {
        render(true);
        return;
      }
      if (next.id !== state.id) choosing = false;
      const version = next.release && next.release.target;
      if (state.state === "installing" && next.state === "installed" && next.id === state.id &&
          version && dialog.dataset.version && version !== dialog.dataset.version) {
        reloadPending = true;
        if (!dialog.open || observedInstall !== next.id) {
          window.location.reload();
          return;
        }
        // Leave the result visible until the user closes the dialog.
        byID("version").textContent = displayVersion(version);
      }
      state = next;
      render();
      if (dialog.open) fetchLog();
    } catch {
      if (state.state === "installing") render(true);
    } finally {
      polling = false;
      schedulePoll();
    }
  }

  async function submit(path, body, contentType, optimisticState) {
    const prior = state;
    generation++;
    pending = true;
    if (path === "/system/update/upload" || path === "/system/update/fetch") {
      resetLogView();
      logCollapsed = false;
      showLastLog = false;
    }
    state = { ...state, state: optimisticState };
    render();
    try {
      const next = await request(path, body, contentType);
      // Control can stop after accepting installation but before responding.
      if (optimisticState !== "installing" || next.state !== "unavailable") state = next;
    } catch {
      if (optimisticState !== "installing") state = {state: "unavailable"};
    } finally {
      choosing = false;
      pending = false;
      if (state.state === "unavailable" && prior.state === "ready") state = prior;
      render();
      if (dialog.open) fetchLog();
      if (state.state === "installing" || state.state === "checking") refresh();
      else schedulePoll();
    }
  }

  trigger.addEventListener("click", () => {
    showLastLog = false;
    dialog.showModal();
    render();
    if (form.hidden) byID("title").focus();
    refresh();
  });
  dialog.addEventListener("close", () => {
    observedInstall = "";
    showLastLog = false;
    if (reloadPending) window.location.reload();
    else render();
  });
  if (logToggle) {
    logToggle.addEventListener("click", () => {
      logCollapsed = !logCollapsed;
      updateLogMeta();
      if (!logCollapsed && logBody) {
        logBody.scrollTop = logBody.scrollHeight;
      }
    });
  }
  if (logCopy) {
    logCopy.addEventListener("click", () => {
      if (logLines.length === 0) return;
      const text = logLines.map((l) => (l.ts ? l.ts + " " : "") + l.text).join("\n");
      const done = () => {
        logCopy.textContent = label("log-copied") || "";
        window.setTimeout(() => {
          logCopy.textContent = label("log-copy") || "";
        }, 1500);
      };
      if (navigator.clipboard && navigator.clipboard.writeText) {
        navigator.clipboard.writeText(text).then(done, done);
      } else {
        const ta = document.createElement("textarea");
        ta.value = text;
        ta.setAttribute("readonly", "");
        document.body.appendChild(ta);
        ta.select();
        try { document.execCommand("copy"); } catch {}
        ta.remove();
        done();
      }
    });
  }
  if (showLastBtn) {
    showLastBtn.addEventListener("click", () => {
      showLastLog = true;
      logCollapsed = false;
      render();
      fetchLog();
    });
  }
  if (onlineShowLastBtn) {
    onlineShowLastBtn.addEventListener("click", () => {
      showLastLog = true;
      logCollapsed = false;
      render();
      fetchLog();
    });
  }
  if (tabOnline) {
    tabOnline.addEventListener("click", () => {
      setTab("online");
      render();
    });
  }
  if (tabArchive) {
    tabArchive.addEventListener("click", () => {
      setTab("archive");
      render();
    });
  }
  if (goArchiveBtn) {
    goArchiveBtn.addEventListener("click", () => {
      setTab("archive");
      render();
      file.focus();
    });
  }
  if (checkBtn) {
    checkBtn.addEventListener("click", async () => {
      if (onlineChecking || pending) return;
      onlineChecking = true;
      render();
      try {
        const res = await fetch("/system/update/check", {
          method: "POST",
          headers: { Accept: "application/json", "X-CSRF-Token": csrf },
          redirect: "error"
        });
        const data = await res.json();
        onlineResult = data && typeof data.state === "string" ? data : { state: "unreachable" };
      } catch {
        onlineResult = { state: "unreachable" };
      } finally {
        onlineChecking = false;
        render();
      }
    });
  }
  if (fetchBtn) {
    fetchBtn.addEventListener("click", () => {
      if (!onlineResult || !onlineResult.tag || pending || onlineChecking) return;
      submit("/system/update/fetch", JSON.stringify({ tag: onlineResult.tag }), "application/json", "checking");
      byID("title").focus();
    });
  }
  file.addEventListener("change", () => {
    file.setCustomValidity("");
    render();
  });
  form.addEventListener("submit", (event) => {
    event.preventDefault();
    const archive = file.files[0];
    if (!archive || pending) return;
    if (!archive.name.toLowerCase().endsWith(".tar.gz")) {
      file.setCustomValidity(label("invalid_archive"));
      file.reportValidity();
      return;
    }
    if (archive.size > maxArchiveBytes) {
      file.setCustomValidity(label("too_large"));
      file.reportValidity();
      return;
    }
    form.reset();
    submit("/system/update/upload", archive, "application/gzip", "checking");
    byID("title").focus();
  });
  byID("replace").addEventListener("click", () => {
    choosing = true;
    setTab("archive");
    form.reset();
    render();
    file.focus();
  });
  install.addEventListener("click", () => {
    if (state.state !== "ready" || !state.id || pending) return;
    submit("/system/update/install", JSON.stringify({id: state.id}), "application/json", "installing");
    byID("title").focus();
  });
  document.addEventListener("visibilitychange", refresh);
  refresh();
})();

(function () {
  var dlg = document.getElementById("web-port-dialog");
  if (!dlg) return;
  var form = document.getElementById("web-port-form");
  var stepForm = document.getElementById("web-port-step-form");
  var stepWait = document.getElementById("web-port-step-wait");
  var stepReady = document.getElementById("web-port-step-ready");
  var stepRollback = document.getElementById("web-port-step-rollback");
  var input = document.getElementById("web-port-input");
  var preview = document.getElementById("web-port-preview");
  var errBox = document.getElementById("web-port-error");
  var submitBtn = document.getElementById("web-port-submit");
  var waitBadge = document.getElementById("web-port-wait-badge");
  var waitURL = document.getElementById("web-port-wait-url");
  var waitGo = document.getElementById("web-port-wait-go");
  var readyBadge = document.getElementById("web-port-ready-badge");
  var readyURL = document.getElementById("web-port-ready-url");
  var readyGo = document.getElementById("web-port-ready-go");
  var rollbackBadge = document.getElementById("web-port-rollback-badge");
  var rollbackTarget = document.getElementById("web-port-rollback-target");
  var rollbackRetry = document.getElementById("web-port-rollback-retry");
  if (!form || !input || !submitBtn) return;

  var currentPort = parseInt(form.getAttribute("data-current-port") || "0", 10);
  var host = window.location.hostname || form.getAttribute("data-host") || "";
  var reserved = { 8080: true, 445: true, 2022: true, 5432: true };
  var presets = dlg.querySelectorAll("[data-port-preset]");
  var countdownTimer = null;
  var probeStartTimer = null;
  var probeTimer = null;
  var probeAbort = null;

  function isValidPort(p) {
    if (!Number.isInteger(p) || reserved[p]) return false;
    return p === 443 || (p >= 1024 && p <= 65535);
  }

  function formatHostForURL(h) {
    if (!h) return "";
    if (h.indexOf(":") !== -1 && h.charAt(0) !== "[") {
      return "[" + h + "]";
    }
    return h;
  }

  function formatURL(p) {
    var h = formatHostForURL(host);
    return p === 443 ? "https://" + h : "https://" + h + ":" + p;
  }

  function showStep(name) {
    if (stepForm) stepForm.hidden = name !== "form";
    if (stepWait) stepWait.hidden = name !== "wait";
    if (stepReady) stepReady.hidden = name !== "ready";
    if (stepRollback) stepRollback.hidden = name !== "rollback";
  }

  function syncUI() {
    var val = parseInt(input.value, 10);
    var ok = isValidPort(val);
    if (preview) {
      preview.textContent = ok ? formatURL(val) : (form.getAttribute("data-msg-invalid") || "");
    }
    submitBtn.disabled = !ok || val === currentPort;
    presets.forEach(function (btn) {
      var kind = btn.getAttribute("data-port-preset");
      var active = (kind === "443" && val === 443) ||
        (kind === "8443" && val === 8443) ||
        (kind === "custom" && val !== 443 && val !== 8443);
      btn.classList.toggle("is-selected", active);
    });
  }

  function stopCountdown() {
    if (countdownTimer) {
      window.clearInterval(countdownTimer);
      countdownTimer = null;
    }
  }

  function stopProbe() {
    stopCountdown();
    if (probeStartTimer) {
      window.clearTimeout(probeStartTimer);
      probeStartTimer = null;
    }
    if (probeTimer) {
      window.clearInterval(probeTimer);
      probeTimer = null;
    }
    if (probeAbort) {
      try { probeAbort.abort(); } catch (e) {}
      probeAbort = null;
    }
  }

  function openDialog() {
    stopProbe();
    showStep("form");
    if (errBox) { errBox.hidden = true; errBox.textContent = ""; }
    input.value = String(currentPort);
    syncUI();
    dlg.showModal();
  }

  document.querySelectorAll("[data-web-port-open]").forEach(function (btn) {
    btn.addEventListener("click", openDialog);
  });

  dlg.querySelectorAll("[data-web-port-cancel]").forEach(function (btn) {
    btn.addEventListener("click", function () {
      stopProbe();
      dlg.close();
    });
  });

  dlg.addEventListener("close", stopProbe);
  window.addEventListener("pagehide", stopProbe);

  if (waitGo) {
    waitGo.addEventListener("click", function (e) {
      if (waitGo.getAttribute("aria-disabled") === "true") {
        e.preventDefault();
      }
    });
  }

  if (rollbackRetry) {
    rollbackRetry.addEventListener("click", function () {
      stopProbe();
      showStep("form");
      if (errBox) { errBox.hidden = true; errBox.textContent = ""; }
      syncUI();
      input.focus();
      input.select();
    });
  }

  presets.forEach(function (btn) {
    btn.addEventListener("click", function () {
      var kind = btn.getAttribute("data-port-preset");
      if (kind === "custom") {
        var cur = parseInt(input.value, 10);
        if (cur === 443 || cur === 8443) input.value = "9443";
        input.focus();
        input.select();
      } else {
        input.value = kind;
      }
      if (errBox) { errBox.hidden = true; errBox.textContent = ""; }
      syncUI();
    });
  });

  input.addEventListener("input", function () {
    if (errBox) { errBox.hidden = true; errBox.textContent = ""; }
    syncUI();
  });

  form.addEventListener("submit", function (e) {
    e.preventDefault();
    if (submitBtn.disabled) return;
    submitBtn.disabled = true;
    if (errBox) { errBox.hidden = true; errBox.textContent = ""; }

    var body = new URLSearchParams(new FormData(form));
    fetch(form.getAttribute("action") || "/system/web-port", {
      method: "POST",
      headers: { "Accept": "application/json", "Content-Type": "application/x-www-form-urlencoded" },
      body: body.toString(),
      credentials: "same-origin"
    }).then(function (resp) {
      return resp.json().catch(function () { return {}; }).then(function (data) {
        if (!resp.ok) {
          throw new Error(data.error || form.getAttribute("data-msg-network") || "HTTP " + resp.status);
        }
        return data;
      });
    }).then(function (data) {
      stopProbe();
      var oldPort = data.old_port || currentPort;
      var targetPort = data.port || parseInt(input.value, 10);
      var targetURL = host ? formatURL(targetPort) : (data.url || formatURL(targetPort));
      var targetSystemURL = targetURL + "/system";

      if (waitBadge) waitBadge.textContent = ":" + oldPort + " → :" + targetPort;
      if (waitURL) waitURL.textContent = targetURL;
      if (waitGo) {
        waitGo.setAttribute("href", targetSystemURL);
        waitGo.setAttribute("aria-disabled", "true");
        waitGo.classList.add("is-disabled");
      }
      if (readyBadge) readyBadge.textContent = ":" + targetPort;
      if (readyURL) readyURL.textContent = targetURL;
      if (readyGo) readyGo.setAttribute("href", targetSystemURL);
      if (rollbackBadge) rollbackBadge.textContent = ":" + oldPort;
      if (rollbackTarget) rollbackTarget.textContent = ":" + targetPort;

      showStep("wait");

      var labelReady = (waitGo && waitGo.getAttribute("data-label-ready")) || "";
      var secUnit = (waitGo && waitGo.getAttribute("data-sec-unit")) || "s";
      var remaining = 3;
      if (waitGo && labelReady) {
        waitGo.textContent = labelReady + " (" + remaining + " " + secUnit + ")";
      }
      countdownTimer = window.setInterval(function () {
        remaining--;
        if (remaining > 0) {
          if (waitGo && labelReady) {
            waitGo.textContent = labelReady + " (" + remaining + " " + secUnit + ")";
          }
          return;
        }
        stopCountdown();
        if (stepRollback && !stepRollback.hidden) return;
        showStep("ready");
      }, 1000);

      // Same-origin rollback detector: never makes cross-port fetch (which CSP
      // default-src 'self' and self-signed TLS reject). Instead polls the old
      // origin after restart to detect if omb-agent rolled back to oldPort.
      var startedAt = Date.now();
      var sawDown = false;
      var probeInFlight = false;

      function probeOldOrigin() {
        var elapsed = Date.now() - startedAt;
        if (elapsed >= 26000) {
          stopProbe();
          return;
        }
        if (probeInFlight) return;
        probeInFlight = true;

        var ctrl = typeof AbortController !== "undefined" ? new AbortController() : null;
        probeAbort = ctrl;
        var abortTimer = ctrl ? window.setTimeout(function () {
          try { ctrl.abort(); } catch (e) {}
        }, 1800) : null;

        fetch("/login", {
          method: "GET",
          cache: "no-store",
          credentials: "same-origin",
          signal: ctrl ? ctrl.signal : undefined
        }).then(function (resp) {
          if (abortTimer) window.clearTimeout(abortTimer);
          probeInFlight = false;
          if (probeAbort === ctrl) probeAbort = null;
          if (resp && resp.ok && (sawDown || (Date.now() - startedAt) >= 5000)) {
            stopProbe();
            showStep("rollback");
          }
        }).catch(function () {
          if (abortTimer) window.clearTimeout(abortTimer);
          probeInFlight = false;
          if (probeAbort === ctrl) probeAbort = null;
          sawDown = true;
        });
      }

      probeStartTimer = window.setTimeout(function () {
        probeOldOrigin();
        probeTimer = window.setInterval(probeOldOrigin, 1500);
      }, 2000);
    }).catch(function (err) {
      if (errBox) {
        errBox.textContent = err && err.message ? err.message : (form.getAttribute("data-msg-network") || "");
        errBox.hidden = false;
      }
      syncUI();
    });
  });
})();
