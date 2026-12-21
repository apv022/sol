// The patterns page (patterns.html): live examples of the Ares-derived patterns in kit.css, with
// their source shown as code. A small fake player drives the now bar, aside and immersive view.
import { applySettings, choose, bindChoice, bindRange, artColor, setArtColor, swipeable, toast } from './kit.js';

const $ = (id) => document.getElementById(id);
const phone = () => matchMedia('(max-width: 760px)').matches;
const shell = document.querySelector('sol-app-shell');
const hash = () => shell.setCurrent(location.hash || '#settings');
addEventListener('hashchange', hash); hash();

// ---- colour scheme ----
const scheme = $('scheme');
function setScheme(v) {
  applySettings({ scheme: v });
  for (const b of scheme.querySelectorAll('button')) b.setAttribute('aria-pressed', String(b.dataset.v === v));
}
scheme.addEventListener('click', (e) => { const b = e.target.closest('button'); if (b) setScheme(b.dataset.v); });
const q = new URLSearchParams(location.search);
setScheme(q.get('scheme') || 'auto');

// ---- examples come from the templates; the code blocks show this file's own source ----
for (const host of document.querySelectorAll('[data-from]')) host.append($(host.dataset.from).content.cloneNode(true));
function dedent(text) {
  const lines = text.replace(/^\n+|\s+$/g, '').split('\n');
  const pad = Math.min(...lines.filter((l) => l.trim()).map((l) => l.match(/^ */)[0].length));
  return lines.map((l) => l.slice(pad)).join('\n');
}
fetch(location.pathname).then((r) => r.text()).then((src) => {
  const doc = new DOMParser().parseFromString(src, 'text/html'); // inert: no custom elements run here
  for (const code of document.querySelectorAll('code[data-code]')) {
    const node = doc.getElementById(code.dataset.code);
    if (node) code.textContent = dedent(node.tagName === 'TEMPLATE' ? node.innerHTML : node.outerHTML);
  }
}).catch(() => {});

// ---- sample pictures, drawn here so the page needs no files (data: URLs are same-origin) ----
function cover(a, b, c) {
  const cv = document.createElement('canvas'); cv.width = cv.height = 240;
  const g = cv.getContext('2d');
  const bg = g.createLinearGradient(0, 0, 240, 240); bg.addColorStop(0, a); bg.addColorStop(1, b);
  g.fillStyle = bg; g.fillRect(0, 0, 240, 240);
  for (const [x, y, r, col] of [[80, 80, 70, c], [150, 70, 50, a], [170, 170, 60, c]]) {
    const rg = g.createRadialGradient(x, y, 0, x, y, r); rg.addColorStop(0, col); rg.addColorStop(1, 'transparent');
    g.globalAlpha = .55; g.fillStyle = rg; g.fillRect(0, 0, 240, 240);
  }
  return cv.toDataURL('image/png');
}
const items = [
  { title: 'Low Tide', sub: 'Ember Lines', dur: 214, art: cover('#a8341a', '#f2a33a', '#ffb070') },
  { title: 'Saltwater Static', sub: 'Glass Harbor', dur: 187, art: cover('#5fd4e0', '#1f5f99', '#a6f3ff'), badge: ['ok', 'On host'] },
  { title: 'Snowfield Psalm', sub: 'Northbound Choir', dur: 243, art: cover('#2f2a7a', '#a68cff', '#c9b8ff') },
  { title: 'Cassette Rain', sub: 'Velvet Static', dur: 199, art: cover('#7a1e56', '#f06aa8', '#ff9cc8') },
  { title: 'Kindling', sub: 'Ember Lines', dur: 176, art: cover('#f2a33a', '#9c2f16', '#ffc37a'), unavailable: 'Offline' },
  { title: 'Undertow', sub: 'Glass Harbor', dur: 228, art: cover('#7fdbe6', '#17608f', '#bff7ff') },
  { title: 'Moss Garden', sub: 'Quiet Field', dur: 205, art: cover('#2e6b3a', '#a7d68a', '#d4f5b0') },
  { title: 'Paper Lanterns', sub: 'Velvet Static', dur: 192, art: cover('#c58a1d', '#5a2a10', '#ffd98a') },
];
const fmt = (s) => Math.floor(s / 60) + ':' + String(Math.floor(s % 60)).padStart(2, '0');

// ---- tiles and shelves ----
function tile(it, i) {
  const t = $('tile-tpl').content.firstElementChild.cloneNode(true);
  t.querySelector('img').src = it.art;
  t.querySelector('.row-title').textContent = it.title;
  t.querySelector('.row-sub').textContent = it.sub;
  const main = t.querySelector('.media-tile-main');
  main.setAttribute('aria-label', 'Play ' + it.title);
  if (it.unavailable) t.dataset.unavailable = '';
  main.addEventListener('click', () => playAt(i));
  t.querySelector('.media-tile-more').addEventListener('click', (e) => moreFor(e.currentTarget, it));
  return t;
}
items.forEach((it, i) => { $('shelf').append(tile(it, i)); if (i < 6) $('grid').append(tile(it, i)); });

