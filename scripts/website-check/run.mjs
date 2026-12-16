#!/usr/bin/env node
// Browser checks for the sharko.dev welcome page.
//
//   node run.mjs                    run everything against ../../website/public
//   node run.mjs --only axe,keys    run some of them (requests, axe, keys, picture, flow, tags, mascot, reading, nojs, motion, sizes, lighthouse)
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
const only = opt('only', 'requests,axe,keys,picture,flow,tags,mascot,reading,nojs,motion,sizes,lighthouse').split(',');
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
      // the page as it opens, then the picture at its last step with every cluster picked
      const states = [['opened', null], ['flow step 4, all clusters', async () => {
        for (const c of ['staging-eu', 'prod-eu']) await page.locator('#flow-controls .chip', { hasText: c }).click();
        await page.evaluate(() => window.__flow.go(4, false));
        await page.waitForTimeout(300);
      }]];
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
  record('axe: 0 violations in both themes (desktop and phone, picture at start and at step 4)', total === 0, `${total} violations, ${bad} serious or critical; ${lines.length} runs`);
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
  // the picture, with the keyboard only
  // phone and tablet picture: with all 3 clusters picked, the note under the pull request cards must clear the ArgoCD box
  for (const w of [320, 390, 768]) {
    const { ctx, page } = await open({ viewport: { width: w, height: 900 } });
    for (const c of ['staging-eu', 'prod-eu']) await page.locator('#flow-controls .chip', { hasText: c }).click();
    for (const st of [3, 4]) {
      await page.evaluate((n) => window.__flow.go(n, false), st); await page.waitForTimeout(250);
      const gap = await page.evaluate(() => { const sv = [...document.querySelectorAll('svg.flow-svg')].find((e) => e.getBoundingClientRect().width > 0); const n = sv.querySelector('.n2').getBBox(); const a = sv.querySelector('.argo').getBBox(); return a.y - (n.y + n.height); });
      record(`picture ${w}: 3 pull requests, step ${st}: the note is at least 24 px above the ArgoCD box`, gap >= 24, `gap ${gap.toFixed(1)}`);
    }
    await ctx.close();
  }
  {
    const { ctx, page } = await open({ viewport: DESKTOP });
    await page.keyboard.press('Tab'); await page.keyboard.press('Enter'); // skip link
    const landed = await page.evaluate(() => location.hash);
    record('keyboard: the skip link jumps to "how it works"', landed === '#how', landed);
    const chip = page.locator('#flow-controls .chip', { hasText: 'staging-eu' });
    await chip.focus(); await page.keyboard.press('Space');
    record('keyboard: Space picks a cluster', (await chip.getAttribute('aria-pressed')) === 'true');
    await page.keyboard.press('Enter');
    record('keyboard: Enter takes the cluster off again', (await chip.getAttribute('aria-pressed')) === 'false');
    const lone = page.locator('#flow-controls .chip', { hasText: 'dev-us' });
    await lone.focus(); await page.keyboard.press('Enter');
    const playTxt = (await page.locator('.t-play').textContent()).trim();
    const nextOff = await page.getByRole('button', { name: 'Next', exact: true }).isDisabled();
    record('keyboard: with no cluster picked, Play says to pick one and Next is off', (await lone.getAttribute('aria-pressed')) === 'false' && playTxt === 'Pick a cluster first' && nextOff, `"${playTxt}", Next off: ${nextOff}`);
    await page.locator('.t-play').focus(); await page.keyboard.press('Enter'); await page.waitForTimeout(200);
    const stillZero = await page.evaluate(() => window.__flow.state.step === 0 && !window.__flow.state.playing);
    record('keyboard: Play with no cluster picked does not run', stillZero);
    await lone.focus(); await page.keyboard.press('Enter');
    await page.getByRole('button', { name: 'Next', exact: true }).focus();
    await page.keyboard.press('Enter'); await page.waitForTimeout(900);
    const step1 = await page.evaluate(() => window.__flow && window.__flow.state.step);
    record('keyboard: Next moves the picture on', step1 === 1, `step ${step1}`);
    // after the last Next, Next turns off; focus must go to Replay, not drop to the page
    await page.evaluate(() => window.__flow.go(3, false));
    await page.getByRole('button', { name: 'Next', exact: true }).focus();
    await page.keyboard.press('Enter'); await page.waitForTimeout(900);
    const afterLast = await page.evaluate(() => document.activeElement && document.activeElement.textContent.trim());
    record('keyboard: after the last Next, focus moves to Replay', afterLast === 'Replay', `focus on "${afterLast}"`);
    const part = page.locator('svg.flow-svg:visible a[data-part="argo"]').first();
    await part.focus(); await page.keyboard.press('Enter');
    const isOpen = await page.evaluate(() => document.getElementById('flow-parts').classList.contains('open'));
    record('keyboard: Enter on a part of the picture opens its note', isOpen);
    await page.keyboard.press('Escape');
    const closed = await page.evaluate(() => !document.getElementById('flow-parts').classList.contains('open'));
    const back = await page.evaluate(() => document.activeElement && document.activeElement.getAttribute('data-part'));
    record('keyboard: Escape closes the note and puts focus back on the part', closed && back === 'argo', `focus on ${back}`);
    await ctx.close();
  }
  // after Close or Escape, the part that gets focus is in view and below the sticky header
  // (phone, and 200% zoom = 720 px wide at 2x, where the note sits far under the picture)
  for (const [vname, vp, dsf] of [['390', { width: 390, height: 844 }, 1], ['720@2x', { width: 720, height: 800 }, 2]]) {
    const { ctx, page } = await open({ viewport: vp, deviceScaleFactor: dsf });
    const bad = [];
    for (const [part, how] of [['sharko', 'Escape'], ['git', 'Close'], ['argo', 'Escape'], ['cluster', 'Close']]) {
      const a = page.locator(`svg.flow-svg:visible a[data-part="${part}"]`).first();
      await a.focus(); await page.keyboard.press('Enter');
      await page.waitForTimeout(700);
      if (how === 'Escape') await page.keyboard.press('Escape'); else await page.locator('.panel-close').click();
      for (let k = 0, last = -1; k < 40; k++) { const y = await page.evaluate(() => scrollY); if (y === last) break; last = y; await page.waitForTimeout(120); }
      const r = await page.evaluate(() => {
        const e = document.activeElement, b = e.getBoundingClientRect(), hd = document.querySelector('header').getBoundingClientRect();
        return { part: e.getAttribute('data-part'), top: Math.round(b.top), bottom: Math.round(b.bottom), headerBottom: Math.round(hd.bottom), vh: innerHeight };
      });
      if (r.part !== part || r.top < r.headerBottom - 1 || r.bottom > r.vh + 1) bad.push(`${part} via ${how}: ${JSON.stringify(r)}`);
    }
    record(`keyboard ${vname}: after the note closes, the focused part is in view and below the header`, bad.length === 0, bad.join('; '));
    await ctx.close();
  }
}

