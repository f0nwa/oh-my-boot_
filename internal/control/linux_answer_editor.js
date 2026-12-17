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
