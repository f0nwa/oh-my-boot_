(function () {
  "use strict";

  function bindDialog(triggerSel, dialogId) {
    var dlg = document.getElementById(dialogId);
    if (!dlg) return;
    document.querySelectorAll(triggerSel).forEach(function (btn) {
      btn.addEventListener("click", function () {
        if (typeof dlg.showModal === "function") dlg.showModal();
      });
    });
    dlg.querySelectorAll("[data-dialog-close]").forEach(function (btn) {
      btn.addEventListener("click", function () {
        dlg.close();
      });
    });
    dlg.addEventListener("click", function (ev) {
      if (ev.target === dlg) dlg.close();
    });
  }

  bindDialog("[data-sw-new]", "software-create-dialog");
  bindDialog("[data-sw-upload-open]", "software-upload-dialog");
  bindDialog("[data-sw-delete-open]", "software-delete-dialog");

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

  // Auto-generate slug from name in create dialog if slug wasn't manually edited.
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
        var s = nameInput.value
          .toLowerCase()
          .replace(/[^a-z0-9._-]+/g, "-")
          .replace(/^-+|-+$/g, "")
          .slice(0, 48);
        slugInput.value = s;
      });
    }
  }
})();
