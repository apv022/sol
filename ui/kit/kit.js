// Sol kit: plain custom elements (light DOM, styled by kit.css) plus a few helpers. No framework.
// Text is always set with textContent; nothing here parses API data as markup.
import { icons } from './icons.js';
import { appIconColors } from './appicon.js';

const SVGNS = 'http://www.w3.org/2000/svg';
const phone = () => matchMedia('(max-width: 760px)').matches;
const el = (tag, cls, text) => { const e = document.createElement(tag); if (cls) e.className = cls; if (text != null) e.textContent = text; return e; };
const store = {
  get(k) { try { return localStorage.getItem(k); } catch { return null; } },
  set(k, v) { try { localStorage.setItem(k, v); } catch { /* storage may be unavailable */ } },
};

/** <sol-icon name="home" label="Home">: inline SVG stroke icon; decorative unless label is set. */
class SolIcon extends HTMLElement {
  static observedAttributes = ['name', 'label'];
  connectedCallback() { this.render(); }
  attributeChangedCallback() { if (this.isConnected) this.render(); }
  render() {
    const svg = document.createElementNS(SVGNS, 'svg');
    svg.setAttribute('viewBox', '0 0 24 24');
    for (const d of icons[this.getAttribute('name')] || []) {
      const p = document.createElementNS(SVGNS, 'path');
      p.setAttribute('d', d);
      svg.append(p);
    }
    const label = this.getAttribute('label');
    if (label) { svg.setAttribute('role', 'img'); svg.setAttribute('aria-label', label); } else svg.setAttribute('aria-hidden', 'true');
    this.replaceChildren(svg);
  }
}

/**
 * <sol-avatar name="Ada" id="person-id" src="/avatars/…" online size="40px">: initial on a disc tinted
 * from the id; `src` shows the person's picture instead (an <img alt="">, the letter stays behind it
 * while it loads and comes back if it fails); `online` adds the presence ring. Only a same-origin path,
 * blob: or data:image/ URL is used as `src`.
 */
class SolAvatar extends HTMLElement {
  static observedAttributes = ['name', 'id', 'online', 'size', 'src'];
  connectedCallback() { this.render(); }
  attributeChangedCallback() { if (this.isConnected) this.render(); }
  render() {
    const name = this.getAttribute('name') || '?';
    const key = this.getAttribute('id') || name;
    let h = 0;
    for (const c of key) h = (h * 31 + c.codePointAt(0)) % 360;
    this.style.setProperty('--av-bg', `hsl(${h} 45% 52% / 0.22)`);
    this.style.setProperty('--av-fg-light', `hsl(${h} 50% 32%)`);
    this.style.setProperty('--av-fg-dark', `hsl(${h} 60% 74%)`);
    if (this.hasAttribute('size')) this.style.setProperty('--size', this.getAttribute('size'));
    const text = [...name.trim()][0]?.toUpperCase() || '?';
    const letter = document.createTextNode(text);
    const src = avatarSrc(this.getAttribute('src'));
    const cur = this.querySelector('img');
    if (src && cur && cur.getAttribute('src') === src && this.firstChild?.nodeType === Node.TEXT_NODE) {
      this.firstChild.data = text; // the same picture: keep it (no reload, no flicker)
    } else if (src) {
      const img = el('img');
      img.alt = ''; img.decoding = 'async'; img.draggable = false;
      img.addEventListener('error', () => { img.hidden = true; this.toggleAttribute('data-picture', false); });
      img.addEventListener('load', () => this.toggleAttribute('data-picture', true));
      img.src = src;
      this.replaceChildren(letter, img);
    } else {
      this.replaceChildren(letter);
      this.toggleAttribute('data-picture', false);
    }
    this.setAttribute('role', 'img');
    this.setAttribute('aria-label', name + (this.hasAttribute('online') ? ', online' : ''));
  }
}

/** The avatar picture URL to use, or '' for one that could load from elsewhere (or nothing). */
export function avatarSrc(v) {
  v = (v || '').trim();
  if (/^\/(?![/\\])/.test(v) || /^blob:/.test(v) || /^data:image\/(png|jpeg|webp);/.test(v)) return v;
  return '';
}

/** <sol-app-icon glyph="folder" hue="210" size="60px">: a squircle with a gradient and a glyph. No hue means the accent. */
class SolAppIcon extends HTMLElement {
  static observedAttributes = ['glyph', 'hue', 'size'];
  connectedCallback() { this.render(); }
  attributeChangedCallback() { if (this.isConnected) this.render(); }
  render() {
    const hue = this.getAttribute('hue');
    if (hue !== null && hue !== '') {
      const [a, b] = appIconColors(hue);
      this.style.setProperty('--icon-a', a);
      this.style.setProperty('--icon-b', b);
    } else { this.style.removeProperty('--icon-a'); this.style.removeProperty('--icon-b'); this.toggleAttribute('data-dark-glyph', true); }
    if (hue !== null && hue !== '') this.removeAttribute('data-dark-glyph');
    if (this.hasAttribute('size')) this.style.setProperty('--size', this.getAttribute('size'));
    const ic = el('sol-icon');
    ic.setAttribute('name', this.getAttribute('glyph') || 'file');
    this.replaceChildren(ic);
    this.setAttribute('role', 'img');
    if (!this.hasAttribute('aria-label')) this.setAttribute('aria-hidden', 'true');
  }
}

