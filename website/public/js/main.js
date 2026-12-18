(function () {
  'use strict';
  var $ = function (s, r) { return (r || document).querySelector(s); };
  var $$ = function (s, r) { return Array.prototype.slice.call((r || document).querySelectorAll(s)); };
  var root = document.documentElement;

  /* ---------- theme toggle ---------- */
  var tbtn = $('.theme-toggle');
  var darkMq = matchMedia('(prefers-color-scheme: dark)');
  function isDark() {
    var t = root.getAttribute('data-theme');
    return t ? t === 'dark' : darkMq.matches;
  }
  function paintToggle() {
    var d = isDark();
    tbtn.setAttribute('aria-pressed', String(d));
    tbtn.setAttribute('aria-label', d ? 'Switch to light theme' : 'Switch to dark theme');
  }
  if (tbtn) {
    tbtn.addEventListener('click', function () {
      var next = isDark() ? 'light' : 'dark';
      root.setAttribute('data-theme', next);
      try { localStorage.setItem('sharko-theme', next); } catch (e) {}
      paintToggle();
    });
    if (darkMq.addEventListener) darkMq.addEventListener('change', paintToggle);
    paintToggle();
  }

  /* ---------- copy buttons ---------- */
  var status = $('#copy-status');
  function fallbackCopy(text) {
    var ta = document.createElement('textarea');
    ta.value = text; ta.setAttribute('readonly', ''); ta.className = 'sr-only';
    document.body.appendChild(ta); ta.select();
    var ok = false;
    try { ok = document.execCommand('copy'); } catch (e) {}
    document.body.removeChild(ta);
    return ok;
  }
  $$('.code').forEach(function (box) {
    var btn = $('.copy', box), pre = $('pre', box), label = $('.copy-text', btn), timer;
    btn.addEventListener('click', function () {
      var text = pre.textContent;
      var done = function (ok) {
        label.textContent = ok ? 'Copied' : 'Press Ctrl+C';
        btn.classList.toggle('done', ok);
        if (status) status.textContent = ok ? 'Copied to the clipboard.' : 'Could not copy. Select the text and copy it.';
        clearTimeout(timer);
        timer = setTimeout(function () {
          label.textContent = 'Copy'; btn.classList.remove('done');
          if (status) status.textContent = '';
        }, 2000);
      };
      if (navigator.clipboard && navigator.clipboard.writeText) {
        navigator.clipboard.writeText(text).then(function () { done(true); }, function () { done(fallbackCopy(text)); });
      } else { done(fallbackCopy(text)); }
    });
  });
  /* ---------- screenshots open in the page ---------- */
  var shotLinks = $$('.shot-link');
  if (shotLinks.length && window.HTMLDialogElement && typeof HTMLDialogElement.prototype.showModal === 'function') {
    var dlg = document.createElement('dialog');
    dlg.className = 'lightbox';
    var big = document.createElement('img');
    big.className = 'lightbox-img';
    var closeBtn = document.createElement('button');
    closeBtn.type = 'button';
    closeBtn.className = 'lightbox-close';
    closeBtn.setAttribute('aria-label', 'Close the picture');
    closeBtn.textContent = '\u00d7';
    dlg.appendChild(big);
    dlg.appendChild(closeBtn);
    document.body.appendChild(dlg);
    var opener = null;
    var closeLb = function () { if (dlg.open) dlg.close(); };
    dlg.addEventListener('close', function () {
      root.classList.remove('lightbox-open');
      big.removeAttribute('src');
      if (opener) { try { opener.focus({ preventScroll: true }); } catch (e) { opener.focus(); } }
      opener = null;
    });
    // a click on the dark area (the dialog itself), the picture or the Close button closes it
    dlg.addEventListener('click', closeLb);
    shotLinks.forEach(function (link) {
      link.setAttribute('aria-haspopup', 'dialog');
      link.addEventListener('click', function (e) {
        if (e.defaultPrevented || e.button || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
        var thumb = $('img', link), cap = $('figcaption', link.parentNode);
        e.preventDefault();
        opener = link;
        big.src = link.getAttribute('href');
        big.alt = thumb ? thumb.alt : '';
        dlg.setAttribute('aria-label', (cap ? cap.textContent.replace(/\s+/g, ' ').trim() : big.alt));
        root.classList.add('lightbox-open');
        dlg.showModal();
        closeBtn.focus();
      });
    });
  }
})();