// ---- media rows ----
function row(it, i, { number = true } = {}) {
  const r = $('row-tpl').content.firstElementChild.cloneNode(true);
  r.dataset.i = i;
  r.querySelector('.media-num').textContent = number ? String(i + 1) : '';
  if (!number) r.querySelector('.media-num').remove();
  r.querySelector('img').src = it.art;
  r.querySelector('.row-title').textContent = it.title;
  r.querySelector('.row-sub').textContent = it.sub;
  r.querySelector('.media-meta').textContent = fmt(it.dur);
  const badge = r.querySelector('.badge');
  if (it.badge) { badge.className = 'badge ' + it.badge[0]; badge.textContent = it.badge[1]; badge.hidden = false; }
  if (it.unavailable) { r.dataset.unavailable = ''; badge.className = 'badge warn'; badge.textContent = it.unavailable; badge.hidden = false; }
  r.querySelector('.media-row-main').addEventListener('click', () => playAt(i));
  const like = r.querySelector('.icon-toggle');
  like.addEventListener('click', () => like.setAttribute('aria-pressed', String(like.getAttribute('aria-pressed') !== 'true')));
  r.querySelector('.icon-btn').addEventListener('click', (e) => moreFor(e.currentTarget, it));
  return r;
}
items.forEach((it, i) => $('rows-list').append(row(it, i)));
$('play-all').addEventListener('click', () => playAt(0));

async function moreFor(btn, it) {
  const v = await choose(btn, { title: it.title, options: [
    { value: 'next', label: 'Play next' }, { value: 'queue', label: 'Add to Up next' },
    { value: 'radio', label: 'Start radio', hint: 'Similar things from your library' }] });
  if (v) toast(v === 'radio' ? 'Radio started' : 'Added to Up next');
}

// ---- settings rows ----
const speedOptions = [0.5, 0.75, 1, 1.25, 1.5, 2].map((v) => ({ value: v, label: v === 1 ? 'Normal' : v + '×', short: v + '×' }));
const prefSpeed = bindChoice($('pref-speed'), { value: 1, options: speedOptions, onChange: (v) => setSpeed(v) });
bindChoice($('pref-quality'), { value: 'auto', options: [
  { value: 'auto', label: 'Automatic', hint: 'The best the connection keeps up with' },
  { value: 'high', label: 'High', hint: 'Lossless when the artist offers it' },
  { value: 'saver', label: 'Data saver', hint: 'Smaller files, quicker to start' }] });
const vol = $('pref-volume');
bindRange(vol);
vol.addEventListener('input', () => { vol.previousElementSibling.value = vol.value + '%'; });
for (const seg of document.querySelectorAll('.pattern-live .segmented')) {
  seg.addEventListener('click', (e) => {
    const b = e.target.closest('button'); if (!b) return;
    for (const x of seg.querySelectorAll('button')) x.setAttribute('aria-pressed', String(x === b));
  });
}

// ---- controls example ----
for (const t of document.querySelectorAll('#controls .icon-toggle, #controls .tool-tile[aria-pressed]')) {
  t.addEventListener('click', () => t.setAttribute('aria-pressed', String(t.getAttribute('aria-pressed') !== 'true')));
}
const sleepOptions = [{ value: 0, label: 'Off' }, { value: 15, label: '15 minutes' }, { value: 30, label: '30 minutes' }, { value: 60, label: '1 hour' },
  { value: 'end', label: 'End of track', hint: 'Stops when this one finishes' }];
const sleepLabel = (v) => (v === 0 ? 'Sleep' : v === 'end' ? 'End of track' : v + ' min');
function sleepTile(btn, get, set) {
  btn.addEventListener('click', async () => {
    const v = await choose(btn, { title: 'Sleep timer', value: get(), options: sleepOptions });
    if (v === null) return;
    set(v);
  });
}
function paintSleep(btn, v) { btn.toggleAttribute('data-active', v !== 0); btn.querySelector('span').textContent = sleepLabel(v); }
let demoSleep = 0, demoSpeed = 1;
sleepTile($('demo-sleep'), () => demoSleep, (v) => { demoSleep = v; paintSleep($('demo-sleep'), v); });
$('demo-speed').addEventListener('click', async () => {
  const v = await choose($('demo-speed'), { title: 'Playback speed', value: demoSpeed, options: speedOptions });
  if (v === null) return;
  demoSpeed = v; $('demo-speed').querySelector('span').textContent = v + '×';
});

