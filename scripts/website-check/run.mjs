#!/usr/bin/env node
// Browser checks for the sharko.dev welcome page.
//
//   node run.mjs                    run everything against ../../website/public
//   node run.mjs --only axe,keys    run some of them (requests, axe, keys, diagram, tags, nojs, lightbox, motion, sizes, lighthouse)
//   node run.mjs --dir <folder>     check another folder (the deploy job checks the staged site)
//   node run.mjs --runs 3           Lighthouse runs per page (the median counts)
//   node run.mjs --json out.json    also write the numbers to a file
//
// The browser is Playwright's Chromium (the same one for Lighthouse). Set CHROME_PATH to use another Chrome.
// Exit code 0 only when every check passed. A check that could not run counts as a failure.
import fs from 'node:fs';
import path from 'node:path';
import zlib from 'node:zlib';
import { fileURLToPath } from 'node:url';
import { chromium } from 'playwright';
import { AxeBuilder } from '@axe-core/playwright';
import { serve } from './server.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const args = process.argv.slice(2);
const opt = (name, def) => { const i = args.indexOf('--' + name); return i >= 0 ? args[i + 1] : def; };
const dir = path.resolve(opt('dir', path.join(here, '../../website/public')));
const runs = Number(opt('runs', '3'));
const only = opt('only', 'requests,axe,keys,diagram,tags,nojs,lightbox,motion,sizes,jump,lighthouse').split(',');
const jsonOut = opt('json', '');

// ---- the speed budget (epic: "Speed budget") ----
const BUDGET = {
  perf: 95, a11y: 100, bp: 95, seo: 95,
  lcpMs: 2000, cls: 0.05, tbtMs: 100,
  firstLoadKB: 300, wholePageKB: 1200,
  jsGzKB: 25, cssGzKB: 30, fontsKB: 120, imageKB: 200,
};

const results = []; // { name, ok, detail }
const numbers = {};
function record(name, ok, detail) {
  results.push({ name, ok, detail });
  console.log(`${ok ? 'PASS' : 'FAIL'}  ${name}${detail ? '  - ' + detail : ''}`);
}
const chromePath = process.env.CHROME_PATH || chromium.executablePath();
if (!fs.existsSync(chromePath)) {
  console.error(`No browser at ${chromePath}. Run: npx playwright install chromium`);
  process.exit(2);
}
if (!fs.existsSync(path.join(dir, 'index.html'))) {
  console.error(`No index.html in ${dir}`);
  process.exit(2);
}

const srv = await serve(dir);
const browser = await chromium.launch({ executablePath: chromePath });
const MOBILE = { width: 390, height: 844 };
const DESKTOP = { width: 1280, height: 900 };

async function open(ctxOpts, theme) {
  const ctx = await browser.newContext(ctxOpts);
  if (theme) await ctx.addInitScript((t) => { try { localStorage.setItem('sharko-theme', t); } catch (e) {} }, theme);
  const page = await ctx.newPage();
  const errors = [];
  page.on('pageerror', (e) => errors.push(String(e)));
  page.on('console', (m) => { if (m.type() === 'error') errors.push(m.text()); });
  await page.goto(srv.url, { waitUntil: 'load' });
  return { ctx, page, errors };
}

// ------------------------------------------------------------------ requests
if (only.includes('requests')) {
  const { ctx, page, errors } = await open({ viewport: DESKTOP });
  const seen = [];
  page.on('request', (r) => seen.push(r.url()));
  await page.reload({ waitUntil: 'networkidle' });
  const outside = seen.filter((u) => !u.startsWith(srv.origin) && !u.startsWith('data:'));
  record('no request leaves the site on load', outside.length === 0, outside.length ? outside.join(', ') : `${seen.length} requests, all local`);
  record('no script errors on load', errors.length === 0, errors.join(' | '));
  const video = await page.evaluate(() => ({
    players: document.querySelectorAll('iframe').length,
    media: [...document.querySelectorAll('video')].filter((v) => v.preload !== 'none').length,
  }));
  record('no video player and no eager recording on open', video.players === 0 && video.media === 0, JSON.stringify(video));
  await ctx.close();
  const robots = await fetch(srv.url + 'robots.txt');
  const rtxt = robots.ok ? await robots.text() : '';
  record('robots.txt is served and lets crawlers in', robots.ok && /^User-agent:/mi.test(rtxt) && !/^Disallow:\s*\/\s*$/mi.test(rtxt), robots.status + '');
}

// ---------------------------------------------------------------------- axe
async function axeRun(page) {
  const r = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa', 'best-practice']).analyze();
  return r.violations;
}
if (only.includes('axe')) {
  let total = 0, bad = 0;
  const lines = [];
  for (const theme of ['light', 'dark']) {
    for (const [vname, vp] of [['desktop', DESKTOP], ['mobile', MOBILE]]) {
      const { ctx, page } = await open({ viewport: vp, colorScheme: theme }, theme);
      const th = await page.evaluate(() => document.documentElement.getAttribute('data-theme'));
      if (th !== theme) { record(`axe ${theme}/${vname}: theme applied`, false, `data-theme is ${th}`); }
      const states = [['opened', null]];
      for (const [sname, prep] of states) {
        if (prep) await prep();
        const v = await axeRun(page);
        const serious = v.filter((x) => x.impact === 'serious' || x.impact === 'critical');
        total += v.length; bad += serious.length;
        lines.push(`${theme}/${vname}/${sname}: ${v.length} violations, ${serious.length} serious or critical`);
        serious.concat(v.filter((x) => !serious.includes(x))).forEach((x) =>
          console.log(`      ${x.impact} ${x.id}: ${x.help} (${x.nodes.length} nodes) e.g. ${x.nodes[0] && x.nodes[0].target.join(' ')}`));
      }
      await ctx.close();
    }
  }
  numbers.axe = { total, seriousOrCritical: bad, lines };
  record('axe: 0 violations in both themes (desktop and phone)', total === 0, `${total} violations, ${bad} serious or critical; ${lines.length} runs`);
}