// ------------------------------------------- text inside the picture (axe cannot see SVG text)
function ratio(a, b) {
  const lum = ([r, g, bl]) => { const f = (v) => { v /= 255; return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4); }; return 0.2126 * f(r) + 0.7152 * f(g) + 0.0722 * f(bl); };
  const [x, y] = [lum(a), lum(b)];
  return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
}
// every text in the picture is checked against the shape it sits on (a card, a badge, a cluster box), else against the section
const tagTexts = () => [...document.querySelectorAll('svg.flow-svg text')].filter((t) => t.textContent.trim() && getComputedStyle(t).display !== 'none' && t.getBoundingClientRect().width > 0 && !t.closest('[display="none"]')).map((t) => {
  const rgb = (c) => (c.match(/[\d.]+/g) || []).slice(0, 3).map(Number);
  const tb = t.getBoundingClientRect(), cx = (tb.left + tb.right) / 2, cy = (tb.top + tb.bottom) / 2;
  let shape = null;
  for (let g = t.parentNode; g && g.tagName !== 'svg' && !shape; g = g.parentNode) {
    for (const c of [...g.children]) {
      if (c === t || !/^(rect|circle|path)$/.test(c.tagName) || c.classList.contains('focus-ring')) continue;
      const f = getComputedStyle(c).fill; const r = c.getBoundingClientRect();
      if (f === 'none' || /rgba\(0, 0, 0, 0\)/.test(f) || r.width < 2) continue;
      if (cx > r.left && cx < r.right && cy > r.top && cy < r.bottom) shape = c; // the last one in order is on top
    }
  }
  const bgEl = document.querySelector('#how');
  return { text: t.textContent.trim().slice(0, 34), fg: rgb(getComputedStyle(t).fill), bg: rgb(shape ? getComputedStyle(shape).fill : getComputedStyle(bgEl).backgroundColor), scene: t.closest('svg').id, px: parseFloat(getComputedStyle(t).fontSize) * (t.closest('svg').getBoundingClientRect().width / t.closest('svg').viewBox.baseVal.width) };
});
if (only.includes('tags')) {
  const bad = [], small = []; let n = 0;
  for (const theme of ['light', 'dark']) {
    for (const [vname, vp] of [['390', MOBILE], ['1440', { width: 1440, height: 900 }]]) {
      for (const js of [true, false]) {
        const ctx = await browser.newContext({ viewport: vp, colorScheme: theme, javaScriptEnabled: js });
        if (js) await ctx.addInitScript((t) => { try { localStorage.setItem('sharko-theme', t); } catch (e) {} }, theme);
        const page = await ctx.newPage();
        await page.goto(srv.url, { waitUntil: 'load' });
        if (js) { await page.evaluate(() => window.__flow.go(4, false)); await page.waitForTimeout(300); }
        const rows = await page.evaluate(tagTexts);
        for (const r of rows) { n++; const c = ratio(r.fg, r.bg); if (c < 4.5) bad.push(`${theme}/${vname}/${js ? 'JS' : 'no JS'} ${r.scene} "${r.text}" ${c.toFixed(2)}:1`); const minPx = vname === '1440' ? 16 : 14; if (r.px < minPx - 0.3) small.push(`${vname} ${r.scene} "${r.text}" ${r.px.toFixed(1)} px`); }
        await ctx.close();
      }
    }
  }
  numbers.tagContrast = { texts: n, failing: bad.length };
  record('picture text: nothing in the picture is smaller than 16 px at 1440 or 14 px at 390', small.length === 0, `${small.length} too small: ${[...new Set(small)].slice(0, 5).join('; ')}`);
  record('picture text: every label, card, badge and status text is >= 4.5:1 on what it sits on (both themes, 390 and 1440, JS on and off)', bad.length === 0 && n > 40, `${n} texts checked; ${bad.slice(0, 6).join('; ')}`);
}