// ---- art colour ----
const hero = $('hero');
async function heroFrom(it) {
  hero.querySelector('img').src = it.art;
  $('hero-title').textContent = it.sub;
  setArtColor(await artColor(it.art), hero);
}
for (const it of items.slice(0, 5)) {
  const b = document.createElement('button');
  b.type = 'button'; b.className = 'cover-pick'; b.textContent = it.sub; b.setAttribute('aria-pressed', 'false');
  artColor(it.art).then((rgb) => { if (rgb) b.style.setProperty('--swatch', rgb.join(' ')); });
  b.addEventListener('click', () => {
    for (const x of $('cover-picks').children) x.setAttribute('aria-pressed', String(x === b));
    heroFrom(it);
  });
  $('cover-picks').append(b);
}
$('cover-picks').firstElementChild.click();

// ---- a small fake player for the now bar, aside and immersive view ----
const P = { i: -1, pos: 0, playing: false, speed: 1, shuffle: false, repeat: 'off', sleep: 0, liked: new Set() };
const bar = $('now-bar'), imm = $('immersive');
const seekers = [...document.querySelectorAll('[data-seek]')].map((s) => ({ s, fill: bindRange(s) }));
const playable = () => items.map((it, i) => i).filter((i) => !items[i].unavailable);

function playAt(i) {
  if (items[i].unavailable) { toast(items[i].title + ' is offline', { kind: 'info' }); return; }
  P.i = i; P.pos = 0; P.playing = true; render();
}
function step(d) {
  const list = playable();
  if (P.i < 0) { playAt(list[0]); return; }
  let k = list.indexOf(P.i);
  if (P.shuffle && d > 0) k = Math.floor(Math.random() * list.length);
  else k = (k + d + list.length) % list.length;
  playAt(list[k]);
}
function setSpeed(v) {
  P.speed = v;
  prefSpeed.set(v);
  $('tile-speed').querySelector('span').textContent = v + '×';
}

let shownArt = '';
async function render() {
  const it = items[P.i];
  for (const r of document.querySelectorAll('.media-row')) r.toggleAttribute('aria-current', Number(r.dataset.i) === P.i);
  for (const r of document.querySelectorAll('.media-row[aria-current]')) r.setAttribute('aria-current', 'true');
  for (const b of document.querySelectorAll('[data-act="play"]')) {
    b.querySelector('sol-icon').setAttribute('name', P.playing ? 'pause' : 'play');
    b.setAttribute('aria-label', P.playing ? 'Pause' : 'Play');
  }
  for (const b of document.querySelectorAll('[data-sync="shuffle"]')) b.setAttribute('aria-pressed', String(P.shuffle));
  for (const b of document.querySelectorAll('[data-sync="repeat"]')) {
    b.setAttribute('aria-pressed', String(P.repeat !== 'off'));
    b.setAttribute('aria-label', 'Repeat: ' + P.repeat);
    let mark = b.querySelector('.icon-mark');
    if (!mark) { mark = document.createElement('span'); mark.className = 'icon-mark'; mark.textContent = '1'; b.append(mark); }
    mark.hidden = P.repeat !== 'one';
  }
  for (const b of [$('now-like'), $('immersive-like')]) b.setAttribute('aria-pressed', String(it ? P.liked.has(P.i) : false));
  $('queue-count').textContent = it ? String(playable().length - 1) : '';
  if (!it) return;
  $('now-title').textContent = it.title; $('now-sub').textContent = it.sub;
  $('immersive-title').textContent = it.title; $('immersive-sub').textContent = it.sub;
  for (const box of [$('now-art'), $('immersive-art')]) {
    const img = box.querySelector('img'); img.src = it.art; img.hidden = false;
    box.querySelector('sol-icon').hidden = true;
  }
  renderQueue();
  progress();
  if (shownArt !== it.art) { shownArt = it.art; setArtColor(await artColor(it.art)); }
}
function progress() {
  const it = items[P.i]; if (!it) return;
  for (const { s, fill } of seekers) { if (document.activeElement !== s) { s.value = String(Math.round(P.pos / it.dur * 1000)); fill(); } }
  for (const t of document.querySelectorAll('[data-t="cur"]')) t.textContent = fmt(P.pos);
  for (const t of document.querySelectorAll('[data-t="dur"]')) t.textContent = fmt(it.dur);
  bar.style.setProperty('--progress', (P.pos / it.dur * 100).toFixed(2) + '%');
}
function renderQueue() {
  for (const box of [$('aside-queue'), $('immersive-queue')]) {
    box.replaceChildren();
    for (const i of playable()) box.append(row(items[i], i, { number: false }));
    for (const r of box.querySelectorAll('.media-row')) if (Number(r.dataset.i) === P.i) r.setAttribute('aria-current', 'true');
  }
}
setInterval(() => {
  if (!P.playing || P.i < 0) return;
  P.pos += 0.25 * P.speed;
  if (P.pos >= items[P.i].dur) {
    if (P.sleep === 'end') { P.playing = false; P.pos = 0; P.sleep = 0; paintSleep($('tile-sleep'), 0); toast('Sleep timer: stopped at the end'); render(); return; }
    if (P.repeat === 'one') P.pos = 0; else step(1);
  }
  progress();
}, 250);