/** <sol-ring value="62" size="44px">: progress ring, value 0..100; `indeterminate` spins. Content is the label. */
class SolRing extends HTMLElement {
  static observedAttributes = ['value', 'size'];
  connectedCallback() { this.setAttribute('role', 'progressbar'); this.setAttribute('aria-valuemin', '0'); this.setAttribute('aria-valuemax', '100'); this.render(); }
  attributeChangedCallback() { if (this.isConnected) this.render(); }
  render() {
    const v = Math.max(0, Math.min(100, Number(this.getAttribute('value')) || 0));
    this.style.setProperty('--v', String(v));
    if (this.hasAttribute('size')) this.style.setProperty('--size', this.getAttribute('size'));
    if (this.hasAttribute('indeterminate')) this.removeAttribute('aria-valuenow'); else this.setAttribute('aria-valuenow', String(Math.round(v)));
  }
}


// ---- the way back to Sol: GET /_sol/nav (design/API.md section 10) ----
const NAV_KEY = 'sol-nav';
const NAV_GLYPHS = { files: 'folder', notes: 'edit', music: 'music', photos: 'image', video: 'video', tasks: 'check', calendar: 'clock', chat: 'send', browser: 'globe' };
const isHttp = (u) => typeof u === 'string' && /^https?:\/\//i.test(u);
/** Keeps only well-formed entries: URLs are http(s) and names are strings, whatever the cache or server held. */
function cleanNav(d) {
  if (!d || !isHttp(d.home) || !Array.isArray(d.apps)) return null;
  const apps = new Map();
  for (const a of d.apps) {
    if (!a || typeof a.id !== 'string' || typeof a.name !== 'string' || apps.has(a.id)) continue;
    const url = isHttp(a.url) ? a.url : '';
    if (!url && a.android !== true) continue;
    apps.set(a.id, {
      id: a.id, name: a.name, icon: typeof a.icon === 'string' ? a.icon : '',
      url, android: !url && a.android === true, current: a.current === true,
    });
  }
  return { home: d.home, apps: [...apps.values()] };
}
let navState = null;
try { navState = cleanNav(JSON.parse(store.get(NAV_KEY) || 'null')); } catch { /* the cache is optional */ }
const navSubs = new Set();
let navAsked = false;
/** Fetches /_sol/nav once per page load (no polling); everything that shows it is told when it lands. */
function askNav() {
  if (navAsked) return;
  navAsked = true;
  fetch('/_sol/nav', { headers: { accept: 'application/json' } }).then((r) => (r.ok ? r.json() : null)).then((d) => {
    setNav(d);
  }).catch(() => { /* offline or an origin without /_sol/nav: nothing to show */ });
}
/** Applies a nav list ({home, apps}): drops malformed entries, remembers it for the next first paint, and updates every shell and <sol-nav> showing it. Returns false if it was unusable. */
export function setNav(d) {
  const n = cleanNav(d);
  if (!n) return false;
  navState = n; store.set(NAV_KEY, JSON.stringify(n));
  for (const f of navSubs) f();
  return true;
}
const navGlyph = (a) => (a.icon && a.icon in icons ? a.icon : NAV_GLYPHS[a.id] || 'grid');
const visibleNavApps = () => navState.apps.filter((a) => !a.android || typeof window.SolAndroid?.openApp === 'function');

function goNav(app) {
  if (app.android) window.SolAndroid.openApp(app.id);
  else location.assign(app.url);
}

function navControl(app, cls) {
  const item = el(app.android ? 'button' : 'a', cls);
  if (app.android) {
    item.type = 'button';
    item.addEventListener('click', () => goNav(app));
  } else {
    item.href = app.url;
  }
  if (app.current) item.setAttribute('aria-current', 'true');
  return item;
}

const navHue = (id) => { let h = 0; for (const c of String(id)) h = (h * 31 + c.codePointAt(0)) % 360; return h; };

/** Opens the "Sol" sheet (phone) or menu (desktop): Home and the apps, the current one marked. */
function openNav(anchor) {
  if (!navState) return;
  const { home } = navState;
  const apps = visibleNavApps();
  if (!phone()) {
    showMenu([{ label: 'Home', icon: 'home', onSelect: () => location.assign(home) }, { label: 'Appearance', icon: 'settings', onSelect: () => location.assign(new URL('#/settings', home)) }, { separator: true },
      ...apps.map((a) => ({ label: a.name, icon: navGlyph(a), disabled: a.current, onSelect: () => goNav(a) }))], { anchor });
    return;
  }
  const d = el('sol-sheet');
  d.setAttribute('heading', 'Sol');
  d.setAttribute('data-sol-switcher', '');
  const list = el('nav', 'nav-sheet'); list.setAttribute('aria-label', 'Sol');
  const row = (app, glyph, hue) => {
    const a = navControl(app, 'nav-sheet-item');
    const ic = el('sol-app-icon'); ic.setAttribute('glyph', glyph); if (hue !== null) ic.setAttribute('hue', String(hue)); ic.setAttribute('size', '36px');
    a.append(ic, el('span', '', app.name));
    a.addEventListener('click', (event) => {
      if (app.current) event.preventDefault();
      d.close();
    });
    return a;
  };
  list.append(row({ url: home, name: 'Home' }, 'home', null), ...apps.map((a) => row(a, navGlyph(a), navHue(a.id))), row({url: new URL('#/settings', home).href, name: 'Appearance'}, 'settings', null));
  d.append(list);
  d.addEventListener('close', () => d.remove());
  document.body.append(d);
  queueMicrotask(() => d.show());
}

/**
 * <sol-nav>: a button that opens Home and the other apps (design/API.md section 10, /_sol/nav).
 * <sol-app-shell> adds one by itself; an app that lays out its own page puts one in its header.
 * It stays hidden until the list is known (cached from the last visit, refreshed on load).
 */
