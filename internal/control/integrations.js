(function () {
  "use strict";

  function snapshotForm(form) {
    var parts = [];
    var fields = form.querySelectorAll("input, select, textarea");
    for (var i = 0; i < fields.length; i++) {
      var el = fields[i];
      var name = el.getAttribute("name") || "";
      if (!name || name === "csrf" || name === "test_username" || name === "enable_now" || name === "admin_password" || name === "confirm_token") {
        continue;
      }
      if (el.type === "checkbox" || el.type === "radio") {
        parts.push(name + "=" + (el.checked ? "1" : "0"));
      } else {
        parts.push(name + "=" + (el.value || ""));
      }
    }
    return parts.join("\x00");
  }

  function wireDirtySubmitGate(form) {
    if (!form) return null;
    var saveBtns = form.querySelectorAll("[data-integration-save]");
    if (!saveBtns.length) return null;
    var initial = snapshotForm(form);

    function sync() {
      var dirty = snapshotForm(form) !== initial;
      var confirmOK = !window.OMBAdminConfirm || window.OMBAdminConfirm.isValid(form);
      for (var i = 0; i < saveBtns.length; i++) {
        saveBtns[i].disabled = !(dirty && confirmOK);
      }
    }

    form.addEventListener("input", sync);
    form.addEventListener("change", sync);
    form.addEventListener("submit", function (ev) {
      sync();
      if (saveBtns[0].disabled) {
        ev.preventDefault();
      }
    });

    sync();
    return {
      reset: function () {
        if (typeof form.reset === "function") {
          form.reset();
        }
        initial = snapshotForm(form);
        sync();
      }
    };
  }

  function wireDialog(openAttr, dialogId, gate) {
    var dialog = document.getElementById(dialogId);
    if (!dialog) return;
    document.querySelectorAll("[" + openAttr + "]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        if (gate) gate.reset();
        if (typeof dialog.showModal === "function") {
          dialog.showModal();
        } else {
          dialog.setAttribute("open", "");
        }
      });
    });
    dialog.querySelectorAll("[data-dialog-close]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        if (typeof dialog.close === "function") {
          dialog.close();
        } else {
          dialog.removeAttribute("open");
        }
      });
    });
  }

  function wireTestButton(btnId, formId, endpoint, outId) {
    var btn = document.getElementById(btnId);
    var form = document.getElementById(formId);
    var out = document.getElementById(outId);
    if (!btn || !form || !out) return;
    btn.addEventListener("click", function () {
      var fd = new FormData(form);
      var body = new URLSearchParams();
      fd.forEach(function (val, key) {
        if (key === "admin_password" || key === "confirm_token") return;
        body.append(key, String(val));
      });
      btn.disabled = true;
      out.hidden = false;
      out.className = "integration-test-result";
      out.textContent = btn.getAttribute("data-testing-label") || "Проверка…";
      fetch(endpoint, {
        method: "POST",
        headers: { "Content-Type": "application/x-www-form-urlencoded; charset=UTF-8" },
        body: body.toString(),
        credentials: "same-origin"
      })
        .then(function (resp) {
          return resp.json().catch(function () {
            return { ok: false, detail: "HTTP " + resp.status };
          });
        })
        .then(function (data) {
          out.className = data.ok
            ? "integration-test-result is-ok"
            : "integration-test-result is-error";
          out.textContent = data.detail || (data.ok ? "OK" : "Ошибка");
        })
        .catch(function (err) {
          out.className = "integration-test-result is-error";
          out.textContent = String(err);
        })
        .finally(function () {
          btn.disabled = false;
        });
    });
  }

  function wireToggleDialog() {
    var dialog = document.getElementById("integration-toggle-dialog");
    if (!dialog) return;
    var form = document.getElementById("integration-toggle-form");
    var titleEl = document.getElementById("integration-toggle-title");
    var descEl = document.getElementById("integration-toggle-desc");
    var zoneEl = document.getElementById("integration-toggle-zone");
    var enabledEl = document.getElementById("integration-toggle-enabled");
    var submitEl = document.getElementById("integration-toggle-submit");

    document.querySelectorAll("[data-integration-toggle-open]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        var action = btn.getAttribute("data-action") || "";
        var enabled = btn.getAttribute("data-enabled") || "0";
        var kind = btn.getAttribute("data-kind") || "danger";
        var token = btn.getAttribute("data-token") || "";
        if (form) form.setAttribute("action", action);
        if (enabledEl) enabledEl.value = enabled;
        if (titleEl) titleEl.textContent = btn.getAttribute("data-title") || "";
        if (descEl) descEl.textContent = btn.getAttribute("data-desc") || "";
        if (zoneEl) {
          zoneEl.className = kind === "warn" ? "admin-confirm-warn" : "sb-danger-zone";
        }
        if (submitEl) {
          submitEl.textContent = btn.getAttribute("data-btn") || "";
          submitEl.className = kind === "warn" ? "btn btn-primary" : "btn btn-danger";
        }
        if (window.OMBAdminConfirm && typeof window.OMBAdminConfirm.setExpected === "function") {
          window.OMBAdminConfirm.setExpected(dialog, token);
        }
        if (typeof dialog.showModal === "function") {
          dialog.showModal();
        } else {
          dialog.setAttribute("open", "");
        }
      });
    });
    dialog.querySelectorAll("[data-dialog-close]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        if (typeof dialog.close === "function") {
          dialog.close();
        } else {
          dialog.removeAttribute("open");
        }
      });
    });
  }

  function wireMailDialog() {
    var dialog = document.getElementById("mail-config-dialog");
    var form = document.getElementById("mail-config-form");
    if (!dialog || !form) return;

    var modeInput = document.getElementById("mail-mode-input");
    var boxEWS = document.getElementById("mail-box-ews");
    var boxSMTP = document.getElementById("mail-box-smtp");
    var logBody = document.getElementById("mail-deliveries-body");
    var saveBtns = form.querySelectorAll("[data-mail-save]");
    var testBtn = document.getElementById("mail-test-btn");

    function valOf(name) {
      var el = form.elements[name];
      return el ? String(el.value || "").trim() : "";
    }

    function isMailMinValid() {
      var mode = (modeInput && modeInput.value) || "ews";
      var needEWS = (mode === "ews" || mode === "ews_smtp");
      var needSMTP = (mode === "smtp" || mode === "ews_smtp");
      if (needEWS) {
        var ewsURL = valOf("ews_url");
        var ewsUser = valOf("ews_username");
        if (!/^https:\/\/[^/\s]+/i.test(ewsURL) || !ewsUser) {
          return false;
        }
      }
      if (needSMTP) {
        var host = valOf("smtp_host");
        var port = parseInt(valOf("smtp_port"), 10);
        var from = valOf("smtp_from");
        if (!host || isNaN(port) || port < 1 || port > 65535 || from.indexOf("@") <= 0) {
          return false;
        }
      }
      return true;
    }

    function syncMailButtons() {
      var ok = isMailMinValid();
      for (var i = 0; i < saveBtns.length; i++) {
        saveBtns[i].disabled = !ok;
      }
      if (testBtn) {
        var rcpt = valOf("test_recipient") || valOf("default_recipients");
        testBtn.disabled = !(ok && rcpt.indexOf("@") > 0);
      }
      var weekdayWrap = document.getElementById("mail-digest-weekday-wrap");
      if (weekdayWrap) {
        weekdayWrap.hidden = valOf("digest_schedule") !== "weekly";
      }
    }

    function syncMode(mode) {
      if (modeInput) modeInput.value = mode;
      dialog.querySelectorAll("[data-mail-mode]").forEach(function (b) {
        b.classList.toggle("is-active", b.getAttribute("data-mail-mode") === mode);
      });
      if (boxEWS) boxEWS.hidden = (mode === "smtp");
      if (boxSMTP) boxSMTP.hidden = (mode === "ews");
      syncMailButtons();
    }

    form.addEventListener("input", syncMailButtons);
    form.addEventListener("change", syncMailButtons);
    form.addEventListener("submit", function (ev) {
      syncMailButtons();
      if (!isMailMinValid()) {
        ev.preventDefault();
      }
    });

    function kindLabel(kind) {
      var map = {
        test: dialog.getAttribute("data-i18n-kind-test") || "Тест",
        report: dialog.getAttribute("data-i18n-kind-report") || "OMBReport",
        incident: dialog.getAttribute("data-i18n-kind-incident") || "Инцидент",
        digest: dialog.getAttribute("data-i18n-kind-digest") || "Дайджест",
        manual_report: dialog.getAttribute("data-i18n-kind-manual") || "Ручная отправка"
      };
      return map[kind] || kind;
    }

    function loadDeliveries() {
      if (!logBody) return;
      logBody.innerHTML = "";
      var trLoad = document.createElement("tr");
      var tdLoad = document.createElement("td");
      tdLoad.colSpan = 5;
      tdLoad.className = "muted";
      tdLoad.textContent = dialog.getAttribute("data-i18n-loading") || "Загрузка…";
      trLoad.appendChild(tdLoad);
      logBody.appendChild(trLoad);

      fetch("/integrations/mail/deliveries", { credentials: "same-origin" })
        .then(function (r) { return r.json(); })
        .then(function (data) {
          logBody.innerHTML = "";
          var items = (data && data.items) || [];
          if (!items.length) {
            var tr0 = document.createElement("tr");
            var td0 = document.createElement("td");
            td0.colSpan = 5;
            td0.className = "muted";
            td0.textContent = dialog.getAttribute("data-i18n-empty") || "Отправок пока не было.";
            tr0.appendChild(td0);
            logBody.appendChild(tr0);
            return;
          }
          items.forEach(function (it) {
            var tr = document.createElement("tr");
            var tdTime = document.createElement("td");
            tdTime.className = "mono";
            var dt = it.sent_at ? new Date(it.sent_at) : null;
            tdTime.textContent = dt && !isNaN(dt.getTime()) ? dt.toLocaleString() : "";

            var tdKind = document.createElement("td");
            tdKind.textContent = kindLabel(it.kind);
            if (it.subject) tdKind.title = it.subject;

            var tdTr = document.createElement("td");
            var chip = document.createElement("span");
            chip.className = "chip";
            chip.textContent = (it.transport || "—").toUpperCase();
            tdTr.appendChild(chip);
            if (it.fallback_used) {
              var fb = document.createElement("span");
              fb.className = "chip chip-accent";
              fb.textContent = dialog.getAttribute("data-i18n-fallback") || "резерв";
              tdTr.appendChild(document.createTextNode(" "));
              tdTr.appendChild(fb);
            }

            var tdRcpt = document.createElement("td");
            tdRcpt.className = "mono";
            tdRcpt.textContent = it.recipients || "—";

            var tdSt = document.createElement("td");
            var dot = document.createElement("span");
            dot.className = it.status === "ok" ? "dot dot-ok" : "dot dot-error";
            tdSt.appendChild(dot);
            tdSt.appendChild(document.createTextNode(" " + (it.status === "ok"
              ? (dialog.getAttribute("data-i18n-sent") || "Отправлено")
              : (it.error_detail || dialog.getAttribute("data-i18n-error") || "Ошибка"))));
            if (it.error_detail) tdSt.title = it.error_detail;

            tr.appendChild(tdTime);
            tr.appendChild(tdKind);
            tr.appendChild(tdTr);
            tr.appendChild(tdRcpt);
            tr.appendChild(tdSt);
            logBody.appendChild(tr);
          });
        })
        .catch(function () {});
    }

    function setTab(name) {
      dialog.querySelectorAll("[data-mail-dtab]").forEach(function (b) {
        var active = b.getAttribute("data-mail-dtab") === name;
        b.classList.toggle("is-active", active);
        b.setAttribute("aria-selected", active ? "true" : "false");
      });
      dialog.querySelectorAll("[data-mail-dpanel]").forEach(function (p) {
        p.hidden = p.getAttribute("data-mail-dpanel") !== name;
      });
      if (name === "log") {
        loadDeliveries();
      }
    }

    dialog.querySelectorAll("[data-mail-dtab]").forEach(function (b) {
      b.addEventListener("click", function () {
        setTab(b.getAttribute("data-mail-dtab") || "transport");
      });
    });
    dialog.querySelectorAll("[data-mail-mode]").forEach(function (b) {
      b.addEventListener("click", function () {
        syncMode(b.getAttribute("data-mail-mode") || "ews");
      });
    });
    document.querySelectorAll("[data-mail-config-open]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        var tab = btn.getAttribute("data-mail-tab") || "transport";
        syncMode((modeInput && modeInput.value) || "ews");
        setTab(tab);
        if (typeof dialog.showModal === "function") {
          dialog.showModal();
        } else {
          dialog.setAttribute("open", "");
        }
      });
    });
    dialog.querySelectorAll("[data-dialog-close]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        if (typeof dialog.close === "function") {
          dialog.close();
        } else {
          dialog.removeAttribute("open");
        }
      });
    });
  }

  function wireDeviceAPIDialog() {
    var dialog = document.getElementById("device-api-config-dialog");
    var form = document.getElementById("device-api-config-form");
    var cardSyncBtn = document.getElementById("device-api-card-sync-btn");
    var cardSyncOut = document.getElementById("device-api-card-sync-result");

    function runSyncAll(btn, outEl, onDone) {
      if (!btn || btn.disabled) return;
      var csrf = btn.getAttribute("data-csrf") || (form && form.elements.csrf ? form.elements.csrf.value : "");
      var origLabel = btn.textContent;
      var syncingLabel = btn.getAttribute("data-syncing-label") || (dialog && dialog.getAttribute("data-i18n-syncing")) || "Syncing…";
      var queuedLabel = btn.getAttribute("data-i18n-queued") || (dialog && dialog.getAttribute("data-i18n-queued")) || "Queued";
      var skippedLabel = btn.getAttribute("data-i18n-skipped") || (dialog && dialog.getAttribute("data-i18n-skipped")) || "skipped";
      var errLabel = btn.getAttribute("data-i18n-error") || (dialog && dialog.getAttribute("data-i18n-error")) || "Error";

      btn.disabled = true;
      btn.textContent = syncingLabel;
      if (outEl) {
        outEl.hidden = false;
        outEl.className = "integration-test-result";
        outEl.textContent = syncingLabel;
      }

      fetch("/integrations/device-api/sync-all", {
        method: "POST",
        headers: { "X-CSRF-Token": csrf },
        credentials: "same-origin"
      })
        .then(function (resp) {
          return resp.json().catch(function () {
            return { ok: false, error: "HTTP " + resp.status };
          });
        })
        .then(function (data) {
          if (outEl) {
            if (data && data.ok) {
              outEl.className = "integration-test-result is-ok";
              outEl.textContent = queuedLabel + ": " + String(data.queued || 0) + " · " + skippedLabel + ": " + String(data.skipped || 0);
            } else {
              outEl.className = "integration-test-result is-error";
              outEl.textContent = (data && (data.error || data.detail)) || errLabel;
            }
          }
          if (typeof onDone === "function") onDone(data);
        })
        .catch(function (err) {
          if (outEl) {
            outEl.className = "integration-test-result is-error";
            outEl.textContent = String(err);
          }
        })
        .finally(function () {
          btn.disabled = false;
          btn.textContent = origLabel;
        });
    }

    if (cardSyncBtn) {
      cardSyncBtn.addEventListener("click", function () {
        runSyncAll(cardSyncBtn, cardSyncOut);
      });
    }

    if (!dialog || !form) return;

    var authModeInput = document.getElementById("device-api-auth-mode-input");
    var authHeaderWrap = document.getElementById("device-api-auth-header-wrap");
    var authTokenWrap = document.getElementById("device-api-auth-token-wrap");
    var chkReport = document.getElementById("device-api-chk-report");
    var chkSched = document.getElementById("device-api-chk-sched");
    var trigReportCard = document.getElementById("device-api-trig-report");
    var trigSchedCard = document.getElementById("device-api-trig-sched");
    var schedSub = document.getElementById("device-api-sched-sub");
    var trigCount = document.getElementById("device-api-trig-count");
    var adminConfirmBox = document.getElementById("device-api-admin-confirm");
    var logBody = document.getElementById("device-api-deliveries-body");
    var logSyncBtn = document.getElementById("device-api-log-sync-btn");
    var logSyncOut = document.getElementById("device-api-log-sync-result");
    var saveBtns = form.querySelectorAll("[data-device-api-save]");
    var testBtn = document.getElementById("device-api-test-btn");
    var initial = snapshotForm(form);
    var configured = form.getAttribute("data-configured") === "true";

    function valOf(name) {
      var el = form.elements[name];
      return el ? String(el.value || "").trim() : "";
    }

    function isFieldsValid() {
      var endpoint = valOf("endpoint_url");
      var sourceID = valOf("source_id");
      if (!/^https?:\/\/[^/\s]+/i.test(endpoint) || !sourceID) {
        return false;
      }
      var mode = (authModeInput && authModeInput.value) || "bearer";
      if (mode === "header" && !valOf("auth_header_name")) {
        return false;
      }
      return true;
    }

    function syncTriggersUI() {
      var repOn = Boolean(chkReport && chkReport.checked);
      var schOn = Boolean(chkSched && chkSched.checked);
      if (trigReportCard) trigReportCard.classList.toggle("is-on", repOn);
      if (trigSchedCard) trigSchedCard.classList.toggle("is-on", schOn);
      if (schedSub) schedSub.hidden = !schOn;
      if (trigCount) trigCount.textContent = String((repOn ? 1 : 0) + (schOn ? 1 : 0));
    }

    function syncButtons() {
      syncTriggersUI();
      var fieldsOK = isFieldsValid();
      var dirty = snapshotForm(form) !== initial;
      var confirmOK = !window.OMBAdminConfirm || window.OMBAdminConfirm.isValid(form);
      var canSave = fieldsOK && confirmOK && (!configured || dirty);
      for (var i = 0; i < saveBtns.length; i++) {
        saveBtns[i].disabled = !canSave;
      }
      if (testBtn) {
        testBtn.disabled = !fieldsOK;
      }
    }

    function syncAuthMode(mode) {
      var m = mode || "bearer";
      if (authModeInput) authModeInput.value = m;
      dialog.querySelectorAll("[data-device-api-auth]").forEach(function (b) {
        b.classList.toggle("is-active", b.getAttribute("data-device-api-auth") === m);
      });
      if (authHeaderWrap) authHeaderWrap.hidden = (m !== "header");
      if (authTokenWrap) authTokenWrap.hidden = (m === "none");
      syncButtons();
    }

    function eventLabel(evType) {
      var map = {
        install_report: dialog.getAttribute("data-i18n-ev-report") || "OMBReport",
        scheduled_sync: dialog.getAttribute("data-i18n-ev-sched") || "Scheduled",
        manual_sync: dialog.getAttribute("data-i18n-ev-manual") || "Manual",
        test: dialog.getAttribute("data-i18n-ev-test") || "Test"
      };
      return map[evType] || evType || "—";
    }

    function loadDeliveries() {
      if (!logBody) return;
      logBody.innerHTML = "";
      var trLoad = document.createElement("tr");
      var tdLoad = document.createElement("td");
      tdLoad.colSpan = 6;
      tdLoad.className = "muted";
      tdLoad.textContent = dialog.getAttribute("data-i18n-loading") || "Loading…";
      trLoad.appendChild(tdLoad);
      logBody.appendChild(trLoad);

      fetch("/integrations/device-api/deliveries", { credentials: "same-origin" })
        .then(function (r) { return r.json(); })
        .then(function (data) {
          logBody.innerHTML = "";
          var items = (data && data.items) || [];
          if (!items.length) {
            var tr0 = document.createElement("tr");
            var td0 = document.createElement("td");
            td0.colSpan = 6;
            td0.className = "muted";
            td0.textContent = dialog.getAttribute("data-i18n-empty") || "No deliveries yet.";
            tr0.appendChild(td0);
            logBody.appendChild(tr0);
            return;
          }
          items.forEach(function (it) {
            var tr = document.createElement("tr");

            var tdTime = document.createElement("td");
            tdTime.className = "mono";
            var ts = it.delivered_at || it.updated_at || it.created_at;
            var dt = ts ? new Date(ts) : null;
            tdTime.textContent = dt && !isNaN(dt.getTime()) ? dt.toLocaleString() : "";

            var tdMachine = document.createElement("td");
            tdMachine.textContent = it.machine_label || (it.machine_id ? "#" + it.machine_id : "—");

            var tdEvent = document.createElement("td");
            var evChip = document.createElement("span");
            evChip.className = "chip";
            evChip.textContent = eventLabel(it.event_type);
            tdEvent.appendChild(evChip);

            var tdStatus = document.createElement("td");
            var stChip = document.createElement("span");
            var dot = document.createElement("span");
            var statusText = "";
            if (it.status === "delivered") {
              stChip.className = "chip chip-ok";
              dot.className = "dot dot-ok";
              statusText = dialog.getAttribute("data-i18n-delivered") || "Delivered";
            } else if (it.status === "pending") {
              stChip.className = "chip chip-accent";
              dot.className = "dot dot-accent";
              statusText = (dialog.getAttribute("data-i18n-pending") || "Pending") + (it.attempts ? " (" + it.attempts + "/5)" : "");
            } else {
              stChip.className = "chip chip-bad";
              dot.className = "dot dot-error";
              statusText = dialog.getAttribute("data-i18n-failed") || "Failed";
            }
            stChip.appendChild(dot);
            stChip.appendChild(document.createTextNode(" " + statusText));
            tdStatus.appendChild(stChip);

            var tdDetail = document.createElement("td");
            if (it.status === "delivered" && it.http_status) {
              tdDetail.className = "mono";
              tdDetail.textContent = "HTTP " + it.http_status;
            } else if (it.last_error) {
              tdDetail.className = "muted";
              tdDetail.textContent = it.last_error;
              tdDetail.title = it.last_error;
            } else if (it.http_status) {
              tdDetail.className = "mono";
              tdDetail.textContent = "HTTP " + it.http_status;
            } else {
              tdDetail.className = "muted";
              tdDetail.textContent = "—";
            }

            var tdAct = document.createElement("td");
            if (it.status === "failed" && it.id) {
              var retryBtn = document.createElement("button");
              retryBtn.type = "button";
              retryBtn.className = "btn btn-sm";
              retryBtn.textContent = dialog.getAttribute("data-i18n-retry") || "Retry";
              retryBtn.addEventListener("click", function () {
                retryBtn.disabled = true;
                retryBtn.textContent = dialog.getAttribute("data-i18n-retrying") || "Retrying…";
                var csrf = form.elements.csrf ? form.elements.csrf.value : "";
                fetch("/integrations/device-api/outbox/" + encodeURIComponent(String(it.id)) + "/retry", {
                  method: "POST",
                  headers: { "X-CSRF-Token": csrf },
                  credentials: "same-origin"
                })
                  .then(function () { loadDeliveries(); })
                  .catch(function () { retryBtn.disabled = false; });
              });
              tdAct.appendChild(retryBtn);
            }

            tr.appendChild(tdTime);
            tr.appendChild(tdMachine);
            tr.appendChild(tdEvent);
            tr.appendChild(tdStatus);
            tr.appendChild(tdDetail);
            tr.appendChild(tdAct);
            logBody.appendChild(tr);
          });
        })
        .catch(function () {});
    }

    function setTab(name) {
      dialog.querySelectorAll("[data-device-api-dtab]").forEach(function (b) {
        var active = b.getAttribute("data-device-api-dtab") === name;
        b.classList.toggle("is-active", active);
        b.setAttribute("aria-selected", active ? "true" : "false");
      });
      dialog.querySelectorAll("[data-device-api-dpanel]").forEach(function (p) {
        p.hidden = p.getAttribute("data-device-api-dpanel") !== name;
      });
      if (adminConfirmBox) {
        adminConfirmBox.hidden = (name === "log");
      }
      if (name === "log") {
        loadDeliveries();
      }
    }

    form.addEventListener("input", syncButtons);
    form.addEventListener("change", syncButtons);
    form.addEventListener("submit", function (ev) {
      syncButtons();
      if (saveBtns.length && saveBtns[0].disabled) {
        ev.preventDefault();
      }
    });

    dialog.querySelectorAll("[data-device-api-dtab]").forEach(function (b) {
      b.addEventListener("click", function () {
        setTab(b.getAttribute("data-device-api-dtab") || "conn");
      });
    });

    dialog.querySelectorAll("[data-device-api-auth]").forEach(function (b) {
      b.addEventListener("click", function () {
        syncAuthMode(b.getAttribute("data-device-api-auth") || "bearer");
      });
    });

    if (logSyncBtn) {
      logSyncBtn.addEventListener("click", function () {
        runSyncAll(logSyncBtn, logSyncOut, function () {
          loadDeliveries();
        });
      });
    }

    document.querySelectorAll("[data-device-api-config-open]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        if (typeof form.reset === "function") {
          form.reset();
        }
        initial = snapshotForm(form);
        syncAuthMode((authModeInput && authModeInput.value) || "bearer");
        setTab(btn.getAttribute("data-device-api-tab") || "conn");
        if (typeof dialog.showModal === "function") {
          dialog.showModal();
        } else {
          dialog.setAttribute("open", "");
        }
      });
    });

    dialog.querySelectorAll("[data-dialog-close]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        if (typeof dialog.close === "function") {
          dialog.close();
        } else {
          dialog.removeAttribute("open");
        }
      });
    });

    syncAuthMode((authModeInput && authModeInput.value) || "bearer");
  }

  var ldapGate = wireDirtySubmitGate(document.getElementById("ldap-config-form"));
  var kcGate = wireDirtySubmitGate(document.getElementById("keycloak-config-form"));
  wireDialog("data-ldap-config-open", "ldap-config-dialog", ldapGate);
  wireDialog("data-keycloak-config-open", "keycloak-config-dialog", kcGate);
  wireMailDialog();
  wireDeviceAPIDialog();
  wireToggleDialog();
  wireTestButton("ldap-test-btn", "ldap-config-form", "/integrations/ldap/test", "ldap-test-result");
  wireTestButton("keycloak-test-btn", "keycloak-config-form", "/integrations/keycloak/test", "keycloak-test-result");
  wireTestButton("mail-test-btn", "mail-config-form", "/integrations/mail/test", "mail-test-result");
  wireTestButton("device-api-test-btn", "device-api-config-form", "/integrations/device-api/test", "device-api-test-result");
})();