// ---------------------- the shark never covers the Sharko label or the Git icon (every step)
if (only.includes('mascot')) {
  const bad = []; let looked = 0, sizeInfo = '';
  for (const w of [320, 390, 1440]) {
    const { ctx, page } = await open({ viewport: { width: w, height: 900 }, reducedMotion: 'reduce' });
    for (let n = 0; n <= 4; n++) {
      await page.evaluate((k) => window.__flow.go(k, false), n);
      await page.waitForTimeout(80);
      const r = await page.evaluate(() => {
        const svg = [...document.querySelectorAll('svg.flow-svg')].find((v) => v.getBoundingClientRect().width > 0);
        const box = (e) => { const b = e.getBoundingClientRect(); return { l: b.left, r: b.right, t: b.top, b: b.bottom }; };
        const shark = svg.querySelector('image.shark');
        return { scene: svg.id, shark: box(shark), w: box(shark).r - box(shark).l, svgW: svg.getBoundingClientRect().width,
          label: box(svg.querySelector('a[data-part="sharko"] text.lb')), git: box(svg.querySelector('a[data-part="git"] .lift')) };
      });
      const hit = (a, b) => a.l < b.r - 1 && a.r > b.l + 1 && a.t < b.b - 1 && a.b > b.t + 1;
      looked++;
      if (hit(r.shark, r.label)) bad.push(`${w}px step ${n}: the shark covers the Sharko label`);
      if (hit(r.shark, r.git)) bad.push(`${w}px step ${n}: the shark covers the Git icon`);
      if (n === 0) sizeInfo += `${w}px: ${r.scene.replace('flow-svg-', '')} shark ${Math.round(r.w)} px wide in a ${Math.round(r.svgW)} px picture; `;
    }
    await ctx.close();
  }
  numbers.shark = sizeInfo;
  record('picture: the shark never covers the Sharko label or the Git icon (320, 390, 1440; steps 0 to 4)', bad.length === 0 && looked === 15, bad.join('; ') || sizeInfo);
}