class SolNav extends HTMLElement {
  connectedCallback() {
    if (this.btn) return;
    this.btn = el('button', 'ghost icon-btn sol-nav-btn');
    this.btn.type = 'button';
    this.btn.setAttribute('aria-label', 'Sol: Home and apps');
    const ic = el('sol-icon'); ic.setAttribute('name', 'home'); this.btn.append(ic);
    this.btn.addEventListener('click', () => openNav(this.btn));
    this.append(this.btn);
    this.sync = () => { this.hidden = !navState; };
    navSubs.add(this.sync); this.sync(); askNav();
  }
  disconnectedCallback() { navSubs.delete(this.sync); }
}

/** Fills `group` (the "Sol" block at the top of an app's sidebar) from the nav list. */
function renderNavGroup(group) {
  group.replaceChildren();
  group.hidden = !navState;
  if (!navState) return;
  group.append(el('div', 'nav-label', 'Sol'));
  const item = (app, glyph) => {
    const a = navControl(app, 'nav-item nav-sol');
    const ic = el('sol-icon'); ic.setAttribute('name', glyph); a.append(ic, el('span', '', app.name));
    return a;
  };
  group.append(item({ url: navState.home, name: 'Home' }, 'home'), ...visibleNavApps().map((a) => item(a, navGlyph(a))), item({url: new URL('#/settings', navState.home).href, name: 'Appearance'}, 'settings'));
}

/**
 * <sol-app-shell heading="Files">: put <nav slot="nav"> and <main> inside.
 * Desktop: a glass source-list sidebar (collapsible) and a unified glass toolbar showing the page
 * title. Phone (760px and narrower): the nav becomes a glass tab bar, and a `.large-title`
 * element in <main> collapses into the glass nav bar as you scroll.
 * The toolbar title follows the first `.large-title` in <main> (or the `heading` attribute, or
 * setHeading()). Elements with slot="actions" are moved into the toolbar.
 * The way back to Sol is built in (/_sol/nav): a "Sol" group (Home and the apps) at the top of the
 * sidebar on desktop, a home button at the left of the bar on a phone or when there is no sidebar.
 */
class SolAppShell extends HTMLElement {
  connectedCallback() {
    if (this.bar) return;
    const nav = this.querySelector(':scope > [slot="nav"]');
    if (nav && !nav.hasAttribute('role')) nav.setAttribute('role', 'navigation');
    if (nav && !nav.hasAttribute('aria-label')) nav.setAttribute('aria-label', 'Main');
    this.main = this.querySelector(':scope > main');
    this.bar = el('header', 'shell-bar');
    this.toggle = el('button', 'ghost icon-btn sidebar-toggle');
    this.toggle.type = 'button';
    this.toggle.setAttribute('aria-label', 'Show or hide the sidebar');
    const ic = el('sol-icon'); ic.setAttribute('name', 'sidebar'); this.toggle.append(ic);
    this.toggle.addEventListener('click', () => this.toggleSidebar());
    this.titleEl = el('div', 'bar-title');
    this.titleEl.setAttribute('role', 'heading'); this.titleEl.setAttribute('aria-level', '1');
    this.actions = el('div', 'bar-actions');
    for (const a of this.querySelectorAll(':scope > [slot="actions"]')) this.actions.append(a);
    this.solNav = el('sol-nav', 'shell-nav');
    this.bar.append(this.solNav, this.toggle, this.titleEl, this.actions);
    if (!nav) this.setAttribute('data-nonav', '');
    if (nav) {
      this.group = el('div', 'sol-group');
      this.group.setAttribute('role', 'group'); this.group.setAttribute('aria-label', 'Sol');
      nav.prepend(this.group);
      this.syncGroup = () => renderNavGroup(this.group);
      navSubs.add(this.syncGroup); this.syncGroup(); askNav();
    }
    this.insertBefore(this.bar, this.main);
    if (store.get('sol-sidebar') === 'hidden') this.setAttribute('data-sidebar', 'hidden');
    this.setHeading(this.getAttribute('heading') || '');
    if (this.main) {
      this.main.addEventListener('scroll', this.onScroll, { passive: true });
      this.mo = new MutationObserver(() => this.syncTitle());
      this.mo.observe(this.main, { childList: true, subtree: true });
      this.syncTitle();
    }
  }
  disconnectedCallback() { this.mo?.disconnect(); if (this.syncGroup) navSubs.delete(this.syncGroup); }
  onScroll = () => this.toggleAttribute('data-collapsed', this.main.scrollTop > 36);
  syncTitle() {
    const t = this.main.querySelector('.large-title');
    if (t && t.textContent.trim() && this.titleEl.textContent !== t.textContent.trim()) this.titleEl.textContent = t.textContent.trim();
    this.onScroll();
  }
  /** Sets the toolbar title (used when <main> has no .large-title). */
  setHeading(text) { this.titleEl.textContent = text; }
  /** Shows or hides the desktop sidebar; remembered per origin. */
  toggleSidebar(force) {
    const hide = force === undefined ? !this.hasAttribute('data-sidebar') : !force;
    if (hide) this.setAttribute('data-sidebar', 'hidden'); else this.removeAttribute('data-sidebar');
    store.set('sol-sidebar', hide ? 'hidden' : 'shown');
  }
  /** Marks the nav item whose data-id (or href) equals `id` as the current page. */
  setCurrent(id) {
    for (const a of this.querySelectorAll('.nav-item')) {
      const on = a.dataset.id === id || a.getAttribute('href') === id;
      if (on) a.setAttribute('aria-current', 'page'); else a.removeAttribute('aria-current');
    }
  }
}

/**
 * <sol-list>: an inset grouped list, keyboard-navigable. Children with data-item are rows (Up/Down/
 * Home/End move, Enter or Space fires "sol-select" with the row as detail). A child with
 * slot="empty" shows when there are no rows. Set `loading` only while remote data is on its way.
 * Row hooks: data-chevron (disclosure arrow), aria-selected / .sel (selection), and a
 * `.swipe-actions` child with buttons for swipe actions on touch screens.
 */
