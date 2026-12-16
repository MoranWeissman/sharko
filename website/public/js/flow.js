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
  var wideMq = matchMedia('(min-width: 1000px)');
  var reduce = function () { return reduceMq.matches; };

  var ADDONS = ['cert-manager', 'kyverno', 'metrics-server', 'external-dns', 'external-secrets'];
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
    var wide = svg.getAttribute('data-flow-scene') === 'h';
    var vb = svg.viewBox.baseVal;
    var sc = { svg: svg, wide: wide, vw: vb.width, vh: vb.height, wave: $('.wmain', svg), clusters: {}, parts: {} };
    sc.len = sc.wave.getTotalLength();
    // getPointAtLength is slow, so a stop is found in two passes: a coarse walk along the wave, then a fine
    // look around the best coarse point. (The wave only ever moves one way across x, or down the page across y,
    // so the coarse best point is always next to the true one.) Asking for every 2 units, once per stop,
    // made the page freeze for a moment on a phone.
    var memo = {};
    function pt(l) { return memo[l] || (memo[l] = sc.wave.getPointAtLength(l)); }
    function at(axis, v) { // length along the wave where it crosses x or y = v
      function best(from, to, step) {
        var bl = from, bd = 1e9;
        for (var l = from; l <= to; l += step) {
          var p = pt(l), d = Math.abs((axis === 'x' ? p.x : p.y) - v);
          if (d < bd) { bd = d; bl = l; }
        }
        return bl;
      }
      var c = best(0, sc.len, 8);
      return best(Math.max(0, c - 8), Math.min(sc.len, c + 8), 2);
    }
    sc.stop = wide ? [at('x', 200), at('x', 478), at('x', 596), at('x', 880)] : [at('y', 112), at('y', 282), at('y', 334), at('y', 550)];
    // clusters: islands, labels, pods, bubbles
    var dev = $('a[data-cluster="dev-us"]', svg), devT = parseT($('g[transform]', dev));
    var podsSrc = $$('circle.pod', dev).map(function (c) { return { x: +c.getAttribute('cx'), y: +c.getAttribute('cy'), r: +c.getAttribute('r') }; });
    $$('circle.pod', svg).forEach(function (c) { c.parentNode.removeChild(c); });
    var halo = $('.isl-on', dev);
    CLUSTERS.forEach(function (name) {
      var a = $('a[data-cluster="' + name + '"]', svg), t = parseT($('g[transform]', a)), lift = $('.lift', a);
      var isl = $('.isl', a);
      if (!$('.isl-on', a)) { var hc = halo.cloneNode(true); isl.parentNode.insertBefore(hc, isl); }
      var pods = el('g', { 'class': 'pods' }, lift);
      var dx = t.x - devT.x, dy = t.y - devT.y;
      podsSrc.forEach(function (p, i) {
        var g = el('g', { 'class': 'pod-g', vars: { '--i': i } }, pods);
        el('circle', { 'class': 'pod', cx: p.x + dx, cy: p.y + dy, r: p.r }, g);
        for (var b = 0; b < 2; b++) el('circle', { 'class': 'bub', cx: p.x + dx + (b ? 5 : -5), cy: p.y + dy - p.r - 2, r: 2.6, vars: { '--d': (b * 0.5 + i * 0.2).toFixed(1) + 's' } }, g);
      });
      var ring = el('ellipse', { 'class': 'ring', cx: t.x + 85 * t.s, cy: t.y + 50 * t.s, rx: 20 * t.s, ry: 8 * t.s }, lift);
      sc.clusters[name] = { a: a, title: { }, rect: $('.plabel rect', a), text: $('.plabel text', a), ring: ring, branch: $('[data-flow-branches] path[data-cluster="' + name + '"]', svg), t: t };
    });
    $$('a[data-part]', svg).forEach(function (a) { sc.parts[a.getAttribute('data-part')] = a; });
    $$('.focus-ring', svg).forEach(function (r) { r.setAttribute('height', +r.getAttribute('height') + 10); r.setAttribute('y', +r.getAttribute('y') - 3); });
    sc.argo = $('.argo', svg);
    sc.gitText = $('[data-v="gitfile"]', svg);
    sc.lbl = $('.tag-lbl', svg);
    // the label tag text
    sc.lblText = $('text', sc.lbl);
    // the Sharko shark and the pull request tag ride together
    var rider = el('g', { 'class': 'rider', 'aria-hidden': 'true' }, svg);
    // The tags and the rider are for the eye. The step caption says the same in words, at the right time.
    // (They stay readable with JavaScript off: this file does not run then.)
    $$('.tag-lbl, .tag-pr', svg).forEach(function (g) { g.setAttribute('aria-hidden', 'true'); });
    sc.tag = el('g', { 'class': 'rtag' }, rider);
    var fs = wide ? 14 : 11.5;
    sc.fs = fs;
    sc.tagBody = el('g', { 'class': 'rtag-in' }, sc.tag);
    sc.tagPath = el('path', { 'class': 'tg tg-brass' }, sc.tagBody);
    sc.tagHole = el('circle', { 'class': 'hole', r: 5 }, sc.tagBody);
    sc.tl = [];
    for (var li = 0; li < 6; li++) sc.tl.push(el('text', { 'class': 'tl tl-ink', vars: { 'font-size': fs + 'px' } }, sc.tagBody));
    sc.stamp = el('g', { 'class': 'stamp' }, sc.tag);
    var sin = el('g', { 'class': 'stamp-in' }, sc.stamp);
    el('circle', { 'class': 'tg tg-brass', r: 27 }, sin);
    el('circle', { fill: 'none', stroke: '#0a2a4a', 'stroke-width': 1.5, r: 22 }, sin);
    el('text', { 'class': 'tl tl-ink mid', y: 4, vars: { 'font-size': '10.5px', 'font-family': 'Quicksand, sans-serif' }, 'font-family': 'Quicksand, sans-serif', 'font-weight': 700 }, sin, 'MERGED');
    // the shark is about 3x the old fin (48 wide): 144 wide in the wide picture, 100 wide in the narrow one
    sc.ax = wide ? 0.3 : 0; // how much of the shark sits left of the wave point
    // Where the shark sits next to each stop, so it never covers a label or the Git icon or an island.
    sc.offs = wide ? [{ x: 0, y: 0 }, { x: 14, y: 0 }, { x: 14, y: 0 }, { x: -45, y: 0 }] : [{ x: 62, y: -8 }, { x: 0, y: 0 }, { x: 0, y: 0 }, { x: 0, y: 36 }];
    sc.sw = wide ? 144 : 92; sc.sh = Math.round(sc.sw * 237 / 288);
    sc.fin = el('image', { 'class': 'shark', href: 'img/rider.webp', width: sc.sw, height: sc.sh, x: -sc.sw * sc.ax, y: -sc.sh + 12 }, rider);
    sc.rider = rider;
    return sc;
  }
  function parseT(g) {
    var m = /translate\(([-\d.]+)[ ,]+([-\d.]+)\)(?: scale\(([-\d.]+)\))?/.exec(g.getAttribute('transform'));
    return { x: +m[1], y: +m[2], s: m[3] ? +m[3] : 1 };
  }

  /* put the shark on the wave at length l; the tag rides above it */
  function ride(sc, l, tilt) {
    var p = sc.wave.getPointAtLength(l), q = sc.wave.getPointAtLength(Math.min(sc.len, l + 6));
    var ang = Math.max(-28, Math.min(28, Math.atan2(q.y - p.y, q.x - p.x) * 57.3));
    // the offset follows the stops: between two stops it slides from one offset to the next
    var i = 0; while (i < 2 && l > sc.stop[i + 1]) i++;
    var a = sc.offs[i], b = sc.offs[i + 1], f = Math.max(0, Math.min(1, (l - sc.stop[i]) / ((sc.stop[i + 1] - sc.stop[i]) || 1)));
    var ox = a.x + (b.x - a.x) * f, oy = a.y + (b.y - a.y) * f;
    var sx = p.x + ox, sy = p.y + oy;
    sc.fin.setAttribute('transform', 'translate(' + sx.toFixed(1) + ' ' + sy.toFixed(1) + ') rotate(' + (tilt ? ang.toFixed(1) : 0) + ')');
    var w = sc.tagW, th = sc.tagH;
    var x = Math.max(6, Math.min(sc.vw - 6 - w - 20, sx - 24));
    var y = sy - sc.sh + 12 - 4 - th; // the tag sits just above the shark's head
    if (y < 2) y = 2;
    sc.tag.setAttribute('transform', 'translate(' + x.toFixed(1) + ' ' + y.toFixed(1) + ')');
  }
  /* What the pull request tag shows: the real file name, and under the add-on name the real line, enabled: true.
     One cluster is one pull request. More clusters are one pull request each, so the tag says so and lists each file. */
  function tagLines() {
    var names = list();
    if (names.length === 1) return [{ t: 'cluster-addons/' + names[0] + '.yaml', i: 0 }, { t: S.addon + ':', i: 1 }, { t: '+ enabled: true', i: 2 }];
    var out = [{ t: '\u00d7' + names.length + ' pull requests, one for each cluster', i: 0 }];
    names.forEach(function (c) { out.push({ t: 'cluster-addons/' + c + '.yaml', i: 0 }); });
    out.push({ t: '+ enabled: true under ' + S.addon, i: 0 });
    return out;
  }
  function paintTag(sc) {
    var names = list(), lines = tagLines(), n = lines.length;
    var fs = sc.fs, cw = fs * 0.61, mx = 0;
    lines.forEach(function (l) { mx = Math.max(mx, l.t.length + l.i * 2); });
    var w = Math.round(mx * cw + 54), th = Math.round(fs * 1.3 * n + fs * 0.6 + 12);
    sc.tagW = w; sc.tagH = th;
    var r = 8, k = 14;
    sc.tagPath.setAttribute('d', 'M' + k + ',0 H' + (w - r) + ' A' + r + ',' + r + ' 0 0 1 ' + w + ',' + r + ' V' + (th - r) + ' A' + r + ',' + r + ' 0 0 1 ' + (w - r) + ',' + th + ' H' + k + ' L0,' + th / 2 + ' Z');
    sc.tagHole.setAttribute('cx', 16); sc.tagHole.setAttribute('cy', th / 2);
    sc.tl.forEach(function (t, i) {
      var l = lines[i];
      if (!l) { t.textContent = ''; t.setAttribute('visibility', 'hidden'); return; }
      t.removeAttribute('visibility');
      t.setAttribute('x', 30 + l.i * 2 * cw);
      t.setAttribute('y', (th / 2 + (i - (n - 1) / 2) * 1.3 * fs + fs * 0.35).toFixed(1));
      t.textContent = l.t;
    });
    sc.stamp.setAttribute('transform', 'translate(' + (w - 8) + ' ' + (th - 4) + ')');
    sc.gitText && (sc.gitText.textContent = names.length === 1 ? lines[0].t : 'cluster-addons/*.yaml');
    sc.lblText.textContent = 'addons.sharko.dev/' + S.addon + ': enabled';
  }

  /* ---------- text that changes with the picks ---------- */
  var steps = $$('#flow-steps > li'), ready = $('[data-flow-ready]');
  function paintText() {
    var names = list();
    var files = names.map(function (c) { return 'cluster-addons/' + c + '.yaml'; });
    $$('[data-v]').forEach(function (e) {
      var k = e.getAttribute('data-v');
      if (e.namespaceURI === NS) return;
      if (k === 'addon') e.textContent = S.addon;
      else if (k === 'clusters') e.textContent = joinNames(names);
      else if (k === 'gets') e.textContent = names.length > 1 ? 'get' : 'gets';
      else if (k === 'files') e.textContent = files[0];
    });
    // one cluster is one pull request; more clusters are one pull request each
    $$('[data-one]').forEach(function (e) { e.hidden = names.length > 1; });
    $$('[data-many]').forEach(function (e) { e.hidden = names.length < 2; });
    // the sentence about the other clusters is only true when some clusters are not picked
    $$('[data-rest]').forEach(function (e) { e.hidden = names.length === CLUSTERS.length; });
    scenes.forEach(function (sc) {
      paintTag(sc);
      CLUSTERS.forEach(function (c) {
        var o = sc.clusters[c], on = !!S.picked[c];
        o.a.classList.toggle('picked', on);
        o.rect.setAttribute('class', on ? 'tg tg-brass' : 'pl-bg');
        o.text.setAttribute('class', 'tl mid' + (on ? ' tl-ink' : ''));
        var nm = c + (on ? ': gets ' + S.addon : ': not changed');
        o.title.textContent = nm + '. Read what a cluster is.';
        o.a.setAttribute('aria-label', nm);
      });
    });
  }
  function caption() {
    var n = S.step, html;
    if (n === 0) html = ready.innerHTML;
    else html = steps[n - 1].innerHTML;
    live.innerHTML = html;
    $$('.stab').forEach(function (b, i) { if (i + 1 === n) b.setAttribute('aria-current', 'step'); else b.removeAttribute('aria-current'); });
    back.disabled = n === 0; next.disabled = n === 4;
    if (n > 0) $$('#flow-steps li').forEach(function (li) { li.classList.toggle('now', +li.getAttribute('data-step') === n); });
  }

  /* ---------- the end picture of a step ---------- */
  function setStep(sc, n) {
    sc.svg.setAttribute('data-step', n);
    var tagOn = n === 1 || n === 2;
    sc.tag.classList.toggle('show', tagOn);
    sc.stamp.classList.toggle('stamped', n === 2);
    var stop = [0, 1, 1, 2, 3][n];
    ride(sc, sc.stop[stop], false);
    CLUSTERS.forEach(function (c) { sc.clusters[c].branch.classList.toggle('on', n >= 4 && !!S.picked[c]); });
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
    if (n === 1) {
      sc.tag.classList.add('show'); ride(sc, sc.stop[0], true);
      caption();
      if (!(await sleep(450, id))) return false;
      if (!(await tween(1300, id, function (e) { ride(sc, sc.stop[0] + (sc.stop[1] - sc.stop[0]) * e, true); }))) return false;
      ride(sc, sc.stop[1], false);
      if (!(await sleep(300, id))) return false;
    } else if (n === 2) {
      caption();
      sc.stamp.classList.add('stamped');
      if (!(await sleep(700, id))) return false;
    } else if (n === 3) {
      caption();
      if (!(await tween(1200, id, function (e) { ride(sc, sc.stop[1] + (sc.stop[2] - sc.stop[1]) * e, true); }))) return false;
      sc.svg.setAttribute('data-step', 3); sc.tag.classList.remove('show'); ride(sc, sc.stop[2], false);
      if (!(await sleep(600, id))) return false;
    } else {
      caption();
      if (!(await tween(800, id, function (e) { ride(sc, sc.stop[2] + (sc.stop[3] - sc.stop[2]) * e, true); }))) return false;
      ride(sc, sc.stop[3], false);
      sc.svg.setAttribute('data-step', 4);
      CLUSTERS.forEach(function (c) { sc.clusters[c].branch.classList.toggle('on', !!S.picked[c]); });
      if (!(await sleep(1100, id))) return false;
    }
    render(n, false);
    return true;
  }
  function stopAll() { S.playing = false; S.run++; paintPlay(); }
  function go(n, anim) { stopAll(); n = Math.max(0, Math.min(4, n)); if (anim && n === S.step + 1) animateTo(n).then(paintPlay); else { render(n); paintPlay(); } }
  async function play() {
    if (S.playing) { S.playing = false; paintPlay(); return; }
    S.playing = true;
    if (S.step >= 4) render(0);
    paintPlay();
    while (S.playing && S.step < 4) {
      var ok = await animateTo(S.step + 1);
      if (!ok || !S.playing) break;
      if (S.step < 4 && !(await sleep(reduce() ? 2600 : 1500, S.run))) break;
    }
    S.playing = false; paintPlay();
  }

  /* ---------- controls ---------- */
  var controls = $('#flow-controls'), transport = $('#flow-transport');
  var playBtn, back, next;
  function paintPlay() {
    playBtn.textContent = S.playing ? 'Pause' : (S.step >= 4 ? 'Play again' : (S.step > 0 ? 'Keep playing' : 'Play the flow'));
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
        $$('.chip').forEach(function (x) { x.setAttribute('aria-pressed', String(x === b)); });
        if (!reduce()) { b.classList.remove('bump'); void b.offsetWidth; b.classList.add('bump'); }
        render(0); say(a + ' picked.');
      });
    });
    var g2 = h('div', 'ctl-group', row), l2 = h('p', 'ctl-label', g2, 'Clusters that get it'); l2.id = 'ctl-cl';
    var cl = h('div', 'chips', g2); cl.setAttribute('role', 'group'); cl.setAttribute('aria-labelledby', 'ctl-cl');
    CLUSTERS.forEach(function (c) {
      var b = h('button', 'chip cl', cl); b.type = 'button'; b.setAttribute('aria-pressed', String(!!S.picked[c]));
      h('span', 'chip-dot sq', b); h('span', 'mono', b, c);
      b.addEventListener('click', function () {
        if (S.picked[c] && list().length === 1) { say('At least one cluster must stay picked.'); return; }
        stopAll(); S.picked[c] = !S.picked[c];
        b.setAttribute('aria-pressed', String(!!S.picked[c]));
        render(0); say(c + (S.picked[c] ? ' picked.' : ' not picked.'));
        if (openKey === 'cluster') showPanel('cluster', openFrom);
      });
    });
    // transport: one row, always
    var tp = transport;
    playBtn = h('button', 'btn btn-main btn-sm t-play', tp); playBtn.type = 'button';
    back = h('button', 'btn btn-alt btn-sm', tp, 'Back'); back.type = 'button';
    next = h('button', 'btn btn-alt btn-sm', tp, 'Next'); next.type = 'button';
    var tabs = h('div', 'stabs', tp); tabs.setAttribute('role', 'group'); tabs.setAttribute('aria-label', 'Steps');
    ['Pull request', 'Merge', 'ArgoCD syncs', 'Pods start'].forEach(function (t, i) {
      var b = h('button', 'stab', tabs); b.type = 'button';
      h('span', 'stab-n', b, String(i + 1)); h('span', 'stab-t', b, t);
      b.addEventListener('click', function () { go(i + 1, false); });
    });
    playBtn.addEventListener('click', play);
    back.addEventListener('click', function () { go(S.step - 1, false); });
    next.addEventListener('click', function () { go(S.step + 1, true); });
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
  var hint = h('p', 'panel-hint', panel, 'Press a part in the picture to read what it does.');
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
      $$('[data-v="gitfile"]', a).forEach(function (g) { a.parentNode.insertBefore(g.parentNode, a.nextSibling); });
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
  var resizeT;
  wideMq.addEventListener && wideMq.addEventListener('change', function () { render(S.step); });
  addEventListener('resize', function () { clearTimeout(resizeT); resizeT = setTimeout(function () { render(S.step); }, 150); });
  window.__flow = { go: go, state: S };
})();