document.addEventListener('click', (e) => {
  const a = e.target.closest('[data-act], [data-sync]'); if (!a) return;
  if (a.dataset.act === 'play') { if (P.i < 0) step(1); else { P.playing = !P.playing; render(); } }
  else if (a.dataset.act === 'next') step(1);
  else if (a.dataset.act === 'prev') { if (P.pos > 3) { P.pos = 0; progress(); } else step(-1); }
  else if (a.dataset.sync === 'shuffle') { P.shuffle = !P.shuffle; render(); }
  else if (a.dataset.sync === 'repeat') { P.repeat = { off: 'all', all: 'one', one: 'off' }[P.repeat]; render(); }
});
for (const { s } of seekers) s.addEventListener('input', () => { if (P.i >= 0) { P.pos = Number(s.value) / 1000 * items[P.i].dur; progress(); } });
for (const b of [$('now-like'), $('immersive-like')]) b.addEventListener('click', () => {
  if (P.i < 0) return;
  if (P.liked.has(P.i)) P.liked.delete(P.i); else P.liked.add(P.i);
  render();
});

// the now bar: tap the art (or the whole mini bar on a phone) for the immersive view; swipe to skip
function openImmersive(panel = false) {
  if (P.i < 0) step(1);
  showPanel(panel);
  if (!imm.open) imm.showModal();
}
swipeable($('now-lead'), { onLeft: () => step(1), onRight: () => step(-1), onTap: (e) => { if (phone() && !e.target.closest('#now-like')) openImmersive(); } });
$('now-art').setAttribute('data-swipe-through', '');
$('now-art').addEventListener('click', () => { if (!phone()) openImmersive(); });
$('now-expand').addEventListener('click', () => openImmersive());
$('open-immersive').addEventListener('click', () => openImmersive());

// the aside: Up next on wide screens (a panel in the immersive view on phones)
function toggleAside(force) {
  if (phone()) { openImmersive(true); return; }
  shell.toggleAttribute('data-aside', force);
}
$('now-queue').addEventListener('click', () => toggleAside());
$('toggle-aside').addEventListener('click', () => toggleAside());
$('aside-close').addEventListener('click', () => toggleAside(false));
$('aside-tabs').addEventListener('click', (e) => {
  const b = e.target.closest('button'); if (!b) return;
  for (const x of $('aside-tabs').children) x.setAttribute('aria-pressed', String(x === b));
  $('aside-queue').hidden = b.dataset.panel !== 'queue';
  $('aside-about').hidden = b.dataset.panel !== 'about';
});

// the immersive view
function showPanel(on) {
  $('immersive-panel').hidden = !on;
  $('immersive-art').hidden = on;
  $('tile-queue').setAttribute('aria-pressed', String(on));
}
$('immersive-close').addEventListener('click', () => imm.close());
swipeable($('immersive-stage'), { onDown: () => imm.close() });
swipeable($('immersive-head'), { onDown: () => imm.close() });
$('tile-queue').addEventListener('click', () => showPanel($('immersive-panel').hidden));
$('tile-radio').addEventListener('click', () => toast('Radio started from ' + (items[P.i]?.title || 'this')));
sleepTile($('tile-sleep'), () => P.sleep, (v) => { P.sleep = v; paintSleep($('tile-sleep'), v); });
$('tile-speed').addEventListener('click', async () => {
  const v = await choose($('tile-speed'), { title: 'Playback speed', value: P.speed, options: speedOptions });
  if (v !== null) setSpeed(v);
});
$('immersive-more').addEventListener('click', (e) => { if (P.i >= 0) moreFor(e.currentTarget, items[P.i]); });

// screenshots and tests can start in a known state: ?play=1, ?open=immersive|aside|panel
if (q.get('play')) { playAt(Number(q.get('play')) || 1); P.playing = q.get('paused') ? false : P.playing; P.pos = 61; render(); }
if (q.get('open') === 'immersive') openImmersive();
if (q.get('open') === 'panel') openImmersive(true);
if (q.get('open') === 'aside') toggleAside(true);