class SolList extends HTMLElement {
  connectedCallback() {
    this.setAttribute('role', 'list');
    this.addEventListener('keydown', this.onKey);
    this.addEventListener('click', this.onClick);
    this.addEventListener('pointerdown', this.onDown);
    this.mo = new MutationObserver(() => this.sync());
    this.mo.observe(this, { childList: true });
    this.sync();
  }
  disconnectedCallback() {
    this.removeEventListener('keydown', this.onKey);
    this.removeEventListener('click', this.onClick);
    this.removeEventListener('pointerdown', this.onDown);
    this.mo?.disconnect();
  }
  static observedAttributes = ['loading'];
  attributeChangedCallback() { if (this.isConnected) this.sync(); }
  get items() { return [...this.querySelectorAll(':scope > [data-item]')]; }
  sync() {
    const items = this.items;
    items.forEach((r, i) => { r.setAttribute('role', 'listitem'); r.tabIndex = i === 0 ? 0 : -1; if (r.querySelector(':scope > .swipe-actions')) r.style.touchAction = 'pan-y'; });
    this.toggleAttribute('data-empty', items.length === 0 && !this.hasAttribute('loading'));
    const sk = this.querySelectorAll(':scope > .skeleton-row');
    if (this.hasAttribute('loading') && sk.length === 0) {
      for (let i = 0; i < 4; i++) { const s = el('div', 'skeleton skeleton-row'); s.setAttribute('aria-hidden', 'true'); this.append(s); }
    } else if (!this.hasAttribute('loading')) sk.forEach((s) => s.remove());
  }
  onClick = (e) => {
    const row = e.target.closest?.('[data-item]');
    if (!row || !this.contains(row)) return;
    if (row.hasAttribute('data-swipe') && row.dataset.swipe === 'open' && !e.target.closest('.swipe-actions')) { this.closeSwipe(row); return; }
    this.dispatchEvent(new CustomEvent('sol-select', { detail: row, bubbles: true }));
  };
  onKey = (e) => {
    const row = e.target.closest?.('[data-item]');
    if (!row) return;
    const items = this.items;
    const i = items.indexOf(row);
    let next = -1;
    if (e.key === 'ArrowDown') next = Math.min(i + 1, items.length - 1);
    else if (e.key === 'ArrowUp') next = Math.max(i - 1, 0);
    else if (e.key === 'Home') next = 0;
    else if (e.key === 'End') next = items.length - 1;
    else if ((e.key === 'Enter' || e.key === ' ') && e.target === row) { e.preventDefault(); row.click(); return; }
    if (next >= 0) { e.preventDefault(); items.forEach((r) => { r.tabIndex = -1; }); items[next].tabIndex = 0; items[next].focus(); }
  };
  closeSwipe(row) { row.removeAttribute('data-swipe'); row.style.removeProperty('--sx'); }
  // Swipe actions: drag a row left on a touch screen to reveal its .swipe-actions buttons.
  onDown = (e) => {
    if (e.pointerType !== 'touch') return;
    const row = e.target.closest?.('[data-item]');
    const acts = row && row.querySelector(':scope > .swipe-actions');
    if (!acts || !this.contains(row)) return;
    for (const r of this.items) if (r !== row && r.dataset.swipe === 'open') this.closeSwipe(r);
    const w = acts.offsetWidth, was = row.dataset.swipe === 'open' ? -w : 0;
    const x0 = e.clientX, y0 = e.clientY;
    let dragging = false;
    const move = (m) => {
      const dx = m.clientX - x0, dy = m.clientY - y0;
      if (!dragging) { if (Math.abs(dy) > 10 && Math.abs(dy) > Math.abs(dx)) return end(); if (Math.abs(dx) < 8) return; dragging = true; row.dataset.swipe = 'drag'; }
      row.style.setProperty('--sx', Math.max(-w - 24, Math.min(0, was + dx)) + 'px');
    };
    const end = () => {
      removeEventListener('pointermove', move); removeEventListener('pointerup', end); removeEventListener('pointercancel', end);
      if (!dragging) return;
      const sx = parseFloat(row.style.getPropertyValue('--sx')) || 0;
      if (sx < -w / 2) { row.dataset.swipe = 'open'; row.style.setProperty('--sx', -w + 'px'); } else this.closeSwipe(row);
    };
    addEventListener('pointermove', move); addEventListener('pointerup', end); addEventListener('pointercancel', end);
  };
}

/**
 * <sol-dialog heading="Share folder"> (alias <sol-sheet>): on the native <dialog> (focus trap, Esc,
 * inert page). A bottom sheet with a grabber on phones (drag it down to dismiss), a centred dialog
 * on desktop. Children become the body. Methods: show(), close(); fires "close".
 */
