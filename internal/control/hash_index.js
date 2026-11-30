(function () {
  var isEn = document.documentElement && document.documentElement.lang === 'en';

  function copyWithFallback(text, done) {
    if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
      navigator.clipboard.writeText(text).then(done, function () {
        fallbackCopy(text, done);
      });
      return;
    }
    fallbackCopy(text, done);
  }

  function fallbackCopy(text, done) {
    try {
      var tmp = document.createElement('textarea');
      tmp.value = text;
      tmp.setAttribute('readonly', '');
      tmp.style.position = 'fixed';
      tmp.style.left = '-9999px';
      document.body.appendChild(tmp);
      tmp.select();
      if (document.execCommand('copy') && done) done();
      document.body.removeChild(tmp);
    } catch (_) {
      // ignore
    }
  }

  document.addEventListener('click', function (event) {
    var btn = event.target.closest && event.target.closest('[data-sha-copy-btn]');
    if (!btn) return;
    var val = btn.getAttribute('data-sha-copy-btn');
    if (!val) return;
    var orig = btn.getAttribute('data-orig-label') || btn.textContent;
    btn.setAttribute('data-orig-label', orig);
    var copied = btn.getAttribute('data-copied') || (isEn ? 'Copied' : 'Скопировано');
    copyWithFallback(val, function () {
      btn.textContent = copied;
      clearTimeout(btn._copyTimer);
      btn._copyTimer = setTimeout(function () {
        btn.textContent = orig;
      }, 1400);
    });
  });
})();
