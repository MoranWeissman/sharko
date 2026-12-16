/* The "how it works" picture. Adds controls, a walk through four steps, and a panel for each part.
   The page reads fully without this file. No library. Nothing plays until a click. */
(function () {
  'use strict';
  var root = document.querySelector('[data-flow]');
  if (!root || !window.requestAnimationFrame) return;
  var $ = function (s, r) { return (r || root).querySelector(s); };
  var $$ = function (s, r) { return Array.prototype.slice.call((r || root).querySelectorAll(s)); };
  var NS = 'http://www.w3.org/2000/svg';
  var reduceMq = matchMedia('(prefers-reduced-motion: reduce)');
  var wideMq = matchMedia('(min-width: 1200px)');
  var reduce = function () { return reduceMq.matches; };

  var ADDONS = ['cert-manager', 'kyverno', 'metrics-server', 'external-dns'];
  var CLUSTERS = ['dev-us', 'staging-eu', 'prod-eu'];
  var S = { addon: 'cert-manager', picked: { 'dev-us': true }, step: 0, playing: false, run: 0 };
  var live = $('#flow-live');

  function el(tag, attrs, parent, text) {
    var e = document.createElementNS(NS, tag);
    for (var k in attrs) {
      if (k === 'vars') for (var v in attrs[k]) e.style.setProperty(v, attrs[k][v]); // style attributes are blocked by the CSP
      else e.setAttribute(k, attrs[k]);
    }
    if (text != null) e.textContent = text;
    if (parent) parent.appendChild(e);
    return e;
  }
  function h(tag, cls, parent, text) {
    var e = document.createElement(tag);
    if (cls) e.className = cls;
    if (text != null) e.textContent = text;
    if (parent) parent.appendChild(e);
    return e;
  }
  function list() { return CLUSTERS.filter(function (c) { return S.picked[c]; }); }
  function joinNames(a) { return a.length < 3 ? a.join(' and ') : a.slice(0, -1).join(', ') + ' and ' + a[a.length - 1]; }
  function sleep(ms, id) { return new Promise(function (r) { setTimeout(function () { r(id === S.run); }, ms); }); }
  function tween(ms, id, fn, ease) {
    ease = ease || function (t) { return t < 0.5 ? 2 * t * t : 1 - Math.pow(-2 * t + 2, 2) / 2; };
    return new Promise(function (res) {
      var t0 = performance.now();
      (function frame(now) {
        if (id !== S.run) return res(false);
        var t = Math.min(1, (now - t0) / ms);
        fn(ease(t), t);
        if (t < 1) requestAnimationFrame(frame); else res(true);
      })(t0);
    });
  }

  /* ---------- the two pictures (wide and narrow) ---------- */
  var scenes = $$('svg.flow-svg').map(function (svg) { return buildScene(svg); });
  function active() { return scenes[wideMq.matches ? 1 : 0]; }

  function buildScene(svg) {
    var geo = JSON.parse(svg.getAttribute('data-geo'));
    var sc = { svg: svg, geo: geo, wide: geo.wide, clusters: {}, parts: {} };
    CLUSTERS.forEach(function (name, i) {
      var a = $('a[data-cluster="' + name + '"]', svg);
      sc.clusters[name] = {
        a: a, box: $('.cbox', a), cs1: $('.cs1', a), cs2: $('.cs2', a), chk: $('.chk', a), stat: $('.cstat', a), none: $('.cnone', a),
        branch: $('[data-flow-branches] path[data-cluster="' + name + '"]', svg), g: geo.box[i]
      };
    });
    // the pieces the static picture does not have: a fresh status block and a pulse for each cluster
    $$('a[data-part]', svg).forEach(function (a) { sc.parts[a.getAttribute('data-part')] = a; });
    sc.shark = $('image.shark', svg);
    sc.prs = $('.prs', svg);
    sc.notes = $('.notes', svg);
    sc.n1 = $('.n1', svg); sc.n2 = $('.n2', svg);
    sc.you = $('.you', svg); sc.wyou = $('.wyou', svg);
    sc.lblCl = $('.lb-cl', svg);
    sc.pulses = geo.pulse.map(function (d) {
      var p = el('path', { 'class': 'pp', d: d, fill: 'none', stroke: 'none' }, svg);
      var c = el('circle', { 'class': 'pulse', r: sc.wide ? 9 : 7 }, svg);
      return { path: p, dot: c, len: p.getTotalLength ? p.getTotalLength() : 0 };
    });
    return sc;
  }

  function fit(t, max) { // squeeze a label that would stick out of its box
    t.removeAttribute('textLength'); t.removeAttribute('lengthAdjust');
    var w = t.getComputedTextLength ? t.getComputedTextLength() : 0;
    if (w > max) { t.setAttribute('textLength', max); t.setAttribute('lengthAdjust', 'spacingAndGlyphs'); }
  }
  function textW(t, str, fs) { var w = t.getComputedTextLength ? t.getComputedTextLength() : 0; return w > 0 ? w : str.length * fs * 0.56; }

  /* ---------- the pull request card(s) ---------- */
  var PRI = '<circle cx="3" cy="3" r="2.6"/><circle cx="3" cy="17" r="2.6"/><path d="M3,5.6 V14.4"/><circle cx="17" cy="17" r="2.6"/><path d="M17,14.4 V8 Q17,5 14,5 H9 M11.8,2.4 L9,5 L11.8,7.6"/>';
  function badge(parent, merged, x, y, fs, h) {
    var g = el('g', { 'class': 'badge ' + (merged ? 'merged' : 'open'), transform: 'translate(' + x + ' ' + y + ')' }, parent);
    var tw = fs * (merged ? 3.5 : 2.3), w = Math.round(tw + (merged ? h * 1.2 : h * 0.9) + 6);
    var r = el('rect', { width: w, height: h, rx: h / 2 }, g);
    if (merged) el('path', { 'class': 'bchk', d: 'M' + h * 0.4 + ',' + h * 0.5 + ' l' + h * 0.17 + ',' + h * 0.17 + ' l' + h * 0.3 + ',-' + h * 0.36 }, g);
    var t = el('text', { x: merged ? h * 1.0 : h * 0.5 + 2, y: h / 2 + fs * 0.34, 'text-anchor': 'start' }, g, merged ? 'Merged' : 'Open');
    var real = t.getComputedTextLength ? t.getComputedTextLength() : 0;
    if (real > 0) { w = Math.round(real + (merged ? h * 1.0 : h * 0.5 + 2) + h * 0.45); r.setAttribute('width', w); }
    g.setAttribute('data-w', w);
    return { g: g, w: w };
  }
  function mergedW(parent, fs, h) { // the width of the Merged badge, so the card does not change size at the merge
    var t = el('text', { 'class': 'badge-m', visibility: 'hidden' }, parent, 'Merged');
    t.style.fontSize = fs + 'px'; t.style.fontWeight = '700';
    var r = t.getComputedTextLength ? t.getComputedTextLength() : 0; parent.removeChild(t);
    return Math.round((r > 0 ? r : fs * 3.5) + h * 1.0 + h * 0.45);
  }
  function title(c) { return 'Enable ' + S.addon + ' on ' + c; }
  function paintCards(sc, opt) {
    opt = opt || {};
    var g = sc.prs, names = list(), merged = S.step >= 3, wide = sc.wide, geo = sc.geo;
    while (g.firstChild) g.removeChild(g.firstChild);
    sc.cardBox = null;
    if (!names.length) return;
    var multi = names.length > 1, fs = wide ? 17 : 14.5;
    var root_ = el('g', { 'class': 'prc-stack' }, g), W = 0, H = 0;
    function card(parent, c, y, h, withBadge) {
      var cg = el('g', { 'class': 'prc', transform: 'translate(0 ' + y + ')' }, parent);
      var bg = el('rect', { 'class': 'prbg', height: h, rx: 9 }, cg);
      var ic = el('g', { 'class': 'pri', transform: 'translate(' + (wide ? 12 : 11) + ' ' + ((h - 20) / 2 - (!wide && withBadge ? 11 : 0)) + ')' }, cg);
      ic.innerHTML = PRI;
      var ty = wide ? (h / 2 + fs * 0.35) : (withBadge ? 26 : h / 2 + fs * 0.35);
      var tx = wide ? 40 : 38;
      var t = el('text', { 'class': 'prt', x: tx, y: ty }, cg, title(c));
      var tw = textW(t, title(c), fs);
      return { g: cg, bg: bg, tw: tw, tx: tx, h: h };
    }
    if (!multi) {
      var c = card(root_, names[0], 0, wide ? 44 : 62, true);
      var bd;
      if (wide) {
        bd = badge(c.g, merged, Math.round(c.tx + c.tw + 14), 10, 16.5, 24);
        W = Math.round(c.tx + c.tw + 14 + Math.max(bd.w, mergedW(c.g, 16.5, 24)) + 14);
      } else {
        bd = badge(c.g, merged, c.tx, 34, 14.5, 22);
        W = 344;
      }
      c.bg.setAttribute('width', W); H = c.h;
      sc.badges = [bd];
    } else {
      var hf = wide ? 16.5 : 14.5, hh = wide ? 26 : 22, gap = wide ? 5 : 3, ch = wide ? 32 : 24;
      var head = el('text', { 'class': 'prh', x: 2, y: hh - 8 }, root_, 'One pull request per cluster');
      var hw = textW(head, 'One pull request per cluster', hf);
      var bd2 = badge(root_, merged, Math.round(hw + 14), wide ? -2 : -1, wide ? 16.5 : 14.5, wide ? 24 : 22);
      var mx = 0, cs = [];
      names.forEach(function (n, i) { var cc = card(root_, n, hh + i * (ch + gap), ch, false); cs.push(cc); mx = Math.max(mx, cc.tw); });
      W = wide ? Math.max(Math.round(40 + mx + 16), Math.round(hw + 14 + Math.max(bd2.w, mergedW(root_, 16.5, 24)))) : 344;
      cs.forEach(function (cc) { cc.bg.setAttribute('width', W); });
      H = hh + names.length * (ch + gap) - gap;
      sc.badges = [bd2];
    }
    sc.cardBox = { w: W, h: H, multi: multi };
    if (!wide) {
      // a small notch points up at the Git label, so the card reads as "in the repo"
      var top = el('path', { 'class': 'pnotch', d: 'M' + (geo.git[0] - 8 - 8) + ',' + (multi ? -2 : 0) + ' l8,-8 l8,8' }, root_);
      if (multi) top.setAttribute('transform', 'translate(0 0)');
      top.style.display = multi ? 'none' : '';
    }
    if (opt.pop) sc.badges.forEach(function (b) { b.g.classList.add('pop'); });
  }
  // put the card where it belongs for a step. Wide picture: it rides on the shark. Narrow picture: it hangs under the Git label.
  function placeCards(sc, cx, bottomY) {
    if (!sc.cardBox) return;
    var geo = sc.geo, W = sc.cardBox.w, H = sc.cardBox.h, x, y;
    if (sc.wide) {
      x = Math.max(6, Math.min(geo.vw - 6 - W, cx - W / 2));
      y = bottomY - H;
      if (y < 2) y = 2;
    } else { x = 8; y = sc.cardBox.multi ? 98 : 108; }
    sc.prs.setAttribute('transform', 'translate(' + x.toFixed(1) + ' ' + y.toFixed(1) + ')');
    // notes sit under the card on a phone, and in the empty corner on the wide picture
    if (!sc.wide) {
      var ny = y + H + (sc.cardBox.multi ? 18 : 20), nd = sc.cardBox.multi ? 17 : 19;
      sc.n1.setAttribute('y', ny); sc.n2.setAttribute('y', ny + nd);
    }
  }
  function sharkAt(sc, cx, by) {
    var geo = sc.geo;
    sc.shark.setAttribute('x', (cx - geo.sw / 2).toFixed(1));
    sc.shark.setAttribute('y', (by - geo.sh).toFixed(1));
  }
  function pos(sc, f) { // f = 0 at Sharko, 1 at Git; the shark lifts a little on the way
    var a = sc.geo.s0, b = sc.geo.s1;
    var cx = a[0] + (b[0] - a[0]) * f, by = a[1] + (b[1] - a[1]) * f - Math.sin(Math.PI * f) * (sc.wide ? 22 : 0);
    sharkAt(sc, cx, by);
    placeCards(sc, cx, by - sc.geo.sh - 6);
  }

  /* ---------- text that changes with the picks ---------- */
  var steps = $$('#flow-steps > li'), ready = $('[data-flow-ready]');
  var banner = $('#flow-banner'), bnN = $('.bn-n', banner), bnT = $('.bn-t', banner);
  function paintText() {
    var names = list();
    var files = names.map(function (c) { return 'cluster-addons/' + c + '.yaml'; });
    $$('[data-v]').forEach(function (e) {
      var k = e.getAttribute('data-v');
      if (e.namespaceURI === NS) return;
      if (k === 'addon') e.textContent = S.addon;
      else if (k === 'clusters') e.textContent = names.length ? joinNames(names) : 'the picked cluster';
      else if (k === 'gets') e.textContent = names.length > 1 ? 'get' : 'gets';
      else if (k === 'files') e.textContent = files[0] || 'cluster-addons/<cluster>.yaml';
    });
    // one cluster is one pull request; more clusters are one pull request each
    $$('[data-one]').forEach(function (e) { e.hidden = names.length > 1; });
    $$('[data-many]').forEach(function (e) { e.hidden = names.length < 2; });
    // the sentence about the other clusters is only true when some clusters are not picked
    $$('[data-rest]').forEach(function (e) { e.hidden = names.length === CLUSTERS.length; });
    scenes.forEach(function (sc) {
      CLUSTERS.forEach(function (c) {
        var o = sc.clusters[c], on = !!S.picked[c];
        o.box.setAttribute('class', 'cbox' + (on ? ' picked' : ''));
        o.cs1.textContent = S.addon;
      });
    });
  }
  function visText(e) { var o = ''; for (var c = e.firstChild; c; c = c.nextSibling) { if (c.nodeType === 3) o += c.textContent; else if (c.nodeType === 1 && !c.hidden) o += visText(c); } return o.replace(/\s+/g, ' ').trim(); }
  function stepText(n) {
    if (n === 0) return { n: '', t: list().length ? 'Press Play to start' : 'Pick at least one cluster first.', plain: list().length ? ready.textContent : 'Pick at least one cluster first.' };
    var li = steps[n - 1];
    return { n: 'Step ' + n + ' of 4', t: visText($('h3', li)), plain: 'Step ' + n + ' of 4. ' + li.innerText.replace(/\s+/g, ' ').trim() };
  }
  function caption() {
    var n = S.step, tx = stepText(n);
    live.textContent = tx.plain;
    bnN.textContent = tx.n; bnT.textContent = tx.t; banner.hidden = false;
    banner.classList.toggle('idle', n === 0);
    steps.forEach(function (li) { var on = +li.getAttribute('data-step') === n; li.classList.toggle('now', on); if (on) li.setAttribute('aria-current', 'step'); else li.removeAttribute('aria-current'); });
    var none = !list().length;
    back.disabled = n === 0;
    var ae = document.activeElement;
    next.disabled = n === 4 || none;
    // a button that turns off while it has focus drops focus to the page; keep it on Play / Replay
    if ((ae === next && next.disabled) || (ae === back && back.disabled)) playBtn.focus();
    playBtn.setAttribute('aria-disabled', none ? 'true' : 'false');
    paintPlay();
  }

  /* ---------- the end picture of a step ---------- */
  function paintStatus(sc, n) {
    CLUSTERS.forEach(function (c) {
      var o = sc.clusters[c], on = !!S.picked[c], end = n >= 4;
      o.stat.style.display = on ? 'inline' : 'none';
      o.cs2.textContent = end ? 'running' : 'picked';
      o.chk.style.display = end ? 'inline' : 'none';
      o.cs2.setAttribute('x', o.cs2.getAttribute('data-x') || o.cs2.getAttribute('x'));
      if (!o.cs2.getAttribute('data-x')) o.cs2.setAttribute('data-x', o.cs2.getAttribute('x'));
      if (!end) o.cs2.setAttribute('x', +o.cs1.getAttribute('x'));
      o.none.style.display = !on && end ? 'inline' : 'none';
      var gW = o.g.w - (sc.wide ? 28 : 14);
      if (on) fit(o.cs1, gW);
      o.branch.classList.toggle('on', end && on);
      // the name holds the words you can see in the box, in the same order
      o.a.removeAttribute('aria-label');
    });
  }
  function setStep(sc, n) {
    sc.svg.setAttribute('data-step', n);
    sc.you.classList.toggle('lit', n === 1 || n === 3);
    sc.wyou.classList.toggle('on', n >= 1);
    paintCards(sc);
    sc.prs.classList.toggle('show', n >= 2 && list().length > 0);
    sc.notes.classList.toggle('show', n >= 3 && list().length > 0);
    if (n >= 2) pos(sc, 1); else pos(sc, 0);
    paintStatus(sc, n);
    sc.pulses.forEach(function (p) { p.dot.classList.remove('go'); p.dot.style.opacity = ''; });
  }
  function render(n, quick) {
    S.step = n;
    paintText();
    var svgs = scenes.map(function (s) { return s.svg; });
    if (quick !== false) svgs.forEach(function (v) { v.classList.add('no-anim'); });
    scenes.forEach(function (sc) { setStep(sc, n); });
    caption();
    if (quick !== false) requestAnimationFrame(function () { requestAnimationFrame(function () { svgs.forEach(function (v) { v.classList.remove('no-anim'); }); }); });
  }

  /* ---------- the steps, moving ---------- */
  async function animateTo(n) {
    var id = ++S.run, sc = active();
    if (reduce() || n !== S.step + 1) { render(n); return true; }
    render(n - 1);
    S.step = n;
    caption();
    if (n === 1) {
      sc.wyou.classList.add('on'); sc.you.classList.add('lit');
      $$('.chip[aria-pressed="true"]').forEach(function (b) { b.classList.remove('bump'); void b.offsetWidth; b.classList.add('bump'); });
      if (!(await sleep(1100, id))) return false;
    } else if (n === 2) {
      paintCards(sc); sc.prs.classList.add('show'); pos(sc, 0);
      sc.wyou.classList.add('on');
      if (!(await sleep(450, id))) return false;
      if (!(await tween(1300, id, function (e) { pos(sc, e); }))) return false;
      pos(sc, 1);
      if (!(await sleep(500, id))) return false;
    } else if (n === 3) {
      paintCards(sc, { pop: true }); pos(sc, 1); sc.prs.classList.add('show');
      sc.you.classList.add('lit'); sc.notes.classList.add('show');
      if (!(await sleep(1100, id))) return false;
    } else {
      paintCards(sc); pos(sc, 1); sc.prs.classList.add('show'); sc.notes.classList.add('show');
      var picked = CLUSTERS.map(function (c, i) { return S.picked[c] ? i : -1; }).filter(function (i) { return i >= 0; });
      picked.forEach(function (i) { sc.pulses[i].dot.classList.add('go'); });
      if (!(await tween(1300, id, function (e) {
        picked.forEach(function (i) { var p = sc.pulses[i], pt = p.path.getPointAtLength(p.len * e); p.dot.setAttribute('cx', pt.x.toFixed(1)); p.dot.setAttribute('cy', pt.y.toFixed(1)); p.dot.style.opacity = e > 0.8 ? Math.max(0, (1 - e) / 0.2).toFixed(2) : ''; });
      }, function (t) { return t; }))) return false;
      sc.svg.setAttribute('data-step', 4);
      paintStatus(sc, 4);
      if (!(await sleep(1100, id))) return false;
    }
    render(n, false);
    return true;
  }
  function stopAll() { S.playing = false; S.run++; if (playBtn) paintPlay(); }
  function go(n, anim) {
    stopAll(); n = Math.max(0, Math.min(4, n));
    if (n > 0 && !list().length) { say('Pick at least one cluster first.'); render(0); return; }
    if (anim && n === S.step + 1) animateTo(n).then(paintPlay); else { render(n); paintPlay(); }
  }
  async function play() {
    if (!list().length) { say('Pick at least one cluster first.'); return; }
    if (S.playing) { S.playing = false; paintPlay(); return; }
    S.playing = true;
    if (S.step >= 4) render(0);
    paintPlay();
    while (S.playing && S.step < 4) {
      var ok = await animateTo(S.step + 1);
      if (!ok || !S.playing) break;
      if (S.step < 4 && !(await sleep(reduce() ? 2600 : 1200, S.run))) break;
    }
    S.playing = false; paintPlay();
  }

  // the sticky top bar must never cover the step line: if it would, scroll so the banner sits just under the bar
  function keepBannerClear() {
    var bar = document.querySelector('.site-head'), r = banner.getBoundingClientRect(), barH = bar ? bar.getBoundingClientRect().height : 0, min = barH + 18;
    if (r.top < min || r.top > window.innerHeight - 90) window.scrollTo({ top: Math.max(0, window.scrollY + r.top - min), behavior: reduce() ? 'auto' : 'smooth' });
  }

  /* ---------- controls ---------- */
  var controls = $('#flow-controls'), transport = $('#flow-transport');
  var playBtn, back, next;
  function paintPlay() {
    if (!list().length) { playBtn.textContent = 'Pick a cluster first'; return; }
    playBtn.textContent = S.playing ? 'Pause' : (S.step >= 4 ? 'Replay' : 'Play');
  }
  function buildControls() {
    var row = h('div', 'ctl-row', controls);
    var g1 = h('div', 'ctl-group', row), l1 = h('p', 'ctl-label', g1, 'Add-on'); l1.id = 'ctl-addon';
    var chips = h('div', 'chips', g1); chips.setAttribute('role', 'group'); chips.setAttribute('aria-labelledby', 'ctl-addon');
    ADDONS.forEach(function (a) {
      var b = h('button', 'chip', chips); b.type = 'button'; b.setAttribute('aria-pressed', String(a === S.addon));
      h('span', 'chip-dot', b); h('span', '', b, a);
      b.addEventListener('click', function () {
        stopAll(); S.addon = a;
        $$('.chip').forEach(function (x) { if (!x.classList.contains('cl')) x.setAttribute('aria-pressed', String(x === b)); });
        if (!reduce()) { b.classList.remove('bump'); void b.offsetWidth; b.classList.add('bump'); }
        render(0); say(a + ' picked.');
      });
    });
    var g2 = h('div', 'ctl-group', row), l2 = h('p', 'ctl-label', g2, 'Clusters'); l2.id = 'ctl-cl';
    var cl = h('div', 'chips', g2); cl.setAttribute('role', 'group'); cl.setAttribute('aria-labelledby', 'ctl-cl');
    CLUSTERS.forEach(function (c) {
      var b = h('button', 'chip cl', cl); b.type = 'button'; b.setAttribute('aria-pressed', String(!!S.picked[c]));
      h('span', 'chip-dot sq', b); h('span', 'mono', b, c);
      b.addEventListener('click', function () {
        stopAll(); S.picked[c] = !S.picked[c];
        b.setAttribute('aria-pressed', String(!!S.picked[c]));
        render(0); say(c + (S.picked[c] ? ' picked.' : ' not picked.') + (list().length ? '' : ' Pick at least one cluster first.'));
        if (openKey === 'cluster') showPanel('cluster', openFrom);
      });
    });
    // transport: Back, Play, Next on one row at every width
    back = h('button', 'btn btn-alt btn-sm', transport, 'Back'); back.type = 'button';
    playBtn = h('button', 'btn btn-main btn-sm t-play', transport); playBtn.type = 'button';
    next = h('button', 'btn btn-alt btn-sm', transport, 'Next'); next.type = 'button';
    playBtn.addEventListener('click', function () { keepBannerClear(); play(); });
    back.addEventListener('click', function () { keepBannerClear(); go(S.step - 1, false); });
    next.addEventListener('click', function () { keepBannerClear(); go(S.step + 1, true); });
    controls.hidden = false; transport.hidden = false;
    $$('.nojs-only').forEach(function (e) { e.hidden = true; });
    $$('.js-only').forEach(function (e) { e.hidden = false; });
  }
  var sayTimer;
  function say(msg) { // small messages for screen readers, kept apart from the step caption
    var s = $('#flow-say'); if (!s) { s = h('p', 'sr-only', root); s.id = 'flow-say'; s.setAttribute('aria-live', 'polite'); }
    s.textContent = msg; clearTimeout(sayTimer); sayTimer = setTimeout(function () { s.textContent = ''; }, 1500);
  }

  /* ---------- the panel for a part ---------- */
  var panel = $('#flow-parts'), openKey = null, openFrom = null, opener = null, status;
  var dts = $$('dt', panel), dds = $$('dd', panel);
  var hint = document.createElement('p'); // the line under the picture already says it
  var closeBtn = h('button', 'btn btn-alt btn-sm panel-close', panel, 'Close'); closeBtn.type = 'button';
  status = h('p', 'panel-status', panel);
  panel.insertBefore(status, panel.querySelector('dl'));
  panel.insertBefore(closeBtn, panel.firstChild);
  function showPanel(key, from) {
    openKey = key; openFrom = from;
    dts.forEach(function (d, i) { var on = d.getAttribute('data-part') === key; d.hidden = !on; dds[i].hidden = !on; });
    var names = list();
    if (key === 'cluster') {
      var c = from.getAttribute('data-cluster');
      status.textContent = c + (S.picked[c] ? ': gets ' + S.addon + '. ArgoCD installs it here after the merge.' : ': not picked, so it stays as it is.');
      status.hidden = false;
    } else status.hidden = true;
    panel.classList.toggle('is-cluster', key === 'cluster');
    panel.classList.add('open'); hint.hidden = true;
    $$('a[data-part]').forEach(function (a) { a.setAttribute('aria-expanded', String(a === from)); });
  }
  function openPanel(key, from) {
    opener = from; showPanel(key, from);
    panel.setAttribute('role', 'region'); panel.setAttribute('aria-label', 'About ' + (key === 'cluster' ? from.getAttribute('data-cluster') : $('dt[data-part="' + key + '"]', panel).textContent));
    panel.scrollIntoView({ block: 'nearest', behavior: reduce() ? 'auto' : 'smooth' });
    closeBtn.focus({ preventScroll: true });
  }
  function closePanel() {
    if (!panel.classList.contains('open')) return;
    panel.classList.remove('open'); hint.hidden = false; openKey = null;
    $$('a[data-part]').forEach(function (a) { a.setAttribute('aria-expanded', 'false'); });
    var back_ = opener && opener.isConnected && opener.getClientRects().length ? opener : null;
    if (!back_ && opener) { // the other picture is showing now: find the same part there
      var k = opener.getAttribute('data-part'), c = opener.getAttribute('data-cluster');
      back_ = $$('a[data-part="' + k + '"]').filter(function (a) { return a.getClientRects().length && (!c || a.getAttribute('data-cluster') === c); })[0];
    }
    opener = null;
    if (back_) { // on a narrow screen the note sat far below the picture: bring the part into view, then focus it
      back_.scrollIntoView({ block: 'center', behavior: 'auto' });
      back_.focus({ preventScroll: true });
    }
  }
  closeBtn.addEventListener('click', closePanel);
  scenes.forEach(function (sc) {
    $$('a[data-part]', sc.svg).forEach(function (a) {
      a.removeAttribute('href');
      a.setAttribute('role', 'button'); a.setAttribute('tabindex', '0'); a.setAttribute('aria-expanded', 'false'); a.setAttribute('aria-controls', 'flow-parts');
      var t = $('title', a); a.setAttribute('aria-label', t.textContent.replace(/\.\s*Read.*$/, '')); a.removeChild(t);
      a.addEventListener('click', function () {
        var key = a.getAttribute('data-part');
        if (panel.classList.contains('open') && opener === a) closePanel(); else openPanel(key, a);
      });
      a.addEventListener('keydown', function (e) { if (e.key === ' ' || e.key === 'Spacebar') { e.preventDefault(); a.dispatchEvent(new MouseEvent('click', { bubbles: true })); } else if (e.key === 'Enter') { e.preventDefault(); a.dispatchEvent(new MouseEvent('click', { bubbles: true })); } });
    });
  });
  document.addEventListener('keydown', function (e) { if (e.key === 'Escape' && panel.classList.contains('open')) { e.preventDefault(); closePanel(); } });
  // arrow keys walk the steps (not while a chip or the panel has focus)
  root.addEventListener('keydown', function (e) {
    if ((e.key !== 'ArrowRight' && e.key !== 'ArrowLeft') || e.altKey || e.ctrlKey || e.metaKey) return;
    var t = e.target;
    if (t.closest && (t.closest('.chips') || t.closest('.flow-parts'))) return;
    e.preventDefault();
    if (e.key === 'ArrowRight') go(S.step + 1, true); else go(S.step - 1, false);
  });

  document.documentElement.classList.add('flow-on');
  buildControls();
  hint.hidden = false; closeBtn.hidden = false;
  $$('dt, dd', panel).forEach(function (n) { n.hidden = true; });
  render(0);
  paintPlay();
  if (document.fonts && document.fonts.ready) document.fonts.ready.then(function () { render(S.step, false); });
  var resizeT;
  wideMq.addEventListener && wideMq.addEventListener('change', function () { render(S.step); });
  addEventListener('resize', function () { clearTimeout(resizeT); resizeT = setTimeout(function () { render(S.step); }, 150); });
  window.__flow = { go: go, state: S };
})();