class SolDialog extends HTMLElement {
  connectedCallback() {
    if (this.dlg) return;
    const body = el('div', 'dlg-body');
    body.append(...this.childNodes);
    const grab = el('div', 'grabber'); grab.setAttribute('aria-hidden', 'true');
    const head = el('div', 'dlg-head');
    const h = el('h2', '', this.getAttribute('heading') || '');
    h.id = 'dlg-' + Math.random().toString(36).slice(2, 8);
    const x = el('button', 'ghost icon-btn'); x.type = 'button'; x.setAttribute('aria-label', 'Close');
    const ic = el('sol-icon'); ic.setAttribute('name', 'close'); x.append(ic);
    x.addEventListener('click', () => this.close());
    head.append(h, x);
    this.dlg = el('dialog');
    this.dlg.setAttribute('aria-labelledby', h.id);
    this.dlg.append(grab, head, body);
    this.dlg.addEventListener('close', () => this.dispatchEvent(new Event('close')));
    this.dlg.addEventListener('click', (e) => { if (e.target === this.dlg) this.close(); });
    this.dlg.addEventListener('pointerdown', (e) => this.onDrag(e, grab, head));
    this.append(this.dlg);
  }
  onDrag(e, grab, head) {
    if (!phone() || !(grab.contains(e.target) || head.contains(e.target)) || e.target.closest('button')) return;
    const y0 = e.clientY, d = this.dlg;
    let dy = 0;
    d.style.transition = 'none';
    const move = (m) => { dy = Math.max(0, m.clientY - y0); d.style.translate = `0 ${dy}px`; };
    const end = () => {
      removeEventListener('pointermove', move); removeEventListener('pointerup', end); removeEventListener('pointercancel', end);
      d.style.transition = ''; d.style.translate = '';
      if (dy > 100) this.close();
    };
    addEventListener('pointermove', move); addEventListener('pointerup', end); addEventListener('pointercancel', end);
  }
  show() { if (!this.dlg.open) this.dlg.showModal(); }
  close() { this.dlg.close(); }
  get open() { return !!this.dlg?.open; }
}
class SolSheet extends SolDialog {}

/**
 * <sol-toast>: one per page (created on first use). SolToast.show(message, {kind, ms}); kind is
 * "ok" (default), "info" or "error". A banner that slides in from the top, announced politely.
 */
class SolToast extends HTMLElement {
  connectedCallback() { this.setAttribute('role', 'status'); this.setAttribute('aria-live', 'polite'); }
  static show(message, { kind = 'ok', ms = 4000 } = {}) {
    let host = document.querySelector('sol-toast');
    if (!host) { host = document.createElement('sol-toast'); document.body.append(host); }
    const t = el('div', 'toast', message);
    t.dataset.kind = kind;
    host.append(t);
    setTimeout(() => { t.dataset.leaving = ''; setTimeout(() => t.remove(), 220); }, ms);
    return t;
  }
}

for (const [name, cls] of [['sol-icon', SolIcon], ['sol-avatar', SolAvatar], ['sol-app-icon', SolAppIcon], ['sol-ring', SolRing], ['sol-app-shell', SolAppShell], ['sol-nav', SolNav], ['sol-list', SolList], ['sol-dialog', SolDialog], ['sol-sheet', SolSheet], ['sol-toast', SolToast]]) {
  if (!customElements.get(name)) customElements.define(name, cls);
}

// ---- menus and popovers: one floating layer at a time ----
let layer = null;
function closeLayer() {
  if (!layer) return;
  const l = layer; layer = null;
  removeEventListener('pointerdown', l.outside, true); removeEventListener('keydown', l.key, true); removeEventListener('blur', l.close); removeEventListener('resize', l.close);
  l.node.remove();
  if (l.returnFocus?.isConnected) l.returnFocus.focus({ preventScroll: true });
  l.onClose?.();
}
function place(node, { x, y, anchor, placement = 'bottom' }) {
  // inside an open modal dialog the layer must join it in the top layer, or it shows underneath
  (anchor?.closest('dialog[open]') || document.body).append(node);
  const r = node.getBoundingClientRect(), m = 8;
  let px = x ?? 0, py = y ?? 0;
  if (anchor) {
    const a = anchor.getBoundingClientRect();
    px = placement === 'bottom-end' ? a.right - r.width : a.left;
    py = placement === 'top' ? a.top - r.height - 6 : a.bottom + 6;
    if (py + r.height > innerHeight - m && a.top - r.height - 6 > m) py = a.top - r.height - 6;
  }
  px = Math.max(m, Math.min(px, innerWidth - r.width - m));
  py = Math.max(m, Math.min(py, innerHeight - r.height - m));
  node.style.left = px + 'px'; node.style.top = py + 'px';
  node.style.setProperty('--ox', (x ?? (anchor?.getBoundingClientRect().left ?? px)) - px + 'px'); node.style.setProperty('--oy', py < (y ?? py) ? '100%' : '0');
}
function openLayer(node, pos, { onKey, onClose } = {}) {
  closeLayer();
  const returnFocus = document.activeElement;
  place(node, pos);
  const outside = (e) => { if (!node.contains(e.target)) closeLayer(); };
  const key = (e) => { if (e.key === 'Escape') { e.preventDefault(); closeLayer(); } else onKey?.(e); };
  layer = { node, outside, key, close: closeLayer, returnFocus, onClose };
  addEventListener('pointerdown', outside, true); addEventListener('keydown', key, true); addEventListener('blur', closeLayer); addEventListener('resize', closeLayer);
  return closeLayer;
}

/**
 * Shows a context menu at {x, y} or under {anchor}. Items: {label, icon, danger, disabled,
 * onSelect} or {separator: true}. Returns a function that closes it. Arrow keys move, Enter
 * selects, Esc closes.
 */
export function showMenu(items, pos) {
  const menu = el('div', 'menu');
  menu.setAttribute('role', 'menu');
  const btns = [];
  for (const it of items) {
    if (it.separator) { const s = el('div'); s.setAttribute('role', 'separator'); menu.append(s); continue; }
    const b = el('button', it.danger ? 'danger' : '', it.label);
    b.type = 'button'; b.setAttribute('role', 'menuitem'); b.disabled = !!it.disabled;
    if (it.icon) { const ic = el('sol-icon'); ic.setAttribute('name', it.icon); b.append(ic); }
    b.addEventListener('click', () => { closeLayer(); it.onSelect?.(); });
    btns.push(b); menu.append(b);
  }
  const close = openLayer(menu, pos, { onKey: menuKeys(btns) });
  btns.find((b) => !b.disabled)?.focus({ preventScroll: true });
  return close;
}

