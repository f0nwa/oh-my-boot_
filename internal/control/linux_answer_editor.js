(function () {
  var form = document.querySelector('[data-linux-answer-form]');
  if (!form) return;
  var textarea = form.querySelector('#linux-answer-content');
  var titleInput = form.querySelector('#linux-answer-title');
  var cmHost = form.querySelector('#linux-answer-cm');
  var tplDataEl = form.querySelector('[data-linux-templates]');
  var templates = {};
  if (tplDataEl) {
    try { templates = JSON.parse(tplDataEl.getAttribute('data-linux-templates') || '{}') || {}; } catch (_) {}
  }

  var submitBtn = form.querySelector('button[type="submit"]');
  var isEdit = (form.getAttribute('action') || '') !== '/linux-answers';
  var descInput = form.querySelector('#linux-answer-desc');
  var noteInput = form.querySelector('#linux-answer-note');
  function snapLinuxForm() {
    return JSON.stringify({
      title: titleInput ? titleInput.value : '',
      desc: descInput ? descInput.value : '',
      content: textarea ? textarea.value : '',
      note: noteInput ? noteInput.value : ''
    });
  }
  var initialSnap = snapLinuxForm();
  function syncLinuxSave() {
    if (!submitBtn || !isEdit) return;
    var hasTitle = !titleInput || titleInput.value.trim() !== '';
    var hasContent = !textarea || textarea.value.trim() !== '';
    submitBtn.disabled = !hasTitle || !hasContent || snapLinuxForm() === initialSnap;
  }

  var cmView = null;
  function initCM() {
    if (!cmHost || !textarea || !window.OMBCodeMirror) return;
    try {
      cmView = window.OMBCodeMirror.mount(cmHost, {
        value: textarea.value || '',
        lang: 'shell',
        readOnly: textarea.readOnly,
        onChange: function (val) {
          textarea.value = val;
          syncLinuxSave();
        }
      });
      textarea.hidden = true;
    } catch (_) {
      cmView = null;
    }
  }
  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', initCM);
  } else {
    initCM();
  }
  if (isEdit) {
    syncLinuxSave();
    form.addEventListener('input', syncLinuxSave);
    form.addEventListener('change', syncLinuxSave);
  }

  form.querySelectorAll('[data-apply-linux-template]').forEach(function (btn) {
    btn.addEventListener('click', function () {
      var id = btn.getAttribute('data-apply-linux-template');
      var tpl = templates[id];
      if (!tpl) return;
      var content = tpl.content || '';
      textarea.value = content;
      if (cmView && typeof cmView.setValue === 'function') {
        cmView.setValue(content);
      }
      if (titleInput && !titleInput.value.trim()) {
        var lang = document.documentElement.lang || 'ru';
        titleInput.value = lang === 'en' ? (tpl.title_en || '') : (tpl.title_ru || '');
      }
    });
  });
})();