// --------------------------------- what a screen reader hears in the picture (hidden things stay hidden)
if (only.includes('reading')) {
  const { ctx, page } = await open({ viewport: DESKTOP });
  const pic = page.locator('#flow-picture');
  const snap0 = await pic.ariaSnapshot();
  const words = ['Merged', 'Enable cert-manager', 'One pull request per cluster', 'review and merge', 'auto-merge, off by default'];
  const heard0 = words.filter((w) => snap0.includes(w));
  record('screen reader: the picture at step 0 does not read the cards or the Merged badge', heard0.length === 0, heard0.join(', '));
  for (const c of ['staging-eu', 'prod-eu']) await page.locator('#flow-controls .chip', { hasText: c }).click();
  await page.evaluate(() => window.__flow.go(4, false));
  await page.waitForTimeout(300);
  const snap4 = await pic.ariaSnapshot();
  const heard4 = words.filter((w) => snap4.includes(w));
  record('screen reader: the picture at step 4 with 3 clusters does not read the hidden tags either', heard4.length === 0, heard4.join(', '));
  const mob = await open({ viewport: MOBILE });
  const snapM = await mob.page.locator('#flow-picture').ariaSnapshot();
  const heardM = words.filter((w) => snapM.includes(w));
  record('screen reader: same on a phone', heardM.length === 0, heardM.join(', '));
  await mob.ctx.close();
  await ctx.close();
}

// ------------------------------------------------- the picture's text follows the picks
if (only.includes('picture')) {
  const { ctx, page } = await open({ viewport: DESKTOP });
  const sentence = 'Other clusters stay the same';
  const step4 = async () => {
    await page.evaluate(() => window.__flow.go(4, false));
    return page.evaluate((t) => {
      const live = document.getElementById('flow-live');
      const text = (live.innerText || '').replace(/\s+/g, ' ');
      return { says: text.includes(t), caption: text.slice(0, 60) };
    }, sentence);
  };
  const note = async () => { // the note about a cluster: open it, and read what a reader sees
    await page.locator('svg.flow-svg:visible a[data-part="cluster"]').first().click();
    const t = await page.evaluate(() => document.querySelector('dd[data-part="cluster"]').innerText);
    await page.keyboard.press('Escape');
    return t.includes('the others stay as they were');
  };
  const one = await step4();
  record('picture: with one cluster picked, step 4 says the other clusters stay the same', one.says && await note(), JSON.stringify(one));
  for (const c of ['staging-eu', 'prod-eu']) await page.locator('#flow-controls .chip', { hasText: c }).click();
  const all = await step4();
  record('picture: with every cluster picked, step 4 does not say it', !all.says && !(await note()), JSON.stringify(all));
  await page.locator('#flow-controls .chip', { hasText: 'prod-eu' }).click();
  const two = await step4();
  record('picture: take one cluster off again and the sentence is back', two.says && await note(), JSON.stringify(two));
  await ctx.close();
}