// -------------------------------------------------------------- keyboard walk
if (only.includes('keys')) {
  for (const [vname, vp] of [['desktop', DESKTOP], ['mobile', MOBILE]]) {
    const { ctx, page } = await open({ viewport: vp });
    const stops = [];
    const probe = () => page.evaluate(() => {
      const e = document.activeElement;
      if (!e || e === document.body) return null;
      const cs = getComputedStyle(e), r = e.getBoundingClientRect();
      const ring = e.querySelector && e.querySelector('.focus-ring');
      const ringStroke = ring ? getComputedStyle(ring).stroke : '';
      const outline = cs.outlineStyle !== 'none' && parseFloat(cs.outlineWidth) > 0;
      const ringShown = !!ringStroke && ringStroke !== 'none' && !/rgba\(0, 0, 0, 0\)|transparent/.test(ringStroke);
      const labelled = e.getAttribute('aria-labelledby');
      const name = (e.getAttribute('aria-label') || (labelled && labelled.split(/\s+/).map((i) => (document.getElementById(i) || {}).textContent || '').join(' ')) ||
        e.textContent || e.getAttribute('title') || e.getAttribute('alt') || '').replace(/\s+/g, ' ').trim();
      return {
        tag: e.tagName.toLowerCase(), cls: String(e.getAttribute('class') || ''), name,
        visible: r.width > 0 && r.height > 0 && cs.visibility !== 'hidden' && cs.display !== 'none',
        inView: r.bottom > 0 && r.top < innerHeight && r.right > 0 && r.left < innerWidth,
        cover: (() => { const x = Math.min(Math.max(r.left + r.width / 2, 1), innerWidth - 1), y = Math.min(Math.max(r.top + Math.min(r.height / 2, 20), 1), innerHeight - 1), t = document.elementFromPoint(x, y); return t ? t.tagName.toLowerCase() + '.' + String(t.getAttribute('class') || '') : 'nothing'; })(),
        covered: (() => { const x = Math.min(Math.max(r.left + r.width / 2, 1), innerWidth - 1), y = Math.min(Math.max(r.top + Math.min(r.height / 2, 20), 1), innerHeight - 1), t = document.elementFromPoint(x, y); return !(e instanceof SVGElement) && !(t && (t === e || e.contains(t) || t.contains(e))); })(),
        indicator: outline || ringShown || (cs.boxShadow !== 'none'),
        id: e.id || '',
      };
    });
    let first = null, ended = '';
    for (let i = 0; i < 300; i++) {
      await page.keyboard.press('Tab');
      // smooth scrolling has to finish first: wait until the page stops moving
      for (let k = 0, last = -1; k < 40; k++) { const y = await page.evaluate(() => scrollY); if (y === last) break; last = y; await page.waitForTimeout(120); }
      const s = await probe();
      if (!s) { ended = 'left the page after ' + stops.length + ' stops'; break; }
      if (i === 0) first = s;
      if (i > 3 && s.name === stops[0].name && s.tag === stops[0].tag) { ended = 'came round to the start after ' + stops.length + ' stops'; break; }
      stops.push(s);
    }
    const tag = (s) => `${s.tag}.${s.cls.split(' ')[0]} "${s.name.slice(0, 30)}"${s.visible ? '' : ' [not visible]'}${s.inView ? '' : ' [off screen]'}${s.covered ? ' [covered by ' + s.cover + ']' : ''}`;
    const noName = stops.filter((s) => !s.name);
    const hidden = stops.filter((s) => (!s.visible || !s.inView || s.covered));
    const noRing = stops.filter((s) => !s.indicator);
    record(`keyboard ${vname}: the first Tab lands on the skip link`, !!first && /skip/.test(first.cls), first ? tag(first) : 'nothing');
    record(`keyboard ${vname}: ${stops.length} tab stops, and Tab leaves the page at the end (no trap)`, !!ended && stops.length > 10, ended || 'still tabbing after 300');
    record(`keyboard ${vname}: every tab stop has a name`, noName.length === 0, noName.map(tag).join('; '));
    record(`keyboard ${vname}: every tab stop is on screen and not covered when focused`, hidden.length === 0, hidden.map(tag).join('; '));
    record(`keyboard ${vname}: every tab stop shows where focus is`, noRing.length === 0, noRing.map(tag).join('; '));
    await ctx.close();
  }
  {
    const { ctx, page } = await open({ viewport: DESKTOP });
    await page.keyboard.press('Tab'); await page.keyboard.press('Enter'); // skip link
    const landed = await page.evaluate(() => location.hash);
    record('keyboard: the skip link jumps to "how it works"', landed === '#how', landed);
    await ctx.close();
  }
}