/**
 * Binds a context menu to `target`: right-click on desktop, long-press on touch. `build(event)`
 * returns the items (or an empty list to show nothing). Returns an unbind function.
 */
export function contextMenu(target, build) {
  const open = (x, y, ev) => { const items = build(ev); if (items && items.length) showMenu(items, { x, y }); };
  let timer = 0, sx = 0, sy = 0, fired = false, touchAt = 0;
  // A touch long-press can raise the platform's own contextmenu (Android WebView) as well as
  // the timer below: whichever comes first opens the menu, the other is ignored. Only a finger
  // still down within the long-press window counts as that touch.
  const pressing = () => touchAt && performance.now() - touchAt < 1500;
  const onCtx = (e) => {
    e.preventDefault();
    if (pressing()) { clearTimeout(timer); if (fired) return; fired = true; }
    open(e.clientX, e.clientY, e);
  };
  const down = (e) => {
    fired = false; // a long-press with no click after it must not swallow the next click (mouse too)
    touchAt = e.pointerType === 'mouse' ? 0 : performance.now();
    if (!touchAt) return;
    sx = e.clientX; sy = e.clientY;
    timer = setTimeout(() => { fired = true; open(sx, sy, e); }, 500);
  };
  const cancel = () => clearTimeout(timer);
  const up = () => { clearTimeout(timer); touchAt = 0; };
  const move = (e) => { if (Math.hypot(e.clientX - sx, e.clientY - sy) > 8) cancel(); };
  const click = (e) => { if (fired) { e.preventDefault(); e.stopPropagation(); fired = false; } };
  target.addEventListener('contextmenu', onCtx);
  target.addEventListener('pointerdown', down);
  target.addEventListener('pointermove', move);
  target.addEventListener('pointerup', up);
  target.addEventListener('pointercancel', cancel);
  target.addEventListener('click', click, true);
  return () => {
    cancel();
    target.removeEventListener('contextmenu', onCtx); target.removeEventListener('pointerdown', down); target.removeEventListener('pointermove', move);
    target.removeEventListener('pointerup', up); target.removeEventListener('pointercancel', cancel); target.removeEventListener('click', click, true);
  };
}

/**
 * Shows a popover next to `anchor` with `content` (a Node, or a string shown as text).
 * Options: {placement: 'bottom' | 'bottom-end' | 'top'}. Returns {el, close}.
 */
export function showPopover(anchor, content, { placement = 'bottom' } = {}) {
  const p = el('div', 'popover');
  p.setAttribute('role', 'dialog');
  p.append(content instanceof Node ? content : document.createTextNode(String(content)));
  const close = openLayer(p, { anchor, placement });
  return { el: p, close };
}
export const closePopover = closeLayer;

/** Shows a toast. */
export const toast = SolToast.show;

// ---- patterns from Ares (PATTERNS.md): option menus, choice rows, sliders, art colour, swipes ----

// Arrow keys, Home and End move between the enabled buttons of a menu.
const menuKeys = (btns) => (e) => {
  const live = btns.filter((b) => !b.disabled), i = live.indexOf(document.activeElement);
  let n = -1;
  if (e.key === 'ArrowDown') n = (i + 1) % live.length; else if (e.key === 'ArrowUp') n = (i - 1 + live.length) % live.length;
  else if (e.key === 'Home') n = 0; else if (e.key === 'End') n = live.length - 1;
  if (n >= 0 && live.length) { e.preventDefault(); live[n].focus(); }
};

/**
 * Asks for one of a few options in a checkmark menu next to `anchor` (a bottom sheet on phones):
 * choose(button, {title, value, options: [{value, label, hint, disabled}]}). Resolves with the
 * chosen value, or null when dismissed (Esc, a click outside). The current value is checked and
 * focused. Use it for a setting with a handful of values instead of one button per value.
 */
export function choose(anchor, { title = '', options = [], value } = {}) {
  return new Promise((resolve) => {
    let done = false;
    const finish = (v) => { if (!done) { done = true; resolve(v); } };
    const menu = el('div', 'menu choice-menu');
    menu.setAttribute('role', 'menu');
    if (title) { menu.setAttribute('aria-label', title); menu.append(el('div', 'menu-title', title)); }
    const btns = [];
    for (const o of options) {
      const b = el('button');
      b.type = 'button'; b.setAttribute('role', 'menuitemradio'); b.disabled = !!o.disabled;
      b.setAttribute('aria-checked', String(Object.is(o.value, value)));
      b.append(el('span', 'choice-label', o.label));
      const ic = el('sol-icon'); ic.setAttribute('name', 'check'); b.append(ic);
      if (o.hint) b.append(el('small', 'choice-hint', o.hint));
      b.addEventListener('click', () => { finish(o.value); closeLayer(); });
      btns.push(b); menu.append(b);
    }
    openLayer(menu, { anchor, placement: 'bottom-end' }, { onKey: menuKeys(btns), onClose: () => finish(null) });
    (btns.find((b) => b.getAttribute('aria-checked') === 'true' && !b.disabled) || btns.find((b) => !b.disabled))?.focus({ preventScroll: true });
  });
}

/**
 * Makes a settings row pick a value with choose(): `row` is a button[data-item] holding a
 * `.row-value` (created if missing) that shows the current option's `short` or `label`.
 * bindChoice(row, {title, options, value, onChange}). Returns {value, set(v)}; set() updates the
 * row without calling onChange. Title defaults to the row's .row-title.
 */
