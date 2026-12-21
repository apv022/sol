// Browser tests for ui/kit modules (run: make browser-test).
import { test, assert } from '../testing.js';
import { setNav, contextMenu, followAppearance, choose, bindChoice, bindRange, artColor, setArtColor, swipeable } from '../kit.js';
import { qrMatrix, qrPath } from '../qr.js';
import { appIconColors, MIN_CONTRAST } from '../appicon.js';

test('qr encodes a long join link at medium error correction', async () => {
  const link = 'sol://join?v=2&' + 'x'.repeat(600);
  const rows = await qrMatrix(link, 'M');
  assert.ok(rows.length >= 21 && rows.length <= 177, `size ${rows.length}`);
  assert.ok(rows.every((r) => r.length === rows.length), 'square');
  // Finder pattern: top-left 7x7 has a dark border.
  assert.ok(rows[0].slice(0, 7).every(Boolean), 'finder top row');
});

test('qr path has one square per dark module, offset by the quiet zone', () => {
  const d = qrPath([[true, false], [false, true]]);
  assert.equal(d, 'M4 4h1v1h-1zM5 5h1v1h-1z');
});

test('<sol-qr> renders an svg', async () => {
  const el = document.createElement('sol-qr');
  el.setAttribute('value', 'sol://pair?v=2&s=abc');
  document.body.append(el);
  for (let i = 0; i < 50 && !el.querySelector('svg'); i++) await new Promise((r) => setTimeout(r, 20));
  assert.ok(el.querySelector('svg path'), 'svg path drawn');
  el.remove();
});

test('the app shell shows Home and the apps from /_sol/nav, and drops unsafe URLs', async () => {
  const shell = document.createElement('sol-app-shell');
  shell.setAttribute('heading', 'Files');
  shell.innerHTML = '<nav slot="nav"><a class="nav-item" href="#/">Mine</a></nav><main></main>';
  document.body.append(shell);
  assert.ok(setNav({ home: 'http://localhost:7777/', apps: [
    { id: 'files', name: 'Files', icon: '', url: 'http://files.localhost:7777/', current: true },
    { id: 'notes', name: '<b>Notes</b>', icon: '', url: 'http://notes.localhost:7777/', current: false },
    { id: 'evil', name: 'Evil', icon: '', url: 'javascript:alert(1)', current: false }] }));
  const links = [...shell.querySelectorAll('.sol-group a')];
  assert.deepEqual(links.map((a) => a.textContent), ['Home', 'Files', '<b>Notes</b>', 'Appearance'], 'escaped names, no unsafe app');
  assert.equal(links[0].getAttribute('href'), 'http://localhost:7777/');
  assert.equal(links[1].getAttribute('aria-current'), 'true');
  assert.ok(shell.querySelector('.shell-bar sol-nav:not([hidden])'), 'the phone button is there');
  assert.ok(!setNav({ home: 'javascript:1', apps: [] }), 'a bad home is refused');
  shell.remove();
});

test('connected apps appear once and launch by ID through the Android shell', () => {
  const shell = document.createElement('sol-app-shell');
  shell.innerHTML = '<nav slot="nav"></nav><main></main>';
  document.body.append(shell);
  const reader = { id: 'reader', name: 'Reader', android: true };
  const nav = { home: 'http://localhost:8765/', apps: [reader, reader] };
  const opened = [];
  try {
    setNav(nav);
    assert.equal(shell.querySelectorAll('.sol-group button').length, 0, 'browser cannot open Android apps');
    window.SolAndroid = { openApp: (id) => opened.push(id) };
    setNav(nav);
    const buttons = shell.querySelectorAll('.sol-group button');
    assert.equal(buttons.length, 1);
    buttons[0].click();
    assert.deepEqual(opened, ['reader']);
  } finally {
    delete window.SolAndroid;
    shell.remove();
  }
});

// sRGB hex -> contrast of white on it (WCAG).
const whiteOn = (hex) => {
  const lin = [1, 3, 5].map((i) => { const c = parseInt(hex.slice(i, i + 2), 16) / 255; return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4; });
  return 1.05 / (0.2126 * lin[0] + 0.7152 * lin[1] + 0.0722 * lin[2] + 0.05);
};