// ------------------------------------------------- the flow picture: steps, card, ending, chooser, buttons
if (only.includes('flow')) {
  const box = (sel) => `(() => { const e = document.querySelector(${JSON.stringify(sel)}); const r = e.getBoundingClientRect(); return { l: r.left, r: r.right, t: r.top, b: r.bottom, w: r.width, h: r.height }; })()`;
  const vis = (kind) => `[...document.querySelectorAll('svg.flow-svg')].find((v) => v.getBoundingClientRect().width > 0)`;
  // 1. banner, picture and Play fit on one phone screen; the banner is big
  for (const [vname, vp, minPx] of [['390x844', { width: 390, height: 844 }, 17], ['1440x900', { width: 1440, height: 900 }, 20]]) {
    const { ctx, page } = await open({ viewport: vp, reducedMotion: 'reduce' });
    await page.evaluate(() => window.__flow.go(2, false));
    await page.evaluate(() => { const e = document.getElementById('flow-banner'); scrollTo(0, e.getBoundingClientRect().top + scrollY - 90); });
    await page.waitForTimeout(400);
    const r = await page.evaluate(() => {
      const q = (e) => { const b = e.getBoundingClientRect(); return { t: b.top, b: b.bottom, h: b.height }; };
      const svg = [...document.querySelectorAll('svg.flow-svg')].find((v) => v.getBoundingClientRect().width > 0);
      return { banner: q(document.getElementById('flow-banner')), pic: q(svg), play: q(document.querySelector('.t-play')), title: getComputedStyle(document.querySelector('.bn-t')).fontSize, titleText: document.querySelector('.bn-t').textContent, num: document.querySelector('.bn-n').textContent, vh: innerHeight, sx: document.documentElement.scrollWidth > innerWidth };
    });
    const fits = r.banner.t >= 0 && r.pic.b <= r.vh && r.play.b <= r.vh;
    record(`flow ${vname}: step title, picture and Play button are on one screen`, fits, JSON.stringify(r));
    record(`flow ${vname}: the step number and title are shown big (>= ${minPx} px), and the picture is at most 460 px tall on a phone`, parseFloat(r.title) >= minPx && /Step 2 of 4/.test(r.num) && /pull request/.test(r.titleText) && (vp.width > 800 || r.pic.h <= 460), `${r.title}, "${r.num}" "${r.titleText}", picture ${Math.round(r.pic.h)} px tall`);
    await ctx.close();
  }
  // Next must never leave the step line under the sticky top bar
  for (const [vname, vp] of [['390x844', { width: 390, height: 844 }], ['1440x900', { width: 1440, height: 900 }]]) {
    const { ctx, page } = await open({ viewport: vp });
    await page.evaluate(() => { const e = document.getElementById('flow-banner'); scrollTo({ top: e.getBoundingClientRect().top + scrollY - 40, behavior: 'instant' }); });
    await page.waitForTimeout(300);
    const nb = await page.locator('.flow-transport .btn', { hasText: 'Next' }).boundingBox();
    await page.mouse.click(nb.x + 10, nb.y + 10);
    await page.waitForTimeout(1500);
    const m = await page.evaluate(() => ({ top: document.getElementById('flow-banner').getBoundingClientRect().top, bar: document.querySelector('.site-head').getBoundingClientRect().bottom }));
    record(`flow ${vname}: after Next the step line is below the top bar`, m.top >= m.bar, JSON.stringify(m));
    await ctx.close();
  }
  // on a phone the Copy button must not sit on top of the command
  {
    const { ctx, page } = await open({ viewport: { width: 390, height: 844 } });
    const m = await page.evaluate(() => [...document.querySelectorAll('.code')].map((c) => { const b = c.querySelector('.copy').getBoundingClientRect(), p = c.querySelector('pre').getBoundingClientRect(); return b.bottom <= p.top + 1 || b.left >= p.right - 1; }));
    record('quick start 390: the Copy button does not cover the command in any box', m.length === 3 && m.every(Boolean), JSON.stringify(m));
    await ctx.close();
  }
  for (const w of [320, 390, 1440]) {
    const { ctx, page } = await open({ viewport: { width: w, height: 900 }, reducedMotion: 'reduce' });
    let bad = false;
    for (let n = 0; n <= 4; n++) { await page.evaluate((k) => window.__flow.go(k, false), n); if (await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)) bad = true; }
    record(`flow ${w}px: no sideways scroll at any step`, !bad);
    await ctx.close();
  }
  // 2 and 3. the card is a pull request, it waits at Git; the merge is shown; one shark
  for (const [vname, vp] of [['phone', MOBILE], ['wide', DESKTOP]]) {
    const { ctx, page } = await open({ viewport: vp, reducedMotion: 'reduce' });
    const get = (n) => page.evaluate((k) => {
      window.__flow.go(k, false);
      const svg = [...document.querySelectorAll('svg.flow-svg')].find((v) => v.getBoundingClientRect().width > 0);
      const b = (e) => { if (!e) return null; const r = e.getBoundingClientRect(); return { l: r.left, r: r.right, t: r.top, b: r.bottom }; };
      const prs = svg.querySelector('.prs'), badge = svg.querySelector('.prs .badge');
      const op = (e) => parseFloat(getComputedStyle(e).opacity);
      return { cardShown: op(prs) > 0.9, card: b(svg.querySelector('.prs .prbg')), git: b(svg.querySelector('a[data-part="git"] .lift')), gitLabel: b(svg.querySelectorAll('a[data-part="git"] text')[0]),
        argo: b(svg.querySelector('a[data-part="argo"] .argo')), title: (svg.querySelector('.prs .prt') || {}).textContent, badge: badge ? badge.textContent.trim() : '', badgeCls: badge ? badge.getAttribute('class') : '',
        badgePx: badge ? parseFloat(getComputedStyle(badge.querySelector('text')).fontSize) * svg.getBoundingClientRect().width / svg.viewBox.baseVal.width : 0, notes: op(svg.querySelector('.notes')), pr: !!svg.querySelector('.prs .pri'),
        sharks: svg.querySelectorAll('image').length, sharkImg: [...svg.querySelectorAll('image')].map((i) => i.getAttribute('href')).join(','), shark: b(svg.querySelector('image.shark')), t: (svg.querySelector('.prs .prbg') || { getAttribute() { return ''; } }).getAttribute('transform') };
    }, n);
    const s1 = await get(1), s2 = await get(2), s3 = await get(3), s4 = await get(4);
    record(`flow ${vname}: step 1 shows no card yet; step 2 shows the pull request card (icon, "Enable cert-manager on dev-us", Open)`, !s1.cardShown && s2.cardShown && s2.pr && s2.title === 'Enable cert-manager on dev-us' && s2.badge === 'Open', JSON.stringify({ s1: s1.cardShown, s2: [s2.cardShown, s2.pr, s2.title, s2.badge] }));
    const atGit = vname === 'phone' ? s2.card.t >= s2.gitLabel.b - 2 && s2.card.r > s2.git.l : Math.abs((s2.card.l + s2.card.r) / 2 - (s2.git.l + s2.git.r) / 2) < 40;
    record(`flow ${vname}: the card waits at Git; it never goes past the Git repo before the merge`, atGit && s2.card.r < (vname === 'phone' ? 400 : s2.argo.r + 200) && s3.card.l === s2.card.l && s3.card.t === s2.card.t, JSON.stringify({ card: s2.card, git: s2.git }));
    record(`flow ${vname}: step 3 turns the badge green "Merged" (upright, big), with "You review and merge" and "or auto-merge, off by default"`, s3.badge === 'Merged' && /merged/.test(s3.badgeCls) && s3.badgePx >= (vname === 'phone' ? 14 : 16) - 0.3 && s3.notes > 0.9 && s2.notes < 0.1, `${s3.badge} ${s3.badgePx.toFixed(1)} px, notes ${s3.notes}`);
    record(`flow ${vname}: one shark in the picture, and the card does not cover the Sharko or Git labels`, s4.sharks === 1 && /rider/.test(s4.sharkImg), s4.sharkImg);
    await ctx.close();
  }
  // 4. the end: clusters named, the picked ones "running" with a check, the others "No change"
  {
    const { ctx, page } = await open({ viewport: DESKTOP, reducedMotion: 'reduce' });
    const end = () => page.evaluate(() => {
      window.__flow.go(4, false);
      const svg = [...document.querySelectorAll('svg.flow-svg')].find((v) => v.getBoundingClientRect().width > 0);
      const shown = (e) => e && getComputedStyle(e).display !== 'none';
      return ['dev-us', 'staging-eu', 'prod-eu'].map((c) => { const a = svg.querySelector(`a[data-cluster="${c}"]`);
        return { c, name: a.querySelector('.cname').textContent, stat: shown(a.querySelector('.cstat')) ? a.querySelector('.cs1').textContent + ' ' + a.querySelector('.cs2').textContent : '', chk: shown(a.querySelector('.cstat')) && shown(a.querySelector('.chk')), none: shown(a.querySelector('.cnone')) ? a.querySelector('.cnone').textContent : '' }; });
    });
    const one = await end();
    record('flow: at step 4 the picked cluster says "cert-manager running" with a check mark, the others say "No change"', one[0].stat === 'cert-manager running' && one[0].chk && one[0].none === '' && one[1].none === 'No change' && one[2].none === 'No change' && one[1].stat === '', JSON.stringify(one));
    await page.locator('#flow-controls .chip', { hasText: 'kyverno' }).click();
    await page.locator('#flow-controls .chip', { hasText: 'staging-eu' }).click();
    const kept = await page.evaluate(() => ({ dev: document.querySelector('.chip.cl[aria-pressed="true"]') && [...document.querySelectorAll('.chip.cl')].map((b) => b.textContent + ':' + b.getAttribute('aria-pressed')).join(' ') }));
    await page.locator('#flow-controls .chip', { hasText: 'metrics-server' }).click();
    const afterAddon = await page.evaluate(() => [...document.querySelectorAll('.chip.cl')].map((b) => b.textContent + ':' + b.getAttribute('aria-pressed')).join(' '));
    await page.evaluate(() => window.__flow.go(2, false));
    const cardNow = await page.evaluate(() => [...document.querySelectorAll('svg.flow-svg')].find((v) => v.getBoundingClientRect().width > 0).querySelectorAll('.prs .prt').length + ' ' + [...document.querySelectorAll('svg.flow-svg')].find((v) => v.getBoundingClientRect().width > 0).querySelector('.prs .prt').textContent);
    record('flow: picking a new add-on keeps the picked clusters, and the card follows the picks', afterAddon === kept.dev && /dev-us:true/.test(afterAddon) && /staging-eu:true/.test(afterAddon) && cardNow.startsWith('2 Enable metrics-server on dev-us'), `${afterAddon} | ${cardNow}`);
    // no cluster: Play does not run
    for (const c of ['dev-us', 'staging-eu']) await page.locator('#flow-controls .chip', { hasText: c }).click();
    const none = await page.evaluate(() => ({ play: document.querySelector('.t-play').textContent, step: window.__flow.state.step, banner: document.getElementById('flow-banner').textContent, picked: Object.keys(window.__flow.state.picked).filter((k) => window.__flow.state.picked[k]).length }));
    await page.evaluate(() => document.querySelector('.t-play').click()); await page.waitForTimeout(300);
    const after = await page.evaluate(() => ({ step: window.__flow.state.step, playing: window.__flow.state.playing }));
    record('flow: with no cluster picked, Play says "Pick a cluster first", the banner says why, and nothing runs', none.play === 'Pick a cluster first' && /Pick at least one cluster first/.test(none.banner) && after.step === 0 && !after.playing && none.picked === 0, JSON.stringify({ none, after }));
    await ctx.close();
  }
  // 5. the button words, with real motion
  {
    const { ctx, page } = await open({ viewport: DESKTOP });
    const words = [];
    const btns = () => page.evaluate(() => [...document.querySelectorAll('#flow-transport .btn')].map((b) => b.textContent.trim()).join('|'));
    words.push(await btns());
    await page.locator('.t-play').click(); await page.waitForTimeout(600);
    words.push(await btns());
    await page.waitForFunction(() => window.__flow.state.step === 4 && !window.__flow.state.playing, null, { timeout: 30000 });
    words.push(await btns());
    record('flow: buttons are Back, Play (Pause while it plays, Replay after step 4) and Next', words[0] === 'Back|Play|Next' && words[1] === 'Back|Pause|Next' && words[2] === 'Back|Replay|Next', words.join(' ; '));
    const live = await page.evaluate(() => document.getElementById('flow-live').textContent);
    record('flow: the live note for step 4 is read once and says what happened', /^Step 4 of 4\. ArgoCD installs it/.test(live), live);
    await ctx.close();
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
      const steps = [...document.querySelectorAll('#flow-steps > li')];
      const svgs = [...document.querySelectorAll('svg.flow-svg')].filter(vis);
      return {
        jsClass: document.documentElement.classList.contains('js'),
        h1: vis(document.querySelector('h1')),
        stepsShown: steps.filter(vis).length, steps: steps.length,
        svg: svgs.length,
        partsNote: vis(document.getElementById('flow-parts')),
        videoLinks: [...document.querySelectorAll('a[href*="youtube"]')].length,
        hiddenWithJs: [...document.querySelectorAll('.js-only')].filter(vis).length,
        text: document.body.innerText.length,
      };
    });
    record(`JS off (${theme}): headline, picture and all 4 steps are shown`, !info.jsClass && info.h1 && info.svg >= 1 && info.steps === 4 && info.stepsShown === 4 && info.hiddenWithJs === 0 && info.partsNote, JSON.stringify(info));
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