// ------------------------------------------- text in the diagram: size and contrast (axe misses text drawn by CSS counters)
function ratio(a, b) {
  const lum = ([r, g, bl]) => { const f = (v) => { v /= 255; return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4); }; return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(bl); };
  const [x, y] = [lum(a), lum(b)];
  return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
}
// every piece of text in the diagram and the example card, with its real colour on the real background (alpha mixed in).
// Numbers drawn by CSS (the circles on the arrows and beside the steps) are read from ::before.
const diagramTexts = () => {
  const parse = (c) => { const m = (c.match(/[\d.]+/g) || [0, 0, 0, 0]).map(Number); return [m[0], m[1], m[2], m.length > 3 ? m[3] : 1]; };
  const over = (top, bot) => [0, 1, 2].map((i) => top[i] * top[3] + bot[i] * (1 - top[3])).concat([1]);
  const bgOf = (el, own) => {
    const chain = []; for (let e = el; e; e = e.parentElement) chain.push(e);
    let col = [255, 255, 255, 1];
    for (const e of chain.reverse()) { const p = parse(getComputedStyle(e).backgroundColor); if (p[3] > 0) col = over(p, col); }
    return col;
  };
  const rows = [];
  const root = document.querySelector('#how');
  const w = document.createTreeWalker(root.querySelector('.wrap'), NodeFilter.SHOW_TEXT);
  for (let n; (n = w.nextNode());) {
    if (!n.textContent.trim()) continue;
    const el = n.parentElement;
    if (!el.closest('.dg, .dg-pr')) continue;
    if (el.closest('.sr-only')) continue;
    const cs = getComputedStyle(el);
    const bg = bgOf(el);
    rows.push({ text: n.textContent.trim().slice(0, 30), fg: over(parse(cs.color), bg).slice(0, 3), bg: bg.slice(0, 3), px: parseFloat(cs.fontSize), mono: /mono/i.test(cs.fontFamily) });
  }
  for (const el of root.querySelectorAll('.dg-arrow, .dg-steps li')) {
    const cs = getComputedStyle(el, '::before');
    const parent = bgOf(el);
    const bg = over(parse(cs.backgroundColor), parent);
    rows.push({ text: 'number ' + cs.content, fg: over(parse(cs.color), bg).slice(0, 3), bg: bg.slice(0, 3), px: parseFloat(cs.fontSize), mono: false });
  }
  // lines and borders that carry meaning (boxes, arrows) need 3:1 against what they sit on
  const edges = [];
  for (const el of root.querySelectorAll('.dg-node, .dg-pr, .dg-cl li')) {
    const cs = getComputedStyle(el);
    const outer = bgOf(el.parentElement);
    edges.push({ what: el.className || el.tagName, line: parse(cs.borderTopColor).slice(0, 3), bg: outer.slice(0, 3), hit: el.classList.contains('dg-hit') });
  }
  const arrow = root.querySelector('.dg-arrow'); const ac = getComputedStyle(arrow, '::after');
  edges.push({ what: 'arrow head', line: parse(ac.borderRightColor).slice(0, 3), bg: bgOf(arrow).slice(0, 3), hit: false });
  return { rows, edges };
};
if (only.includes('tags')) {
  const bad = [], small = []; let n = 0, e = 0;
  for (const theme of ['light', 'dark']) {
    for (const [vname, vp] of [['320', { width: 320, height: 700 }], ['390', MOBILE], ['1440', { width: 1440, height: 900 }]]) {
      for (const js of [true, false]) {
        const ctx = await browser.newContext({ viewport: vp, colorScheme: theme, javaScriptEnabled: js });
        if (js) await ctx.addInitScript((t) => { try { localStorage.setItem('sharko-theme', t); } catch (er) {} }, theme);
        const page = await ctx.newPage();
        await page.goto(srv.url, { waitUntil: 'load' });
        const { rows, edges } = await page.evaluate(diagramTexts);
        for (const r of rows) {
          n++; const c = ratio(r.fg, r.bg);
          if (c < 4.5) bad.push(`${theme}/${vname}/${js ? 'JS' : 'no JS'} "${r.text}" ${c.toFixed(2)}:1`);
          // names, steps and the card title are 16 px or more; the small grey notes (monospace) are 14 px or more
          const minPx = r.mono ? 14 : 16;
          if (r.px < minPx - 0.3) small.push(`${vname} "${r.text}" ${r.px.toFixed(1)} px`);
        }
        for (const x of edges) { e++; const c = ratio(x.line, x.bg); if (c < 3 && !x.hit) bad.push(`${theme}/${vname}/${js ? 'JS' : 'no JS'} line of ${x.what} ${c.toFixed(2)}:1 (needs 3:1)`); }
        await ctx.close();
      }
    }
  }
  numbers.diagramContrast = { texts: n, edges: e, failing: bad.length };
  record('diagram text: names and steps are >= 16 px, small notes >= 14 px (320, 390, 1440)', small.length === 0 && n > 100, `${small.length} too small: ${[...new Set(small)].slice(0, 5).join('; ')}`);
  record('diagram text: every label, step, number and the example card is >= 4.5:1 on what it sits on, and box and arrow lines are >= 3:1 (both themes, 320, 390, 1440, JS on and off)', bad.length === 0 && n > 100 && e > 30, `${n} texts and ${e} lines checked; ${bad.slice(0, 6).join('; ')}`);
}

