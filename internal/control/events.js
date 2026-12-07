// oh my boot_ — журнал сетевой загрузки (/events)
(() => {
  function setupModalBackdrop(dlg) {
    if (!dlg || dlg.dataset.backdropInitialized) return;
    dlg.dataset.backdropInitialized = "true";

    dlg.querySelectorAll('[data-close-dialog]').forEach((btn) => {
      btn.addEventListener('click', () => {
        if (typeof dlg.close === 'function') {
          dlg.close();
        } else {
          dlg.removeAttribute('open');
        }
      });
    });
  }

  function initJournal() {
    // 1. Управление модальными окнами настроек и подтверждения очистки
    const settingsDialog = document.getElementById('journal-settings-dialog');
    const confirmDialog = document.getElementById('journal-clear-confirm-dialog') || document.getElementById('journal-clear-dialog');

    if (settingsDialog && !settingsDialog.dataset.initialized) {
      settingsDialog.dataset.initialized = "true";
      setupModalBackdrop(settingsDialog);

      document.querySelectorAll('[data-journal-settings-open]').forEach((btn) => {
        btn.addEventListener('click', () => {
          if (typeof settingsDialog.showModal === 'function') {
            settingsDialog.showModal();
          } else {
            settingsDialog.setAttribute('open', '');
          }
        });
      });
    }

    if (confirmDialog && !confirmDialog.dataset.initialized) {
      confirmDialog.dataset.initialized = "true";
      setupModalBackdrop(confirmDialog);

      document.querySelectorAll('[data-journal-clear-open]').forEach((btn) => {
        btn.addEventListener('click', () => {
          if (typeof confirmDialog.showModal === 'function') {
            confirmDialog.showModal();
          } else {
            confirmDialog.setAttribute('open', '');
          }
        });
      });
    }

    // 2. Реактивная активация кнопки «Сохранить» при изменении схемы автоочистки
    const retentionSelect = document.getElementById('journal-days');
    const retentionForm = retentionSelect ? retentionSelect.closest('form') : null;
    const retentionBtn = retentionForm ? retentionForm.querySelector('button') : null;

    if (retentionSelect && retentionBtn && !retentionSelect.dataset.initialized) {
      retentionSelect.dataset.initialized = "true";
      const initialDays = retentionSelect.value;
      retentionBtn.disabled = true;
      retentionBtn.classList.remove('btn-primary');

      retentionSelect.addEventListener('change', () => {
        const isChanged = retentionSelect.value !== initialDays;
        retentionBtn.disabled = !isChanged;
        if (isChanged) {
          retentionBtn.classList.add('btn-primary');
        } else {
          retentionBtn.classList.remove('btn-primary');
        }
      });
    }
  }

  const flights = new Map();
  let systemSearchTimer = null;
  let systemSearchPending = null;
  let systemSearchSeq = 0;

  function setSystemSearchLoading(form, resultsArea, on) {
    if (form) form.classList.toggle('is-loading', on);
    if (resultsArea) resultsArea.classList.toggle('is-loading', on);
    const input = form ? form.querySelector('input[name="q"]') : null;
    if (input) input.setAttribute('aria-busy', on ? 'true' : 'false');
  }

  function runSystemEventsSearch(form, immediate) {
    if (!form) return;
    if (!window.fetch || !window.DOMParser || !window.AbortController) {
      if (immediate) form.submit();
      return;
    }
    const resultsArea = document.getElementById('system-events-results');
    if (!resultsArea) {
      if (immediate) form.submit();
      return;
    }
    const current = ++systemSearchSeq;
    clearTimeout(systemSearchTimer);
    if (systemSearchPending) systemSearchPending.abort();

    function exec() {
      const params = new URLSearchParams(new FormData(form));
      if (!params.get('q')) params.delete('q');
      const pageUrl = new URL(form.getAttribute('action') || '/events', window.location.href);
      pageUrl.search = params.toString();
      const fetchUrl = new URL('/events/content', window.location.href);
      fetchUrl.search = params.toString();

      systemSearchPending = new AbortController();
      setSystemSearchLoading(form, resultsArea, true);

      fetch(fetchUrl.toString(), {
        credentials: 'same-origin',
        signal: systemSearchPending.signal,
        headers: { Accept: 'text/html' }
      }).then((res) => {
        if (res.redirected) {
          location.href = res.url;
          return null;
        }
        if (!res.ok) throw new Error('search failed');
        return res.text();
      }).then((html) => {
        if (html === null || current !== systemSearchSeq) return;
        const doc = new DOMParser().parseFromString(html, 'text/html');
        const nextResults = doc.getElementById('system-events-results');
        if (!nextResults) throw new Error('invalid search response');
        const currentResults = document.getElementById('system-events-results');
        if (currentResults) {
          currentResults.replaceChildren(...Array.from(nextResults.childNodes));
        }
        const nextFilters = doc.querySelector('.system-events-toolbar nav.filters');
        const filtersNav = document.querySelector('.system-events-toolbar nav.filters');
        if (nextFilters && filtersNav) {
          filtersNav.replaceChildren(...Array.from(nextFilters.childNodes));
        }
        const nextResolveAll = doc.querySelector('[data-system-events-resolve-all-open]');
        const curResolveAll = document.querySelector('[data-system-events-resolve-all-open]');
        if (nextResolveAll && curResolveAll) {
          curResolveAll.textContent = nextResolveAll.textContent;
          curResolveAll.disabled = nextResolveAll.disabled;
        }
        const contentArea = document.getElementById('events-content');
        if (contentArea && contentArea.hasAttribute('data-events-url')) {
          contentArea.dataset.eventsUrl = fetchUrl.pathname + fetchUrl.search;
        }
        if (typeof window.initInfiniteScroll === 'function') window.initInfiniteScroll();
        if (window.history && window.history.replaceState) {
          window.history.replaceState(null, '', pageUrl.pathname + pageUrl.search);
        }
        setSystemSearchLoading(form, document.getElementById('system-events-results'), false);
      }).catch(() => {
        if (current === systemSearchSeq) {
          setSystemSearchLoading(form, document.getElementById('system-events-results'), false);
        }
      });
    }

    if (immediate) {
      exec();
    } else {
      systemSearchTimer = setTimeout(exec, 150);
    }
  }

  function syncSystemErrorIndicators(activeErrors) {
    const n = Number(activeErrors) || 0;
    const tabBadge = document.querySelector('.tabs a[href*="tab=system"] .tab-badge');
    if (tabBadge) {
      if (n > 0) {
        tabBadge.textContent = String(n);
      } else {
        tabBadge.remove();
      }
    }
    const navDot = document.querySelector('#topnav a[href="/events"] .nav-dot');
    if (navDot && n <= 0) {
      navDot.remove();
    }
  }

  function resolveSystemEvents(form) {
    if (!form) return;
    if (!window.fetch || !window.FormData) {
      form.submit();
      return;
    }
    const btn = form.querySelector('button[type="submit"], button:not([type])');
    if (btn) btn.disabled = true;
    const body = new URLSearchParams(new FormData(form));
    fetch(form.getAttribute('action') || '/events/system/resolve', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { Accept: 'application/json' },
      body
    }).then((res) => {
      if (res.redirected) {
        location.href = res.url;
        return null;
      }
      if (!res.ok) throw new Error('resolve failed');
      return res.json();
    }).then((data) => {
      if (!data) return;
      const dlg = form.closest('#system-events-resolve-all-dialog');
      if (dlg) {
        if (typeof dlg.close === 'function') dlg.close();
        else dlg.removeAttribute('open');
      }
      syncSystemErrorIndicators(data.active_errors);
      const filterForm = document.querySelector('.system-events-filter');
      if (filterForm) {
        runSystemEventsSearch(filterForm, true);
      } else {
        location.reload();
      }
    }).catch(() => {
      if (btn) btn.disabled = false;
    });
  }

  function loadBlock(area) {
    if (flights.has(area)) return;
    const controller = new AbortController();
    flights.set(area, controller);
    area.setAttribute('aria-busy', 'true');
    const timer = setTimeout(() => controller.abort(), 15000);
    fetch(area.dataset.eventsUrl, {
      credentials: 'same-origin',
      headers: { Accept: 'text/html' },
      signal: controller.signal
    }).then((res) => {
      if (!res.ok || res.redirected) throw new Error('request failed');
      return res.text();
    }).then((html) => {
      if (!area.isConnected || controller.signal.aborted) return;
      area.innerHTML = html;
      initJournal();
      if (typeof window.initInfiniteScroll === 'function') window.initInfiniteScroll();
    }).catch(() => {
      if (!area.isConnected) return;
      const labels = document.getElementById('events-content');
      const message = document.createElement('p');
      message.className = 'error';
      message.setAttribute('role', 'alert');
      message.textContent = labels.dataset.eventsError;
      const retry = document.createElement('button');
      retry.type = 'button';
      retry.className = 'btn';
      retry.dataset.eventsRetry = '';
      retry.textContent = labels.dataset.eventsRetryLabel;
      if (area.id === 'events-heading') {
        const oldError = area.querySelector('[data-events-load-error]');
        if (oldError) oldError.remove();
        const error = document.createElement('div');
        error.dataset.eventsLoadError = '';
        error.append(message, retry);
        area.append(error);
      } else {
        area.replaceChildren(message, retry);
      }
    }).finally(() => {
      clearTimeout(timer);
      flights.delete(area);
      area.setAttribute('aria-busy', 'false');
    });
  }

  function init() {
    initJournal();
    document.querySelectorAll('[data-events-url]').forEach(loadBlock);
    document.addEventListener('click', (event) => {
      const openResolveBtn = event.target.closest('[data-system-events-resolve-all-open]');
      if (openResolveBtn) {
        const dlg = document.getElementById('system-events-resolve-all-dialog');
        if (dlg) {
          if (typeof dlg.showModal === 'function') dlg.showModal();
          else dlg.setAttribute('open', '');
        }
        return;
      }
      const closeResolveBtn = event.target.closest('#system-events-resolve-all-dialog [data-close-dialog]');
      if (closeResolveBtn) {
        const dlg = document.getElementById('system-events-resolve-all-dialog');
        if (dlg) {
          if (typeof dlg.close === 'function') dlg.close();
          else dlg.removeAttribute('open');
        }
        return;
      }
      const openBtn = event.target.closest('[data-system-events-clear-open]');
      if (openBtn) {
        const dlg = document.getElementById('system-events-clear-dialog');
        if (dlg) {
          if (typeof dlg.showModal === 'function') dlg.showModal();
          else dlg.setAttribute('open', '');
        }
        return;
      }
      const closeBtn = event.target.closest('#system-events-clear-dialog [data-close-dialog]');
      if (closeBtn) {
        const dlg = document.getElementById('system-events-clear-dialog');
        if (dlg) {
          if (typeof dlg.close === 'function') dlg.close();
          else dlg.removeAttribute('open');
        }
        return;
      }

      const retry = event.target.closest('[data-events-retry]');
      if (!retry) return;
      const area = retry.closest('[data-events-url]');
      if (area) loadBlock(area);
      else location.reload();
    });
    let tabSearchTimer = null;
    let tabSearchPending = null;
    let tabSearchSeq = 0;

    function runEventsTabSearch(form, immediate) {
      const resultsId = form.getAttribute('data-results-id');
      const resultsArea = resultsId ? document.getElementById(resultsId) : null;
      if (!resultsArea) {
        if (immediate) form.submit();
        return;
      }
      const current = ++tabSearchSeq;
      clearTimeout(tabSearchTimer);
      if (tabSearchPending) tabSearchPending.abort();

      function exec() {
        const params = new URLSearchParams(new FormData(form));
        if (!params.get('q')) params.delete('q');
        const pageUrl = new URL(form.getAttribute('action') || '/events', window.location.href);
        pageUrl.search = params.toString();
        const fetchUrl = new URL('/events/content', window.location.href);
        fetchUrl.search = params.toString();

        tabSearchPending = new AbortController();
        setSystemSearchLoading(form, resultsArea, true);

        fetch(fetchUrl.toString(), {
          credentials: 'same-origin',
          signal: tabSearchPending.signal,
          headers: { Accept: 'text/html' }
        }).then((res) => {
          if (res.redirected) {
            location.href = res.url;
            return null;
          }
          if (!res.ok) throw new Error('search failed');
          return res.text();
        }).then((html) => {
          if (html === null || current !== tabSearchSeq) return;
          const doc = new DOMParser().parseFromString(html, 'text/html');
          const nextResults = doc.getElementById(resultsId);
          if (!nextResults) throw new Error('invalid search response');
          const currentResults = document.getElementById(resultsId);
          if (currentResults) {
            currentResults.replaceChildren(...Array.from(nextResults.childNodes));
          }
          const contentArea = document.getElementById('events-content');
          if (contentArea && contentArea.hasAttribute('data-events-url')) {
            contentArea.dataset.eventsUrl = fetchUrl.pathname + fetchUrl.search;
          }
          if (typeof window.initInfiniteScroll === 'function') window.initInfiniteScroll();
          if (window.history && window.history.replaceState) {
            window.history.replaceState(null, '', pageUrl.pathname + pageUrl.search);
          }
          setSystemSearchLoading(form, document.getElementById(resultsId), false);
        }).catch(() => {
          if (current === tabSearchSeq) {
            setSystemSearchLoading(form, document.getElementById(resultsId), false);
          }
        });
      }

      if (immediate) exec();
      else tabSearchTimer = setTimeout(exec, 150);
    }

    function runAuditSearch(form, immediate) {
      const resultsArea = document.getElementById('audit-table-area');
      if (!resultsArea) {
        if (immediate) form.submit();
        return;
      }
      const current = ++tabSearchSeq;
      clearTimeout(tabSearchTimer);
      if (tabSearchPending) tabSearchPending.abort();

      function exec() {
        const params = new URLSearchParams(new FormData(form));
        if (!params.get('q')) params.delete('q');
        const url = new URL(form.getAttribute('action') || '/audit', window.location.href);
        url.search = params.toString();

        tabSearchPending = new AbortController();
        setSystemSearchLoading(form, resultsArea, true);

        fetch(url.toString(), {
          credentials: 'same-origin',
          signal: tabSearchPending.signal,
          headers: { Accept: 'text/html' }
        }).then((res) => {
          if (res.redirected) {
            location.href = res.url;
            return null;
          }
          if (!res.ok) throw new Error('search failed');
          return res.text();
        }).then((html) => {
          if (html === null || current !== tabSearchSeq) return;
          const doc = new DOMParser().parseFromString(html, 'text/html');
          const nextArea = doc.getElementById('audit-table-area');
          if (nextArea) {
            resultsArea.replaceChildren(...Array.from(nextArea.childNodes));
          }
          if (window.history && window.history.replaceState) {
            window.history.replaceState(null, '', url.pathname + url.search);
          }
          setSystemSearchLoading(form, resultsArea, false);
        }).catch(() => {
          if (current === tabSearchSeq) {
            setSystemSearchLoading(form, resultsArea, false);
          }
        });
      }

      if (immediate) exec();
      else tabSearchTimer = setTimeout(exec, 150);
    }

    document.addEventListener('input', (event) => {
      const input = event.target.closest('.system-events-filter input[name="q"]');
      if (input && input.form) {
        runSystemEventsSearch(input.form, false);
        return;
      }
      const tabInput = event.target.closest('.events-tab-search input[name="q"]');
      if (tabInput && tabInput.form) {
        runEventsTabSearch(tabInput.form, false);
        return;
      }
      const auditInput = event.target.closest('[data-audit-search] input[name="q"]');
      if (auditInput && auditInput.form) {
        runAuditSearch(auditInput.form, false);
      }
    });
    document.addEventListener('submit', (event) => {
      const resolveForm = event.target.closest('[data-system-resolve-form]');
      if (resolveForm) {
        if (window.fetch && window.FormData) {
          event.preventDefault();
          resolveSystemEvents(resolveForm);
        }
        return;
      }
      const form = event.target.closest('.system-events-filter');
      if (form) {
        if (window.fetch && window.DOMParser && window.AbortController) {
          event.preventDefault();
          runSystemEventsSearch(form, true);
        }
        return;
      }
      const tabForm = event.target.closest('.events-tab-search');
      if (tabForm) {
        if (window.fetch && window.DOMParser && window.AbortController) {
          event.preventDefault();
          runEventsTabSearch(tabForm, true);
        }
        return;
      }
      const auditForm = event.target.closest('[data-audit-search]');
      if (auditForm) {
        if (window.fetch && window.DOMParser && window.AbortController) {
          event.preventDefault();
          runAuditSearch(auditForm, true);
        }
      }
    });
    document.addEventListener('change', (event) => {
      const sel = event.target.closest('.system-events-filter select');
      if (sel && sel.form) runSystemEventsSearch(sel.form, true);
    });
    window.addEventListener('pagehide', () => {
      clearTimeout(systemSearchTimer);
      clearTimeout(tabSearchTimer);
      if (systemSearchPending) systemSearchPending.abort();
      if (tabSearchPending) tabSearchPending.abort();
      flights.forEach((controller) => controller.abort());
    });
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();
