(function () {
  'use strict';
  var $ = function (s, r) { return (r || document).querySelector(s); };
  var $$ = function (s, r) { return Array.prototype.slice.call((r || document).querySelectorAll(s)); };
  var root = document.documentElement;
  var reduce = matchMedia('(prefers-reduced-motion: reduce)');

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

  /* ---------- the little fin on the header wave: you drive it by scrolling ---------- */
  var fin = $('.scroll-fin'), line = $('.head-line');
  function curveY(x) { // same curve as the wave, in its own 0-60 units
    var t = (x % 600) / 600, u = 1 - t;
    return 30 * u * u * u + 150 * u * u * t + 30 * u * t * t + 30 * t * t * t;
  }
  var ticking = false;
  function placeFin() {
    ticking = false;
    if (!fin || reduce.matches) return;
    var max = root.scrollHeight - innerHeight;
    var p = max > 0 ? Math.min(1, Math.max(0, scrollY / max)) : 0;
    var w = line.clientWidth, h = line.clientHeight, fw = 28;
    var x = 14 + p * (w - fw - 28);
    var dy = (curveY(p * 1200) - 30) * (h / 24);
    fin.style.transform = 'translate(' + x.toFixed(1) + 'px,' + dy.toFixed(1) + 'px)';
  }
  function queue() { if (!ticking) { ticking = true; requestAnimationFrame(placeFin); } }
  if (fin) {
    addEventListener('scroll', queue, { passive: true });
    addEventListener('resize', queue);
    placeFin();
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
})();