test('app icon gradients keep a white glyph readable at every hue', () => {
  for (let h = 0; h < 360; h += 5) {
    const [a, b] = appIconColors(h);
    assert.ok(/^#[0-9a-f]{6}$/.test(a) && /^#[0-9a-f]{6}$/.test(b), `${h}: ${a} ${b}`);
    // Rounding to 8 bits can move the ratio by a hair; 4.4 still means the light stop was fitted.
    assert.ok(whiteOn(a) >= MIN_CONTRAST - 0.1, `hue ${h}: white on ${a} is ${whiteOn(a).toFixed(2)}:1`);
    assert.ok(whiteOn(b) > whiteOn(a), `hue ${h}: the dark stop is darker`);
  }
});

// Long press on touch (ui/kit contextMenu): one menu even when the platform also raises
// contextmenu, and a mouse click after a long press that had no click is not swallowed.
test('long press opens one menu and does not swallow the next mouse click', async () => {
  const target = document.createElement('button');
  document.body.append(target);
  let built = 0, clicks = 0;
  const unbind = contextMenu(target, () => { built++; return [{ label: 'Rename', run() {} }]; });
  target.addEventListener('click', () => clicks++);
  const ev = (type, init) => target.dispatchEvent(new PointerEvent(type, { bubbles: true, cancelable: true, clientX: 10, clientY: 10, ...init }));
  ev('pointerdown', { pointerType: 'touch' });
  await new Promise((r) => setTimeout(r, 550));
  target.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: 10, clientY: 10 }));
  ev('pointerup', { pointerType: 'touch' });
  assert.equal(built, 1, 'the timer and the platform contextmenu opened one menu');
  document.querySelectorAll('[role=menu]').forEach((m) => m.closest('dialog, .layer, [popover]')?.remove?.());
  document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
  // No click followed the long press. Now a mouse click: it must reach the target.
  ev('pointerdown', { pointerType: 'mouse' });
  ev('pointerup', { pointerType: 'mouse' });
  target.click();
  assert.equal(clicks, 1, 'the mouse click after a long press reached the target');
  // Right-click with a mouse still opens the menu.
  target.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: 5, clientY: 5 }));
  assert.equal(built, 2, 'right-click opens the menu');
  document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
  unbind(); target.remove();
});

test('live appearance keeps the last accent and clears it on reset', () => {
  const root = document.documentElement;
  for (const scheme of ['dark','light']) {
    followAppearance({ settings: { scheme, accent: '#3456ab' } });
    assert.equal(root.dataset.theme, scheme);
    assert.equal(root.style.getPropertyValue('--tint'), '#3456ab');
  }
  followAppearance(null);
  assert.equal(JSON.parse(localStorage.getItem('sol-settings')).accent, '#3456ab');
  followAppearance({ settings: { scheme: 'auto', accent: '' } });
  assert.equal(root.style.getPropertyValue('--tint'), '');
});

// ---- patterns (PATTERNS.md) ----
const tick = (ms = 0) => new Promise((r) => setTimeout(r, ms));
const options = [{ value: 1, label: 'Normal', short: '1×' }, { value: 2, label: 'Double', short: '2×', hint: 'Twice as fast' }, { value: 3, label: 'Off', disabled: true }];

test('choose() checks and focuses the current value and resolves the pick', async () => {
  const anchor = document.createElement('button'); document.body.append(anchor);
  const p = choose(anchor, { title: 'Speed', value: 1, options });
  const menu = document.querySelector('.choice-menu');
  assert.ok(menu, 'menu shown');
  assert.equal(menu.getAttribute('aria-label'), 'Speed');
  const items = [...menu.querySelectorAll('[role="menuitemradio"]')];
  assert.deepEqual(items.map((b) => b.getAttribute('aria-checked')), ['true', 'false', 'false']);
  assert.equal(document.activeElement, items[0], 'current value focused');
  assert.ok(items[2].disabled, 'disabled option');
  assert.equal(items[1].querySelector('.choice-hint').textContent, 'Twice as fast');
  items[1].click();
  assert.equal(await p, 2);
  assert.ok(!document.querySelector('.choice-menu'), 'closed after the pick');
  anchor.remove();
});

test('choose() resolves null on Escape and on a click outside', async () => {
  const anchor = document.createElement('button'); document.body.append(anchor);
  let p = choose(anchor, { options, value: 2 });
  dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
  assert.equal(await p, null);
  p = choose(anchor, { options });
  document.body.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true }));
  assert.equal(await p, null);
  anchor.remove();
});

test('choose() inside an open modal dialog joins its top layer', async () => {
  const d = document.createElement('dialog'), anchor = document.createElement('button');
  d.append(anchor); document.body.append(d); d.showModal();
  const p = choose(anchor, { options });
  assert.ok(d.querySelector('.choice-menu'), 'menu is inside the dialog');
  dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
  assert.equal(await p, null);
  d.close(); d.remove();
});