export function bindChoice(row, { title, options = [], value, onChange } = {}) {
  let out = row.querySelector('.row-value');
  if (!out) { out = el('span', 'row-value'); row.append(out); }
  if (!row.hasAttribute('data-chevron')) row.setAttribute('data-chevron', '');
  if (!row.hasAttribute('aria-haspopup')) row.setAttribute('aria-haspopup', 'menu');
  const api = {
    value,
    set(v) { api.value = v; const o = options.find((x) => Object.is(x.value, v)); out.textContent = o ? (o.short ?? o.label) : ''; },
  };
  api.set(value);
  row.addEventListener('click', async () => {
    const v = await choose(row, { title: title ?? row.querySelector('.row-title')?.textContent ?? '', options, value: api.value });
    if (v === null || Object.is(v, api.value)) return;
    api.set(v);
    onChange?.(v);
  });
  return api;
}

/**
 * Keeps a range input's filled track (--fill) in step with its value; works with .slider.
 * Call the returned function after setting `input.value` from code (playback progress).
 */
export function bindRange(input) {
  const update = () => {
    const min = Number(input.min || 0), max = Number(input.max || 100), v = Number(input.value);
    const pct = max > min ? Math.min(100, Math.max(0, ((v - min) / (max - min)) * 100)) : 0;
    input.style.setProperty('--fill', pct + '%');
  };
  input.addEventListener('input', update);
  update();
  return update;
}

const artCache = new Map();
/**
 * The colour of a picture, as [r, g, b]: the average of its pixels, weighted toward saturated
 * ones and capped in lightness so white text on it stays readable. Resolves null when the picture
 * can't be read (a load error, or another origin without CORS). Cached by URL.
 */
export function artColor(src) {
  if (!src) return Promise.resolve(null);
  if (artCache.has(src)) return Promise.resolve(artCache.get(src));
  return new Promise((resolve) => {
    const img = new Image();
    img.decoding = 'async';
    img.onload = () => {
      let rgb = null;
      try {
        const c = document.createElement('canvas'); c.width = c.height = 24;
        const ctx = c.getContext('2d', { willReadFrequently: true });
        ctx.drawImage(img, 0, 0, 24, 24);
        const d = ctx.getImageData(0, 0, 24, 24).data;
        let r = 0, g = 0, b = 0, w = 0;
        for (let i = 0; i < d.length; i += 4) {
          if (d[i + 3] < 32) continue; // ignore transparent pixels
          const mx = Math.max(d[i], d[i + 1], d[i + 2]), mn = Math.min(d[i], d[i + 1], d[i + 2]);
          const k = 1 + 4 * (mx - mn) / 255;
          r += d[i] * k; g += d[i + 1] * k; b += d[i + 2] * k; w += k;
        }
        if (w) {
          rgb = [r / w, g / w, b / w];
          const lum = 0.2126 * rgb[0] + 0.7152 * rgb[1] + 0.0722 * rgb[2];
          if (lum > 150) rgb = rgb.map((v) => v * 150 / lum);
          rgb = rgb.map((v) => Math.round(v));
        }
      } catch { rgb = null; /* a tainted canvas: another origin without CORS */ }
      artCache.set(src, rgb);
      resolve(rgb);
    };
    img.onerror = () => resolve(null);
    img.src = src;
  });
}

/**
 * Sets --art and --art-deep (RGB triplets, see TOKENS.md) on `target` (default <html>) from
 * [r, g, b]; null clears them back to the theme's defaults. `deep` (0..1) darkens --art-deep.
 */
export function setArtColor(rgb, target = document.documentElement, { deep = 0.42 } = {}) {
  const st = target.style;
  if (!Array.isArray(rgb) || rgb.length !== 3 || !rgb.every((v) => Number.isFinite(v))) {
    st.removeProperty('--art'); st.removeProperty('--art-deep'); return;
  }
  const c = rgb.map((v) => Math.min(255, Math.max(0, Math.round(v))));
  st.setProperty('--art', c.join(' '));
  st.setProperty('--art-deep', c.map((v) => Math.round(v * deep)).join(' '));
}

/**
 * Swipe gestures on `target` with pointer events (touch, pen and mouse): swipeable(el,
 * {onLeft, onRight, onDown, onTap, follow}). The element (or `follow`) moves with the finger and
 * springs back. Presses that start on a button or field keep their own behaviour, unless that
 * button has [data-swipe-through]. Returns an unbind function.
 */
export function swipeable(target, { onLeft, onRight, onDown, onTap, follow } = {}) {
  const mover = follow || target;
  let id = null, x0 = 0, y0 = 0, dx = 0, dy = 0, t0 = 0;
  const reset = () => { mover.style.transition = ''; mover.style.transform = ''; mover.style.opacity = ''; };
  const down = (e) => {
    if (e.button || e.target.closest('button:not([data-swipe-through]), input, select, textarea, a')) return;
    id = e.pointerId; x0 = e.clientX; y0 = e.clientY; dx = dy = 0; t0 = performance.now();
    mover.style.transition = 'none';
  };
  const move = (e) => {
    if (e.pointerId !== id) return;
    dx = e.clientX - x0; dy = e.clientY - y0;
    const horizontal = Math.abs(dx) > 8 && Math.abs(dx) > Math.abs(dy) && (onLeft || onRight);
    const downward = onDown && dy > 8 && dy > Math.abs(dx);
    if (!horizontal && !downward) return;
    try { target.setPointerCapture(id); } catch { /* the pointer may already be gone */ }
    if (horizontal) { mover.style.transform = 'translateX(' + dx + 'px)'; mover.style.opacity = String(1 - Math.min(0.6, Math.abs(dx) / 300)); }
    else mover.style.transform = 'translateY(' + dy + 'px)';
  };
  const end = (e) => {
    if (e.pointerId !== id) return;
    id = null; reset();
    if (Math.abs(dx) > 56 && Math.abs(dx) > Math.abs(dy)) (dx < 0 ? onLeft : onRight)?.(e);
    else if (onDown && dy > 80 && dy > Math.abs(dx)) onDown(e);
    else if (onTap && e.type === 'pointerup' && Math.abs(dx) < 8 && Math.abs(dy) < 8 && performance.now() - t0 < 500) onTap(e);
  };
  target.addEventListener('pointerdown', down);
  target.addEventListener('pointermove', move);
  target.addEventListener('pointerup', end);
  target.addEventListener('pointercancel', end);
  return () => {
    reset();
    target.removeEventListener('pointerdown', down); target.removeEventListener('pointermove', move);
    target.removeEventListener('pointerup', end); target.removeEventListener('pointercancel', end);
  };
}