// ------------------------------------------------- the still diagram: what is there, how it lays out, that nothing moves or clicks
if (only.includes('diagram')) {
  const geo = () => {
    const q = (s) => document.querySelector(s), r = (e) => { const b = e.getBoundingClientRect(); return { l: b.left, r: b.right, t: b.top, b: b.bottom, w: b.width, h: b.height }; };
    const flow = q('.dg-flow');
    const nodes = [...flow.querySelectorAll(':scope > .dg-node')];
    const arrows = [...flow.querySelectorAll(':scope > .dg-arrow')];
    const kids = [...flow.children];
    const head = arrows.map((a) => getComputedStyle(a, '::after').transform);
    const num = arrows.map((a) => getComputedStyle(a, '::before').content);
    const incr = arrows.map((a) => getComputedStyle(a).counterIncrement);
    const stepIncr = [...document.querySelectorAll('.dg-steps > li')].map((li) => getComputedStyle(li).counterIncrement);
    const stepNum = [...document.querySelectorAll('.dg-steps > li')].map((li) => getComputedStyle(li, '::before').content);
    const within = [...document.querySelectorAll('.dg-node *')].filter((e) => e.getBoundingClientRect().width > 0).filter((e) => { const nb = e.closest('.dg-node').getBoundingClientRect(), b = e.getBoundingClientRect(); return b.left < nb.left - 0.5 || b.right > nb.right + 0.5 || b.top < nb.top - 0.5 || b.bottom > nb.bottom + 0.5; }).map((e) => e.className || e.tagName);
    const box = [...nodes, ...arrows].map(r);
    let overlap = 0;
    for (let i = 0; i < box.length; i++) for (let j = i + 1; j < box.length; j++) { const a = box[i], b = box[j]; if (a.l < b.r - 1 && a.r > b.l + 1 && a.t < b.b - 1 && a.b > b.t + 1) overlap++; }
    const diff = document.querySelector('.dg-diff');
    return {
      names: nodes.map((n) => (n.querySelector('.dg-cl-h') || n.querySelector('.dg-name')).textContent.trim()),
      order: kids.map((k) => (k.classList.contains('dg-arrow') ? 'a' : 'n')).join(''),
      nodeRects: nodes.map(r), arrowRects: arrows.map(r), head, num, stepNum, incr, stepIncr, within, overlap,
      flow: r(flow), sideways: document.documentElement.scrollWidth > innerWidth, vw: innerWidth, vh: innerHeight,
      arrowText: arrows.map((a) => a.textContent.trim()).join(''),
      diffScroll: diff.scrollWidth > diff.clientWidth + 1,
      steps: [...document.querySelectorAll('.dg-steps > li')].map((l) => l.textContent.trim()),
      clusters: [...document.querySelectorAll('.dg-cl li')].map((l) => [...l.children].map((c) => c.textContent.trim()).join(' ')),
      controls: document.querySelectorAll('#how button, #how input, #how select, #how textarea, #how [role="button"], #how [tabindex]:not([tabindex="-1"]), #how svg a, #how .chip').length,
      loop: document.getAnimations().filter((a) => a.playState === 'running').length,
      imgs: [...document.querySelectorAll('#how img')].map((i) => ({ src: i.getAttribute('src'), w: i.getBoundingClientRect().width })),
      pr: { label: document.querySelector('.dg-pr-label').textContent.trim(), title: document.querySelector('.dg-pr-title').textContent.trim(), file: document.querySelector('.dg-file').textContent.trim(), added: [...document.querySelectorAll('.dg-diff .add')].map((x) => x.textContent), ctx: document.querySelectorAll('.dg-diff .ctx').length },
      hero: (() => { const h = document.querySelector('.hero img.mascot'); return h ? { src: h.getAttribute('src'), w: h.getAttribute('width'), h: h.getAttribute('height') } : null; })(),
    };
  };
  const NAMES = 'You|Sharko|Your Git repo|ArgoCD|Your clusters';
  const row = (g) => g.nodeRects.every((n, i) => i === 0 || (n.l > g.nodeRects[i - 1].r && Math.abs((n.t + n.b) / 2 - (g.nodeRects[0].t + g.nodeRects[0].b) / 2) < 120));
  const column = (g) => g.nodeRects.every((n, i) => i === 0 || (n.t >= g.nodeRects[i - 1].b + 20 && Math.abs(n.l - g.nodeRects[0].l) < 1 && Math.abs(n.w - g.nodeRects[0].w) < 1));
  const pointsRight = (m) => { const v = (m.match(/-?[\d.]+/g) || []).map(Number); return v.length >= 6 && v[1] < -0.5 && v[0] > 0.5; };
  const pointsDown = (m) => { const v = (m.match(/-?[\d.]+/g) || []).map(Number); return v.length >= 6 && v[1] > 0.5 && v[0] > 0.5; };
  for (const js of [true, false]) {
    const tag = js ? '' : ' (JS off)';
    const ctx = await browser.newContext({ viewport: DESKTOP, javaScriptEnabled: js });
    const page = await ctx.newPage();
    await page.goto(srv.url, { waitUntil: 'load' });
    const g = await page.evaluate(geo);
    record(`diagram${tag}: boxes You, Sharko, Your Git repo, ArgoCD, Your clusters with an arrow between each pair, in that order`, g.names.join('|') === NAMES && g.order === 'nanananan', `${g.names.join('|')} ${g.order}`);
    record(`diagram${tag}: dev-us says "cert-manager added", staging-eu and prod-eu say "no change"`, g.clusters.length === 3 && /^dev-us cert-manager added$/.test(g.clusters[0]) && g.clusters[1] === 'staging-eu no change' && g.clusters[2] === 'prod-eu no change', g.clusters.join(' | '));
    record(`diagram${tag}: the four arrow labels and the four steps are numbered by CSS counters (each arrow and each step adds 1), no digit is typed in the HTML`, g.num.every((c) => c === 'counter(dga)') && g.stepNum.every((c) => c === 'counter(dgs)') && g.incr.join(',') === 'dga 1,dga 1,dga 1,dga 1' && g.stepIncr.join(',') === 'dgs 1,dgs 1,dgs 1,dgs 1' && g.arrowText === '' && g.steps.length === 4 && g.steps.every((t) => !/\d/.test(t)), `${g.num.join(',')} ${g.incr.join(',')} ${g.stepNum.join(',')}`);
    record(`diagram${tag}: the four steps read: pick, pull request, review and merge, ArgoCD installs on that cluster only`, /pick an add-on and a cluster/i.test(g.steps[0]) && /opens a pull request/i.test(g.steps[1]) && /review and merge/i.test(g.steps[2]) && /ArgoCD installs it on that cluster only/i.test(g.steps[3]), g.steps.join(' | '));
    record(`diagram${tag}: nothing to press and nothing moves (no button, chip, input, focus stop or link-in-picture; no running animation)`, g.controls === 0 && g.loop === 0, `${g.controls} controls, ${g.loop} animations`);
    record(`diagram${tag}: the only picture in the section is the small round logo (64 px file, shown at 48 px or less); the hero shark is still there, same file and size`, g.imgs.length === 1 && /icon-64\.webp$/.test(g.imgs[0].src) && g.imgs[0].w <= 48 && !!g.hero && g.hero.src === 'img/mascot.webp' && g.hero.w === '820' && g.hero.h === '718', JSON.stringify({ imgs: g.imgs, hero: g.hero }));
    record(`diagram${tag}: example card says "Example pull request", the real title shape, the one file cluster-addons/dev-us.yaml and exactly two added lines`, g.pr.label === 'Example pull request' && g.pr.title === 'sharko: enable addon cert-manager on cluster dev-us' && g.pr.file === 'cluster-addons/dev-us.yaml' && g.pr.added.length === 2 && /cert-manager:/.test(g.pr.added[0]) && /enabled: true/.test(g.pr.added[1]) && g.pr.ctx === 6, JSON.stringify(g.pr));
    await ctx.close();
  }
  // layout at every width: a row on a wide screen, one column going down on a phone; no sideways scroll; nothing clipped or overlapping
  for (const w of [320, 360, 390, 600, 768, 959, 960, 1024, 1280, 1440, 1920]) {
    for (const js of [true, false]) {
      const ctx = await browser.newContext({ viewport: { width: w, height: 844 }, javaScriptEnabled: js });
      const page = await ctx.newPage();
      await page.goto(srv.url, { waitUntil: 'load' });
      const g = await page.evaluate(geo);
      const wide = w >= 960;
      const shape = wide ? row(g) && g.head.every(pointsRight) : column(g) && g.head.every(pointsDown);
      const info = `${wide ? 'row' : 'column'}, flow ${Math.round(g.flow.w)} x ${Math.round(g.flow.h)} px`;
      record(`diagram ${w}px${js ? '' : ' (JS off)'}: ${wide ? 'one row, left to right, arrows point right' : 'one column, top to bottom, arrows point down'}`, shape, info);
      record(`diagram ${w}px${js ? '' : ' (JS off)'}: no sideways scroll, nothing sticks out of its box, no box overlaps another, the example code fits without scrolling`, !g.sideways && g.within.length === 0 && g.overlap === 0 && !g.diffScroll && g.flow.l >= 0 && g.flow.r <= g.vw, JSON.stringify({ sideways: g.sideways, within: g.within, overlap: g.overlap, diffScroll: g.diffScroll }));
      if (w <= 390) record(`diagram ${w}px${js ? '' : ' (JS off)'}: the boxes and arrows take about one phone screen (700 px or less)`, g.flow.h <= 700, `${Math.round(g.flow.h)} px`);
      await ctx.close();
    }
  }
}