test('bindChoice() shows the short label, updates on a pick and calls onChange once', async () => {
  const row = document.createElement('button');
  row.setAttribute('data-item', '');
  const title = document.createElement('span'); title.className = 'row-title'; title.textContent = 'Speed'; row.append(title);
  document.body.append(row);
  const seen = [];
  const c = bindChoice(row, { value: 1, options, onChange: (v) => seen.push(v) });
  assert.equal(row.querySelector('.row-value').textContent, '1×');
  assert.ok(row.hasAttribute('data-chevron'), 'chevron added');
  row.click(); await tick();
  assert.equal(document.querySelector('.choice-menu').getAttribute('aria-label'), 'Speed', 'title from the row');
  document.querySelectorAll('.choice-menu [role="menuitemradio"]')[1].click(); await tick();
  assert.equal(row.querySelector('.row-value').textContent, '2×');
  assert.deepEqual(seen, [2]);
  c.set(1);
  assert.equal(row.querySelector('.row-value').textContent, '1×');
  assert.deepEqual(seen, [2], 'set() does not call onChange');
  row.remove();
});

test('bindRange() keeps --fill in step with the value', () => {
  const r = document.createElement('input'); r.type = 'range'; r.min = '0'; r.max = '200'; r.value = '50';
  const update = bindRange(r);
  assert.equal(r.style.getPropertyValue('--fill'), '25%');
  r.value = '200'; update();
  assert.equal(r.style.getPropertyValue('--fill'), '100%');
});

test('setArtColor() sets RGB triplets and clears on null or bad input', () => {
  const box = document.createElement('div');
  setArtColor([200, 100, 50], box);
  assert.equal(box.style.getPropertyValue('--art'), '200 100 50');
  assert.equal(box.style.getPropertyValue('--art-deep'), '84 42 21');
  setArtColor([300, -5, 10], box);
  assert.equal(box.style.getPropertyValue('--art'), '255 0 10', 'clamped');
  setArtColor(['red', 1, 2], box);
  assert.equal(box.style.getPropertyValue('--art'), '', 'bad input clears');
  setArtColor([1, 2, 3], box); setArtColor(null, box);
  assert.equal(box.style.getPropertyValue('--art-deep'), '');
});

test('artColor() reads a picture and caps its lightness; a broken one is null', async () => {
  const c = document.createElement('canvas'); c.width = c.height = 8;
  const g = c.getContext('2d'); g.fillStyle = '#c83214'; g.fillRect(0, 0, 8, 8);
  const rgb = await artColor(c.toDataURL());
  assert.ok(Array.isArray(rgb) && Math.abs(rgb[0] - 200) <= 2 && Math.abs(rgb[1] - 50) <= 2 && Math.abs(rgb[2] - 20) <= 2, JSON.stringify(rgb));
  g.fillStyle = '#ffffff'; g.fillRect(0, 0, 8, 8);
  const white = await artColor(c.toDataURL());
  assert.ok(0.2126 * white[0] + 0.7152 * white[1] + 0.0722 * white[2] <= 151, 'white is darkened for white text: ' + white);
  assert.equal(await artColor('data:image/png;base64,AAAA'), null);
  assert.equal(await artColor(''), null);
});

test('swipeable() calls onLeft, onDown and onTap, and ignores presses on buttons', () => {
  const el = document.createElement('div'), btn = document.createElement('button');
  el.append(btn); document.body.append(el);
  const seen = [];
  const off = swipeable(el, { onLeft: () => seen.push('left'), onRight: () => seen.push('right'), onDown: () => seen.push('down'), onTap: () => seen.push('tap') });
  const drag = (target, dx, dy) => {
    const o = { bubbles: true, pointerId: 7, clientX: 100, clientY: 100 };
    target.dispatchEvent(new PointerEvent('pointerdown', o));
    target.dispatchEvent(new PointerEvent('pointermove', { ...o, clientX: 100 + dx, clientY: 100 + dy }));
    target.dispatchEvent(new PointerEvent('pointerup', { ...o, clientX: 100 + dx, clientY: 100 + dy }));
  };
  drag(el, -90, 4); drag(el, 3, 120); drag(el, 0, 0); drag(btn, -90, 0);
  assert.deepEqual(seen, ['left', 'down', 'tap']);
  assert.equal(el.style.transform, '', 'springs back');
  off(); drag(el, -90, 0);
  assert.deepEqual(seen, ['left', 'down', 'tap'], 'unbound');
  el.remove();
});