// ---- theme and settings ----
const SETTING_KEY = 'sol-settings';
const SETTINGS = { density: ['compact'], radius: ['square'], glass: ['off'], font: ['inter', 'mono'] }; // "system" is the default and sets nothing: a theme's own font (Terminal's monospace) must show

/**
 * Applies appearance settings to <html>: {scheme: 'auto'|'light'|'dark', accent: '#rrggbb' | '',
 * density: 'comfortable'|'compact', radius: 'rounded'|'square', glass: 'on'|'off',
 * font: 'system'|'inter'|'mono'}. Unknown or default values remove the attribute. Remembered per
 * origin so the next page paints right away. Only the keys present are changed.
 */
export function applySettings(s = {}) {
  const root = document.documentElement;
  if ('scheme' in s) { if (s.scheme === 'light' || s.scheme === 'dark') root.setAttribute('data-theme', s.scheme); else root.removeAttribute('data-theme'); }
  for (const k of Object.keys(SETTINGS)) {
    if (!(k in s)) continue;
    if (SETTINGS[k].includes(s[k])) root.setAttribute('data-' + k, s[k]); else root.removeAttribute('data-' + k);
  }
  if ('accent' in s) { if (/^#[0-9a-f]{3,8}$/i.test(s.accent || '')) root.style.setProperty('--tint', s.accent); else root.style.removeProperty('--tint'); }
  let all = {};
  try { all = JSON.parse(store.get(SETTING_KEY) || '{}'); } catch { all = {}; }
  store.set(SETTING_KEY, JSON.stringify({ ...all, ...s }));
}

/** Sets the colour scheme: "light", "dark", or "auto" (follow the system). Remembered per origin. */
export function setTheme(theme) {
  applySettings({ scheme: theme });
  store.set('sol-theme', theme);
}

/**
 * Loads the active theme (/_sol/theme.css) after every other stylesheet. A 404 (no theme
 * set, or a page not served by the daemon) is ignored: the link is simply removed.
 */
export function loadTheme(href = '/_sol/theme.css') {
  if (document.getElementById('sol-theme')) return;
  const l = document.createElement('link');
  l.rel = 'stylesheet'; l.id = 'sol-theme'; l.href = href;
  l.addEventListener('error', () => l.remove());
  document.head.append(l);
}

try {
  const t = store.get('sol-theme'), saved = JSON.parse(store.get(SETTING_KEY) || '{}');
  if (t === 'light' || t === 'dark') document.documentElement.setAttribute('data-theme', t);
  if (saved && typeof saved === 'object') applySettings(saved);
} catch { /* a bad saved value is ignored */ }
// ?theme=light|dark forces a scheme for this page view only (screenshots, bug reports); nothing is remembered.
try { const q = new URLSearchParams(location.search).get('theme'); if (q === 'light' || q === 'dark') document.documentElement.setAttribute('data-theme', q); } catch { /* not in a page */ }
try { if (location.hostname.endsWith('.localhost')) document.documentElement.setAttribute('data-app', location.hostname.split('.')[0]); } catch { /* not in a page */ }
if (!document.querySelector('meta[name="sol-theme"][content="off"]')) loadTheme();

// One owner-only stream per UI. Keep the last good settings across disconnects.
export function followAppearance(detail) {
  if (!detail?.settings) return;
  const settings = { ...detail.settings };
  delete settings.wallpaper;
  if (['light', 'dark'].includes(new URLSearchParams(location.search).get('theme'))) delete settings.scheme;
  applySettings(settings);
  const old = document.getElementById('sol-theme');
  const next = el('link');
  next.rel = 'stylesheet';
  next.href = '/_sol/theme.css?v=' + Date.now();
  for (const stale of document.querySelectorAll('link[data-appearance]')) stale.remove();
  next.dataset.appearance = '';
  next.onload = () => { if (!next.isConnected) return; old?.remove(); delete next.dataset.appearance; next.id = 'sol-theme'; };
  next.onerror = () => {
    if (!next.isConnected) return;
    next.remove();
    if (['sol', 'paper', 'terminal', 'graphite'].includes(detail.name)) {
      if (old) old.href = '/kit/themes/' + detail.name + '.css';
      else loadTheme('/kit/themes/' + detail.name + '.css');
    }
  };
  document.head.append(next);
}

if (document.querySelector('sol-nav,sol-app-shell,meta[name="follow-sol"]') && globalThis.EventSource) {
  const stream = new EventSource('/_sol/v1/events?theme=1');
  stream.addEventListener('theme', (e) => {
    try { followAppearance(JSON.parse(e.data)); } catch { /* retain last good settings */ }
  });
}

export { SolNav, SolIcon, SolAvatar, SolAppIcon, SolRing, SolAppShell, SolList, SolDialog, SolSheet, SolToast };