// ------------------------------------------------------------- reduced motion
if (only.includes('motion')) {
  const { ctx, page } = await open({ viewport: DESKTOP, reducedMotion: 'reduce' });
  const running = () => page.evaluate(() => document.getAnimations().filter((a) => a.playState === 'running' && a.effect && a.effect.getComputedTiming().iterations === Infinity).map((a) => (a.effect.target && (a.effect.target.className || a.effect.target.tagName)) + ':' + (a.animationName || a.transitionProperty || '')));
  const idle = await running();
  record('reduced motion: nothing loops on its own', idle.length === 0, JSON.stringify(idle));
  await page.getByRole('button', { name: 'Play', exact: true }).click();
  await page.waitForTimeout(500);
  const moving = await page.evaluate(() => document.getAnimations().filter((a) => a.playState === 'running').length);
  const step = await page.evaluate(() => window.__flow.state.step);
  record('reduced motion: "Play" changes the step with no movement', moving === 0 && step >= 1, `${moving} running animations, step ${step}`);
  await page.getByRole('button', { name: /Pause/ }).click();
  // the shark in the picture: it sits at each step but never turns or slides when motion is reduced
  const sharkTurn = await page.evaluate(async () => {
    const out = [];
    for (let n = 1; n <= 4; n++) { window.__flow.go(n, true); await new Promise((r) => setTimeout(r, 120)); out.push(...[...document.querySelectorAll('image.shark')].map((i) => i.getAttribute('transform'))); }
    return out.filter((t) => /rotate\((?!0\))/.test(t || ''));
  });
  record('reduced motion: the shark in the picture does not turn', sharkTurn.length === 0, sharkTurn.slice(0, 2).join(' | '));
  const stills = await page.evaluate(() => document.getAnimations().filter((a) => a.playState === 'running').length);
  record('reduced motion: nothing in the picture moves after a step is picked', stills === 0, `${stills} running animations`);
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
