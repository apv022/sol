// Browser tests for ui/kit modules (run: make browser-test).
import { test, assert } from '../testing.js';
import { setNav, contextMenu, followAppearance } from '../kit.js';
import { qrMatrix, qrPath } from '../qr.js';
import { appIconColors, appIconLightColors, MIN_CONTRAST } from '../appicon.js';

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
  assert.equal(shell.querySelectorAll('.sol-group sol-app-icon').length, 2, 'apps show app icons');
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

test('light mode tiles keep a black glyph readable at every hue', () => {
  for (let h = 0; h < 360; h += 5) for (const c of appIconLightColors(h)) assert.ok(21 / whiteOn(c) >= 7, `hue ${h}: black on ${c} is ${(21 / whiteOn(c)).toFixed(2)}:1`);
});

test('an app icon: black or white by mode, never the accent; the app\'s own picture; a letter without one', async () => {
  const root = document.documentElement, was = root.getAttribute('data-theme');
  const css = await Promise.all(['tokens.css', 'kit.css'].map((f) => new Promise((ok, bad) => {
    const l = document.createElement('link');
    l.rel = 'stylesheet'; l.href = new URL('../' + f, import.meta.url).href; l.onload = () => ok(l); l.onerror = bad;
    document.head.append(l);
  })));
  const box = document.createElement('div');
  box.className = 'nav-item';
  document.body.append(box);
  const make = (attrs) => { const i = document.createElement('sol-app-icon'); for (const [k, v] of Object.entries(attrs)) i.setAttribute(k, v); box.replaceChildren(i); return i; };
  try {
    root.style.setProperty('--tint', '#ff0000');
    for (const [mode, ink] of [['light', 'rgb(0, 0, 0)'], ['dark', 'rgb(255, 255, 255)']]) {
      root.setAttribute('data-theme', mode);
      const i = make({ glyph: 'folder', hue: '250' });
      assert.equal(getComputedStyle(i.querySelector('sol-icon')).color, ink, mode);
      assert.ok(getComputedStyle(i).backgroundImage.startsWith('linear-gradient'), mode);
    }
    const dot = 'data:image/svg+xml,' + encodeURIComponent('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8" width="8" height="8"/>');
    assert.ok(make({ src: dot, glyph: '', letter: 'A', hue: '1' }).querySelector('img'));
    assert.equal(make({ src: 'https://evil.example/i.png', letter: 'A', hue: '1' }).textContent, 'A', 'only this origin');
    assert.equal(make({ src: '//evil.example/i.png', letter: 'A', hue: '1' }).textContent, 'A');
    const broken = make({ src: 'data:image/png;base64,AAAA', letter: 'B', hue: '1' });
    for (let n = 0; n < 50 && broken.querySelector('img'); n++) await new Promise((r) => setTimeout(r, 20));
    assert.equal(broken.textContent, 'B', 'a picture that does not load');
    assert.equal(make({ src: 'data:image/png;base64,AAAA', letter: 'B', hue: '1' }).querySelector('img'), null, 'and is not asked for again at once');
  } finally {
    root.style.removeProperty('--tint');
    if (was === null) root.removeAttribute('data-theme'); else root.setAttribute('data-theme', was);
    box.remove();
    css.forEach((l) => l.remove());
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

test('type and spacing follow the owner independently and reset together', () => {
  const root = document.documentElement;
  for (const font of ['inter', 'sans', 'serif', 'mono']) {
    followAppearance({ settings: { font } });
    for (const density of ['compact', 'comfortable']) {
      followAppearance({ settings: { density } });
      assert.equal(root.dataset.font, font);
      assert.equal(root.hasAttribute('data-density'), density === 'compact');
      const saved = JSON.parse(localStorage.getItem('sol-settings'));
      assert.equal(saved.font, font);
      assert.equal(saved.density, density);
    }
  }
  followAppearance({ settings: { font: 'system', density: 'comfortable' } });
  assert.ok(!root.hasAttribute('data-font') && !root.hasAttribute('data-density'));
});