// ----------------------------------------------------------------- JS switched off
if (only.includes('nojs')) {
  for (const theme of ['light', 'dark']) {
    const ctx = await browser.newContext({ javaScriptEnabled: false, viewport: DESKTOP, colorScheme: theme });
    const page = await ctx.newPage();
    await page.goto(srv.url, { waitUntil: 'load' });
    // The theme toggle needs JavaScript, so with JS off the page follows the system setting.
    const info = await page.evaluate(() => {
      const vis = (el) => { if (!el) return false; const r = el.getBoundingClientRect(), s = getComputedStyle(el); return r.width > 0 && r.height > 0 && s.visibility !== 'hidden' && s.display !== 'none'; };
      const steps = [...document.querySelectorAll('.dg-steps > li')];
      const nodes = [...document.querySelectorAll('.dg-flow > .dg-node')];
      return {
        jsClass: document.documentElement.classList.contains('js'),
        h1: vis(document.querySelector('h1')),
        stepsShown: steps.filter(vis).length, steps: steps.length,
        nodesShown: nodes.filter(vis).length, card: vis(document.querySelector('.dg-pr')),
        videoLinks: [...document.querySelectorAll('a[href*="youtube"]')].length,
        hiddenWithJs: [...document.querySelectorAll('.js-only')].filter(vis).length,
        text: document.body.innerText.length,
      };
    });
    record(`JS off (${theme}): headline, diagram (5 boxes), all 4 steps and the example card are shown`, !info.jsClass && info.h1 && info.nodesShown === 5 && info.steps === 4 && info.stepsShown === 4 && info.hiddenWithJs === 0 && info.card, JSON.stringify(info));
    const shotLinks = await page.evaluate(() => [...document.querySelectorAll('.shot-link')].map((a) => ({ href: a.getAttribute('href'), img: !!a.querySelector('img'), dialogs: document.querySelectorAll('dialog').length })));
    record(`JS off (${theme}): the 3 screenshots are still plain links to the picture file`, shotLinks.length === 3 && shotLinks.every((l) => /^img\/app-.*\.webp$/.test(l.href) && l.img && l.dialogs === 0), JSON.stringify(shotLinks));
    record(`JS off (${theme}): each video is still a plain link`, info.videoLinks >= 5, `${info.videoLinks} links`);
    await ctx.close();
    // axe itself needs JavaScript, so run it on a copy of the page where the site's own scripts are blocked
    const ctx2 = await browser.newContext({ viewport: DESKTOP, colorScheme: theme });
    await ctx2.route('**/*.js', (r) => r.abort());
    const page2 = await ctx2.newPage();
    await page2.goto(srv.url, { waitUntil: 'load' });
    const v = await new AxeBuilder({ page: page2 }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa']).analyze();
    record(`JS off (${theme}): axe finds 0 violations`, v.violations.length === 0, v.violations.map((x) => x.id).join(', '));
    await ctx2.close();
  }
}

// ------------------------------------------------- screenshots open inside the page
if (only.includes('lightbox')) {
  const dlgOpen = () => !!document.querySelector('dialog.lightbox[open]');
  const state = () => {
    const d = document.querySelector('dialog.lightbox'), i = d && d.querySelector('img'), b = d && d.querySelector('button'), r = i && i.getBoundingClientRect(), c = b && b.getBoundingClientRect();
    const inside = (x) => !!x && x.left >= 0 && x.top >= 0 && x.right <= innerWidth && x.bottom <= innerHeight;
    return { open: !!d && d.open, src: i ? new URL(i.src).pathname.split('/').pop() : '', alt: i ? i.alt : '', name: d ? d.getAttribute('aria-label') : '', loaded: !!i && i.complete && i.naturalWidth > 0,
      imgFits: !!r && r.width <= innerWidth * 0.93 && r.height <= innerHeight * 0.91 && inside(r), closeFits: inside(c),
      locked: getComputedStyle(document.documentElement).overflow, closeLabel: b ? b.getAttribute('aria-label') : '',
      closeButtonFocusedOnOpen: document.activeElement === b, popup: document.querySelector('.shot-link').getAttribute('aria-haspopup') };
  };
  const loaded = (page) => page.waitForFunction(() => { const i = document.querySelector('dialog.lightbox[open] img'); return !!i && i.complete && i.naturalWidth > 0; });
  const closed = (page) => page.waitForFunction(() => !document.querySelector('dialog.lightbox[open]') && !document.documentElement.classList.contains('lightbox-open'));
  // open with the focus somewhere else, so only our script (not the browser) can put focus back on the link
  const openFromElsewhere = async (page, link) => {
    await page.evaluate(() => { document.activeElement && document.activeElement.blur(); });
    await link.dispatchEvent('click');
    await loaded(page);
  };
  for (const theme of ['light', 'dark']) {
    const { ctx, page, errors } = await open({ viewport: DESKTOP }, theme);
    const t = `lightbox (${theme})`;
    const link = page.locator('.shot-link').first();
    const href = await link.getAttribute('href');
    const url0 = page.url();
    await link.scrollIntoViewIfNeeded();
    const y0 = await page.evaluate(() => scrollY);
    const w0 = await page.evaluate(() => document.documentElement.clientWidth);
    await link.click();
    await loaded(page);
    const st = await page.evaluate(state);
    const w1 = await page.evaluate(() => document.documentElement.clientWidth);
    record(`${t}: clicking the first picture opens it in the page (same address, a dialog is open)`, page.url() === url0 && st.open, `${url0} -> ${page.url()}, open=${st.open}`);
    record(`${t}: the dialog shows the same picture, loaded, with a name; the picture and the Close button are fully on screen; the link says it opens a dialog`, st.src === href.split('/').pop() && st.loaded && st.imgFits && st.closeFits && !!st.name && !!st.alt && !!st.closeLabel && st.closeButtonFocusedOnOpen && st.popup === 'dialog', JSON.stringify(st));
    record(`${t}: the page behind does not scroll and does not jump sideways`, st.locked === 'hidden' && w0 === w1, `${st.locked}, width ${w0} -> ${w1}`);
    const v = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa']).analyze();
    record(`${t}: axe finds 0 violations while the dialog is open`, v.violations.length === 0, v.violations.map((x) => x.id + ' ' + x.nodes.map((n) => n.target).join(',')).join('; '));
    await page.keyboard.press('Escape');
    await closed(page);
    const focusInfo = () => ({ onLink: document.activeElement && document.activeElement.classList.contains('shot-link') && document.activeElement.getAttribute('href'), y: scrollY, locked: getComputedStyle(document.documentElement).overflow });
    const afterEsc = await page.evaluate(focusInfo);
    record(`${t}: Esc closes it and the scroll spot is the same`, afterEsc.y !== undefined && Math.abs(afterEsc.y - y0) < 2 && afterEsc.locked !== 'hidden', JSON.stringify({ ...afterEsc, y0 }));
    await openFromElsewhere(page, link);
    await page.keyboard.press('Escape');
    await closed(page);
    const f1 = await page.evaluate(focusInfo);
    record(`${t}: after Esc, focus is back on the link that opened it (opened with focus elsewhere)`, f1.onLink === href, JSON.stringify(f1));
    await openFromElsewhere(page, link);
    await page.getByRole('button', { name: /close/i }).click();
    await closed(page);
    const f2 = await page.evaluate(focusInfo);
    record(`${t}: the Close button closes it and focus is back on the link`, f2.onLink === href && page.url() === url0, JSON.stringify(f2));
    await openFromElsewhere(page, link);
    await page.locator('dialog.lightbox img').click();
    await closed(page);
    record(`${t}: a click on the picture itself closes it`, !(await page.evaluate(dlgOpen)), '');
    await page.locator('.shot-link').nth(1).click();
    await loaded(page);
    await page.mouse.click(5, 5); // the dark area
    await closed(page);
    record(`${t}: a click on the dark area closes it`, !(await page.evaluate(dlgOpen)), '');
    record(`${t}: no script errors`, errors.length === 0, errors.join(' | '));
    await ctx.close();
  }
  {
    const { ctx, page } = await open({ viewport: MOBILE }, 'light');
    for (let n = 0; n < 3; n++) {
      const link = page.locator('.shot-link').nth(n);
      await link.scrollIntoViewIfNeeded();
      await link.click();
      await loaded(page);
      const st = await page.evaluate(state);
      record(`lightbox (phone, picture ${n + 1}): opens, and the picture and the Close button are fully on screen`, st.open && st.loaded && st.imgFits && st.closeFits, JSON.stringify({ ...st, alt: '' }));
      await page.keyboard.press('Escape');
      await closed(page);
    }
    await ctx.close();
  }
}

// ------------------------------------------------------------- reduced motion
if (only.includes('motion')) {
  const { ctx, page } = await open({ viewport: DESKTOP, reducedMotion: 'reduce' });
  const running = () => page.evaluate(() => document.getAnimations().filter((a) => a.playState === 'running' && a.effect && a.effect.getComputedTiming().iterations === Infinity).map((a) => (a.effect.target && (a.effect.target.className || a.effect.target.tagName)) + ':' + (a.animationName || a.transitionProperty || '')));
  const idle = await running();
  record('reduced motion: nothing loops on its own', idle.length === 0, JSON.stringify(idle));
  record('no fin pictures are left on the page', (await page.evaluate(() => document.querySelectorAll('.scroll-fin, .copy .peek, img[src*="fin"]').length)) === 0);
  const dur = await page.evaluate(() => {
    const bad = [];
    document.querySelectorAll('*').forEach((e) => { const s = getComputedStyle(e); const d = parseFloat(s.animationDuration) * (/ms/.test(s.animationDuration) ? 0.001 : 1); if (s.animationName !== 'none' && d > 0.01 && s.animationIterationCount === 'infinite') bad.push(e.tagName + '.' + e.getAttribute('class')); });
    return bad;
  });
  record('reduced motion: no CSS animation set to loop', dur.length === 0, dur.slice(0, 5).join(', '));
  await ctx.close();
}

// ----------------------------------------------------------------------- sizes
const gz = (f) => zlib.gzipSync(fs.readFileSync(f), { level: 9 }).length;
function walk(d) { return fs.readdirSync(d, { withFileTypes: true }).flatMap((e) => (e.isDirectory() ? walk(path.join(d, e.name)) : [path.join(d, e.name)])); }
if (only.includes('sizes')) {
  const files = walk(dir);
  const sum = (ext, f) => files.filter((x) => ext.test(x)).reduce((n, x) => n + f(x), 0);
  const js = sum(/\.js$/, gz), css = sum(/\.css$/, gz), fonts = sum(/\.woff2?$/, (x) => fs.statSync(x).size);
  const imgs = files.filter((x) => /\.(png|jpe?g|webp|avif|gif|svg)$/.test(x)).map((x) => [x, fs.statSync(x).size]).sort((a, b) => b[1] - a[1]);
  const kb = (n) => (n / 1024).toFixed(1);
  numbers.sizes = { jsGzKB: +kb(js), cssGzKB: +kb(css), fontsKB: +kb(fonts), biggestImage: [path.basename(imgs[0][0]), +kb(imgs[0][1])] };
  record('size: JavaScript <= 25 KB gzipped', js <= BUDGET.jsGzKB * 1024, `${kb(js)} KB`);
  record('size: CSS <= 30 KB gzipped', css <= BUDGET.cssGzKB * 1024, `${kb(css)} KB`);
  record('size: fonts <= 120 KB', fonts <= BUDGET.fontsKB * 1024, `${kb(fonts)} KB`);
  record('size: no single image > 200 KB', imgs[0][1] <= BUDGET.imageKB * 1024, `biggest is ${path.basename(imgs[0][0])}, ${kb(imgs[0][1])} KB`);
  // whole page without videos and recordings: open it on a phone, scroll to the bottom slowly, add up what came over the wire
  const ctx = await browser.newContext({ viewport: MOBILE });
  const page = await ctx.newPage();
  let wire = 0;
  const cdp = await ctx.newCDPSession(page);
  await cdp.send('Network.enable');
  cdp.on('Network.loadingFinished', (e) => { wire += e.encodedDataLength; });
  await page.goto(srv.url, { waitUntil: 'networkidle' });
  const first = wire;
  const h = await page.evaluate(() => document.documentElement.scrollHeight);
  for (let y = 0; y <= h; y += 400) { await page.evaluate((v) => scrollTo(0, v), y); await page.waitForTimeout(60); }
  await page.waitForLoadState('networkidle');
  numbers.sizes.firstLoadKB = +kb(first); numbers.sizes.wholePageKB = +kb(wire);
  record('size: first load (above the fold) <= 300 KB transferred', first <= BUDGET.firstLoadKB * 1024, `${kb(first)} KB`);
  record('size: whole page, scrolled to the end, no videos <= 1.2 MB', wire <= BUDGET.wholePageKB * 1024, `${kb(wire)} KB`);
  await ctx.close();
}

// ------------------------------------------------------------------ jump
// "Try the demo" (and /#try-demo) must end with the Docker command near the top of the screen,
// on a phone and on a desktop. A wrong placeholder height for the lazy pictures once put it ~1100px too far down.
if (only.includes('jump')) {
  for (const [label, vp, mobile] of [['390px', { width: 390, height: 844 }, true], ['1440px', { width: 1440, height: 900 }, false]]) {
    for (const how of ['tap the link', 'load /#try-demo']) {
      const ctx = await browser.newContext({ viewport: vp, isMobile: mobile, hasTouch: mobile });
      const page = await ctx.newPage();
      let top = NaN;
      try {
        if (how === 'tap the link') {
          await page.goto(srv.url, { waitUntil: 'load' });
          await page.locator('a.btn-main[href="#try-demo"]').first().click();
        } else {
          await page.goto(srv.url + '#try-demo', { waitUntil: 'load' });
        }
        let last = null, still = 0;
        for (let i = 0; i < 60 && still < 8; i++) {
          await page.waitForTimeout(100);
          const t = await page.evaluate(() => document.querySelector('#try-demo').getBoundingClientRect().top);
          still = last !== null && Math.abs(t - last) < 0.5 ? still + 1 : 0;
          last = t;
        }
        top = last;
      } catch (e) { /* top stays NaN and fails below */ }
      record(`Try the demo lands on the command at ${label} (${how})`, top >= 0 && top <= 200, `top ${Math.round(top)}px`);
      await ctx.close();
    }
  }
}

await browser.close();

// ------------------------------------------------------------------ Lighthouse
if (only.includes('lighthouse')) {
  const { default: lighthouse } = await import('lighthouse');
  const lhSrv = await serve(dir, { lighthouseCsp: true });
  const chromeLauncher = await import('chrome-launcher');
  const chrome = await chromeLauncher.launch({
    chromePath,
    chromeFlags: ['--headless=new', '--disable-gpu', '--no-first-run', ...(process.env.CI ? ['--no-sandbox'] : [])],
  });
  const med = (a) => [...a].sort((x, y) => x - y)[Math.floor(a.length / 2)];
  try {
    const rows = [];
    for (let i = 0; i < runs; i++) {
      const r = await lighthouse(lhSrv.url, { port: chrome.port, output: 'json', logLevel: 'error', formFactor: 'mobile', screenEmulation: { mobile: true, width: 412, height: 823, deviceScaleFactor: 1.75, disabled: false }, onlyCategories: ['performance', 'accessibility', 'best-practices', 'seo'] });
      const l = r.lhr;
      if (l.runtimeError) throw new Error('Lighthouse: ' + l.runtimeError.message);
      const a = l.audits;
      const row = {
        perf: Math.round(l.categories.performance.score * 100), a11y: Math.round(l.categories.accessibility.score * 100),
        bp: Math.round(l.categories['best-practices'].score * 100), seo: Math.round(l.categories.seo.score * 100),
        lcp: a['largest-contentful-paint'].numericValue, cls: a['cumulative-layout-shift'].numericValue, tbt: a['total-blocking-time'].numericValue,
        transfer: a['total-byte-weight'].numericValue,
      };
      if (i === 0) {
        const failed = Object.values(a).filter((x) => x.score !== null && x.score < 1 && x.scoreDisplayMode === 'binary');
        if (failed.length) console.log('      audits not passed: ' + failed.map((x) => x.id).join(', '));
      }
      rows.push(row);
      console.log(`      run ${i + 1}: perf ${row.perf}, a11y ${row.a11y}, best practices ${row.bp}, seo ${row.seo}, LCP ${(row.lcp / 1000).toFixed(2)} s, CLS ${row.cls.toFixed(3)}, TBT ${Math.round(row.tbt)} ms, ${(row.transfer / 1024).toFixed(0)} KB`);
    }
    const m = Object.fromEntries(Object.keys(rows[0]).map((k) => [k, med(rows.map((r) => r[k]))]));
    numbers.lighthouse = { runs: rows, median: m };
    record(`Lighthouse mobile (median of ${runs}): performance >= 95`, m.perf >= BUDGET.perf, String(m.perf));
    record(`Lighthouse mobile: accessibility = 100`, m.a11y >= BUDGET.a11y, String(m.a11y));
    record(`Lighthouse mobile: best practices >= 95`, m.bp >= BUDGET.bp, String(m.bp));
    record(`Lighthouse mobile: SEO >= 95`, m.seo >= BUDGET.seo, String(m.seo));
    record(`Lighthouse mobile: LCP <= 2.0 s`, m.lcp <= BUDGET.lcpMs, `${(m.lcp / 1000).toFixed(2)} s`);
    record(`Lighthouse mobile: CLS <= 0.05`, m.cls <= BUDGET.cls, m.cls.toFixed(3));
    record(`Lighthouse mobile: TBT <= 100 ms`, m.tbt <= BUDGET.tbtMs, `${Math.round(m.tbt)} ms`);
  } catch (e) {
    record('Lighthouse ran', false, String(e && e.message || e));
  } finally {
    await chrome.kill();
    await lhSrv.close();
  }
}

await srv.close();
const failed = results.filter((r) => !r.ok);
console.log(`\n${results.length - failed.length} passed, ${failed.length} failed (${path.relative(process.cwd(), dir) || dir})`);
if (jsonOut) fs.writeFileSync(jsonOut, JSON.stringify({ results, numbers }, null, 2));
process.exit(failed.length ? 1 : results.length === 0 ? 2 : 0);
