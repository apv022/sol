// The Sol app: Home, People, Devices, Inbox, Console and Settings (design/ADMIN.md). It reads the
// admin API on the same origin and stays current from /admin/v1/events (no polling). Every value
// from the API reaches the DOM through html`` (escaped). Dialogs live outside the re-rendered
// screens, so a live update never wipes a form you are typing in.
import { html, raw, render, esc } from '/sol.js';
import { applySettings, showMenu, toast } from '/kit/kit.js';
import { icons } from '/kit/icons.js';
import '/kit/qr.js';
import { solLogo, syncFavicon, watchFavicon } from './brand.js';
import { refreshPackages, packageRows, shortcutPNG, connectedGrants, deviceKey, hostedShortcuts, resolveShortcut } from '/android.js';
import { consolePage } from './console.js';
import { createHosting } from '/hosting.js';
import { createGateway } from '/gateway.js';
import { createAdmin, followAdmin } from '/admin.js';
import { instances, instanceControls, canLaunch, homeShortcut, registrationRow, pinActions, readPins, resolvePins, appArt, appTile, sideApp, appOpenKind } from '/grid.js';
import { profileCard, meView, avatarFileError, encodeAvatar } from '/profile.js';
import { websiteLinks, servicePanel, serviceRow, routingControls, requestRouting, exitControls } from '/solnet.js';
import { greetingFor, dateText, msToNextMinute, relTime, minutesLeft, parseRoute, WALLPAPERS, wallpaperOf, dashboardWallpaper, wallpaperFileError, accentChoice, storageView, isAndroidApp, AGENT_NAME_RE, agentScopes, agentCommand, callText, solnetCommands, SOLNET_PROXY_PORT } from '/util.js';

const $ = (id) => document.getElementById(id);
// The UI root forbids inline styles (CSP style-src 'self'): markup uses classes and data-var-*
// (sol.js render). Any violation is kept for the self-test to report.
const cspViolations = [];
document.addEventListener('securitypolicyviolation', (e) => cspViolations.push(`${e.violatedDirective}: ${e.blockedURI || 'inline'} ${e.sample || ''}`.trim()));
const phoneQ = matchMedia('(max-width: 760px)');

// ---------- state ----------

const KEYS = ['status', 'people', 'devices', 'apps', 'services', 'onions', 'tunnels', 'inbox', 'theme', 'themes', 'backup', 'agents', 'wallpapers', 'notifications'];
const state = Object.fromEntries(KEYS.map((k) => [k, null]));
let locked = false;
const freshKeys = new Set();
// A cached theme can belong to an earlier setting (or a different origin's session).
// The dashboard waits for this origin's authenticated theme reply before showing art.
let wallpaperReady = false;
let route = parseRoute(location.hash);
let consoleJump; // Keep names and private host addresses out of navigation history.

// Local data first: paint the last snapshot at once, then refresh.
const CACHE = 'sol-home-cache';
try { Object.assign(state, JSON.parse(localStorage.getItem(CACHE) || '{}')); } catch { /* optional */ }
state.apps = null; // Never launch from an old registration snapshot.
const saveCache = () => { if (locked) return; try { localStorage.setItem(CACHE, JSON.stringify(Object.fromEntries(KEYS.filter((k) => k !== 'backup' && k !== 'apps').map((k) => [k, state[k]])))); } catch { /* optional */ } };

// Signed out: nothing of the person's stays behind in this browser or on the page.
function lock() {
  locked = true;
  findReturn = findTarget = null;
  consoleJump = null;
  gateway.clear();
  hosting.clear();
  window.SolAndroid?.syncHostedShortcuts?.('[]');
  freshKeys.clear();
  pairedLaunchers.clear();
  try {
    for (const k of Object.keys(localStorage)) {
      if (k.startsWith('sol.instances.') || k.startsWith('sol.home.pins.')) localStorage.removeItem(k);
    }
  } catch { /* optional */ }
  for (const k of KEYS) state[k] = null;
  try { localStorage.removeItem(CACHE); } catch { /* optional */ }
  applyTheme(); draw();
}

const admin = createAdmin({ onUnauthorized: lock });
const fetchers = {
  status: () => admin.status(), people: () => admin.people(), devices: () => admin.devices(), apps: () => admin.apps(),
  services: () => admin.services(), onions: () => admin.onions(), tunnels: () => admin.tunnels(), inbox: () => admin.inbox(), theme: () => admin.theme(),
  themes: () => admin.themes(), backup: () => admin.backup(), agents: () => admin.agents(), wallpapers: () => admin.wallpapers(), notifications: () => admin.notifications(),
};
// Loads of one key can overlap (an event per change); only the newest answer is kept, or an older
// one arriving last would show stale data (appearance flipping back after quick changes).
const loadSeq = {};
// Keep previews separate from confirmed settings, including during event-stream refreshes.
const pendingSettings = new Set();
let saveQueue = Promise.resolve();
async function load(key) {
  const n = (loadSeq[key] = (loadSeq[key] || 0) + 1);
  try {
    const v = await fetchers[key]();
    if (locked || n !== loadSeq[key]) return; // a newer load of this key is on its way
    if (key === 'apps' && window.SolAndroid) refreshPackages(list(v), window.SolAndroid);
    freshKeys.add(key);
    state[key] = v;
    if (key === 'theme') { wallpaperReady = !!v?.settings; applyTheme(); }
    if (key === 'status') refreshSites(v?.solnet);
    if (key === 'devices') {
      for (const id of pairedLaunchers.keys()) {
        if (!list(v).some(d => d.id === id)) {
          pairedLaunchers.delete(id);
          try { localStorage.removeItem('sol.instances.host.' + id); } catch {}
        }
      }
      for (const d of list(v)) refreshPairedLauncher(d);
      syncShortcuts();
    }
    saveCache(); draw();
  } catch (e) { if (e.status !== 401) console.warn('load', key, e.message); }
}
window.addEventListener('sol-packages', () => {
  if (locked) return;
  updateRows = [];
  updateMessage = '';
  load('apps');
});
document.addEventListener('visibilitychange', () => {
  if (!document.hidden && !locked && window.SolAndroid?.packageIcon) load('apps');
});
const loadAll = () => Promise.all(KEYS.map(load));
const EVENT_KEYS = { status: ['status'], person: ['people'], device: ['devices', 'status'], session: ['status'], app: ['apps'], inbox: ['inbox'], service: ['services', 'status'], onion: ['onions'], tunnel: ['tunnels'], theme: ['theme', 'wallpapers'] };

// ---------- helpers ----------

const ic = (n) => html`<sol-icon name="${n}"></sol-icon>`;
const list = (v) => v || [];
const meName = () => meView(state.status).name;
const meAvatar = () => meView(state.status).avatar;
// The daemon picks the shown name (my petname for them, else their profile's, else their
// certificate's). A petname is an address label: older daemons only meant it when I renamed them.
const nameOf = (p) => p.display_name || (p.renamed && p.petname) || p.name || p.petname || p.id;
const fail = (e) => { if (e?.status !== 401) toast(e?.message || String(e), { kind: 'error' }); };
const act = async (fn, done) => { try { await fn(); if (done) toast(done); } catch (e) { fail(e); } };
const onlineDevices = (p) => list(p.devices).filter((d) => d.online).length;
const isOnline = (p) => p.online ?? onlineDevices(p) > 0;
const inboxCount = () => list(state.inbox).length;
const settings = () => Object.assign({}, state.theme?.settings, ...pendingSettings);

// ?theme=light|dark (kit) forces a scheme for this view; the saved setting must not undo it.
const FORCED_SCHEME = ['light', 'dark'].includes(new URLSearchParams(location.search).get('theme'));
function applyTheme() {
  const s = settings();
  applySettings({ ...(FORCED_SCHEME ? {} : { scheme: s.scheme || 'auto' }), accent: s.accent || '', density: s.density, radius: s.radius, glass: s.glass, font: s.font });
  syncFavicon();
  const wp = dashboardWallpaper(!locked && wallpaperReady ? {settings: s} : null);
  const el = $('wallpaper');
  el.hidden = !wp;
  for (const target of [document.documentElement, el]) {
    target.toggleAttribute('data-picture', !!wp && (wp.name === 'custom' || WALLPAPERS.includes(wp.name)));
    if (wp) target.setAttribute('data-wallpaper', wp.name);
    else target.removeAttribute('data-wallpaper');
  }
  // The image goes in through the CSSOM: the UI root's CSP forbids style attributes.
  if (wp?.id) el.style.setProperty('--wp-image', `url(/wallpapers/${wp.id})`); else el.style.removeProperty('--wp-image');
}

/**
 * Loads the active theme's stylesheet again under a new URL and drops the old link once the new one
 * is in, so a theme change shows at once without a flash. kit.js linked the first one.
 */
function swapThemeCss() {
  // A swap still loading is dropped for the newer one: two quick theme changes used to leave both
  // links in, and whichever loaded last won (often the older theme).
  for (const stale of document.querySelectorAll('link[data-theme-pending]')) stale.remove();
  const old = document.getElementById('sol-theme');
  const next = document.createElement('link');
  next.rel = 'stylesheet'; next.href = `/_sol/theme.css?v=${Date.now()}`;
  next.setAttribute('data-theme-pending', '');
  const done = () => { if (old && old !== next) old.remove(); next.removeAttribute('data-theme-pending'); next.id = 'sol-theme'; syncFavicon(); };
  next.addEventListener('load', done);
  next.addEventListener('error', () => next.remove());
  (old || document.head.lastElementChild).after(next);
}

// ---------- dialogs ----------

/** Opens a kit dialog/sheet. `build(root, close)` wires the body; returns the element. */
function dialog(heading, body, build) {
  const d = document.createElement('sol-dialog');
  d.setAttribute('heading', heading);
  render(d, body);
  document.body.append(d);
  const close = () => d.close();
  d.addEventListener('close', () => d.remove());
  queueMicrotask(() => { d.show(); build?.(d, close); });
  return d;
}

function confirmDialog({ title, text, action, danger = true, run }) {
  return dialog(title, html`<p>${text}</p><div class="dlg-actions"><button type="button" data-no>Cancel</button><button type="button" class="primary ${danger ? 'danger' : ''}" data-yes>${action}</button></div>`, (d, close) => {
    d.querySelector('[data-no]').focus();
    d.querySelector('[data-no]').onclick = close;
    d.querySelector('[data-yes]').onclick = async () => { close(); await act(run, null); };
  });
}

async function copy(text) {
  try { await navigator.clipboard.writeText(text); toast('Copied'); } catch { toast('Copy failed: select the link and copy it', { kind: 'error' }); }
}

/** A QR + link block shared by Add a person and Add my device. */
function shareBlock(invite, hint) {
  const mins = minutesLeft(invite.expires);
  return html`<div class="share-box">
    <sol-qr value="${invite.link}" label="${hint}"></sol-qr>
    <p class="muted flush">${hint}</p>
    <div class="link-line"><code>${invite.link}</code><button type="button" class="tinted" data-copy>${ic('copy')}Copy</button>
      ${typeof navigator.share === 'function' ? html`<button type="button" class="tinted" data-share>${ic('share')}Share</button>` : ''}</div>
    <small>One use, valid for ${mins} more minute${mins === 1 ? '' : 's'}.</small>
  </div>`;
}
function wireShare(d, invite, title) {
  d.querySelector('[data-copy]')?.addEventListener('click', () => copy(invite.link));
  d.querySelector('[data-share]')?.addEventListener('click', () => navigator.share({ title, url: invite.link }).catch(() => {}));
}

// Shown before a contact is made anonymous (the daemon's AnonymousWarning says the same).
const ANON_WARNING = 'From now on they only reach you over Tor and only learn your onion address. Any IP address of yours they have already seen can’t be taken back.';

function addPerson() {
  dialog('Add a person', html`<div class="form" id="ap"><div class="list"><div data-item><span class="grow">Anonymous<span class="row-sub">They reach you over Tor only and never learn your IP address</span></span><input type="checkbox" role="switch" id="ap-anon" aria-label="Anonymous"></div></div>
    <div id="ap-qr" class="share-box"><p class="muted">Making a link</p></div>
    <hr class="rule">
    <form id="ap-paste" class="form"><label>Or paste a link from them<input name="link" placeholder="sol://pair?..." autocomplete="off" autocapitalize="off" spellcheck="false" required></label>
    <div class="dlg-actions"><button class="primary" type="submit">Connect</button></div></form></div>`, async (d, close) => {
    const make = async () => {
      const anon = d.querySelector('#ap-anon').checked;
      render(d.querySelector('#ap-qr'), html`<p class="muted">Making a link</p>`);
      try {
        const inv = await admin.invite(false, anon);
        render(d.querySelector('#ap-qr'), shareBlock(inv, anon ? 'An anonymous link: it carries only your onion address.' : 'Ask them to scan this with Sol, or send them the link.'));
        wireShare(d, inv, 'Add me on Sol');
      } catch (e) { render(d.querySelector('#ap-qr'), html`<p class="muted">${e?.message || String(e)}</p>`); }
    };
    d.querySelector('#ap-anon').onchange = make;
    await make();
    d.querySelector('#ap-paste').onsubmit = async (ev) => {
      ev.preventDefault();
      const link = new FormData(ev.target).get('link').trim();
      try { await admin.pair(link); close(); toast('Connected'); load('people'); } catch (e) { fail(e); }
    };
  });
}

function addDevice() {
  dialog('Add my device', html`<div id="ad" class="share-box"><p class="muted">Making a link</p></div>`, async (d) => {
    try {
      const inv = await admin.invite(true);
      render(d.querySelector('#ad'), shareBlock(inv, 'Scan with your phone’s camera'));
      wireShare(d, inv, 'Add this device to my Sol');
    } catch (e) { fail(e); }
  });
}

function renameDialog(title, current, run) {
  dialog(title, html`<form class="form"><label>Name<input name="v" value="${current}" required autocomplete="off"></label><div class="dlg-actions"><button type="button" data-no>Cancel</button><button class="primary" type="submit">Save</button></div></form>`, (d, close) => {
    const input = d.querySelector('input'); input.focus(); input.select();
    d.querySelector('[data-no]').onclick = close;
    d.querySelector('form').onsubmit = async (ev) => { ev.preventDefault(); const v = input.value.trim(); close(); if (v) await act(() => run(v), 'Renamed'); };
  });
}

function deviceDialog(dev) {
  const me = dev.this;
  dialog(dev.name, html`<div class="form">
    <button type="button" data-services>Services</button>
    <div class="list"><div data-item><span class="grow">Anchor<span class="row-sub">Stays on, so others can always reach your data</span></span><input type="checkbox" role="switch" data-k="anchor" ${dev.anchor ? raw('checked') : ''} aria-label="Anchor"></div>
    <div data-item><span class="grow">Can manage Sol<span class="row-sub">Admin devices add and remove devices and change your profile. It must be online to get the key.</span></span><input type="checkbox" role="switch" data-k="admin" ${dev.admin ? raw('checked') : ''} ${me ? raw('disabled') : ''} aria-label="Can manage Sol"></div></div>
    <div class="dlg-actions spread"><button type="button" class="danger" data-rm ${me ? raw('disabled') : ''}>Remove</button><span class="inline-actions"><button type="button" data-rename>Rename</button><button type="button" class="primary" data-ok>Done</button></span></div></div>`, (d, close) => {
    d.querySelector('[data-services]')?.addEventListener('click', () => { close(); showServices(dev.id); });
    // A failed change (making an offline device an admin, say) puts the switch back.
    d.querySelectorAll('input[data-k]').forEach((i) => { i.onchange = () => act(async () => { try { await admin.updateDevice(dev.id, { [i.dataset.k]: i.checked }); } catch (e) { i.checked = !i.checked; throw e; } }, i.dataset.k === 'admin' ? (i.checked ? `${dev.name} can manage Sol` : `${dev.name} gives up its key when it next syncs; if it is lost or stolen, rotate your key with your backup words`) : null); });
    d.querySelector('[data-ok]').onclick = close;
    d.querySelector('[data-rename]').onclick = () => { close(); renameDialog('Rename device', dev.name, (name) => admin.updateDevice(dev.id, { name })); };
    d.querySelector('[data-rm]').onclick = () => { close(); confirmDialog({ title: `Remove ${dev.name}?`, text: 'It leaves your device list. You can add it again later.', action: 'Remove', run: () => removeDevice(dev) }); };
  });
}

/** Removes a device; one that still keeps files of this one asks a second time. */
async function removeDevice(dev, force) {
  try { await admin.removeDevice(dev.id, force); } catch (e) {
    if (force || e.code !== 'conflict') throw e;
    return confirmDialog({ title: `${dev.name} keeps your files`, text: e.message, action: 'Remove anyway', run: () => removeDevice(dev, true) });
  }
  toast('Removed');
}

function serviceDialog(target, old) {
  const dev = target || list(state.devices).find((d) => d.this);
  if (!dev) return;
  const people = dev.this ? list(state.people) : [];
  const enable = !old && dev.this && !state.status?.solnet?.enabled;
  if (old && (!dev.this || !freshKeys.has('people') || !freshKeys.has('services') || list(old.people).some(id => !people.some(p => p.id === id)))) {
    toast('Refresh services and contacts before editing.', {kind:'error'});
    return;
  }
  dialog(old ? 'Edit service' : 'Share a service', html`<form class="form" data-share-form>
    <p>From <strong>${dev.name}</strong> · ${dev.this ? 'This device' : 'Paired device'}<span class="row-sub wraps">${list(state.status?.solnet?.devices).find((v) => v.id === dev.id)?.host || ''}</span></p>
    <label>Name<input name="name" placeholder="git" required maxlength="32" pattern="[a-z0-9](?:[a-z0-9\\x2d]{0,30}[a-z0-9])?" autocomplete="off" autocapitalize="none"></label>
    <label>Port on ${dev.name}<input name="port" type="number" min="1" max="65535" required placeholder="3690" inputmode="numeric"></label>
    <label>Type<select name="protocol"><option value="http">Website (HTTP)</option><option value="tcp">TCP</option></select></label>
    <div>My devices (Solnet)<span class="row-sub">Share only a service you trust. Your devices can reach this port on ${dev.name}.</span></div>
    ${people.length ? html`<details><summary>Also share with contacts</summary>${people.map((p) => html`<label class="check"><input type="checkbox" name="p" value="${p.id}"> ${nameOf(p)}</label>`)} </details>` : ''}
    ${enable ? html`<p>Turning on Solnet also makes existing shares available to your devices.</p>` : ''}
    <div class="dlg-actions"><button type="button" data-no>Cancel</button><button class="primary" type="submit">${old ? 'Review changes' : enable ? 'Turn on Solnet and share' : 'Share'}</button></div></form>`, (d, close) => {
    d.querySelector('[data-no]').onclick = close;
    const form = d.querySelector('form');
    if (old) {
      form.elements.name.value = old.name;
      form.elements.name.readOnly = true;
      form.elements.port.value = old.port;
      form.elements.protocol.value = old.http ? 'http' : 'tcp';
      for (const box of form.querySelectorAll('[name=p]')) box.checked = list(old.people).includes(box.value);
      if (list(old.people).length) form.querySelector('details').open = true;
    }
    form.onsubmit = async (ev) => {
      ev.preventDefault();
      const f = new FormData(ev.target), btn = ev.target.querySelector('[type="submit"]');
      const s = { name: f.get('name').trim(), port: Number(f.get('port')), http: f.get('protocol') === 'http', people: f.getAll('p') };
      if (old) {
        const audience = s.people.map(id => nameOf(people.find(p => p.id === id)));
        close();
        confirmDialog({ title: 'Update ' + old.name + '?', action: 'Save changes',
          text: html`<strong>${dev.name}</strong> · ${old.http ? 'HTTP' : 'TCP'} ${old.port} → ${s.http ? 'HTTP' : 'TCP'} ${s.port}<br>
            Access after saving · My devices${audience.length ? ' + ' + audience.join(', ') : ' only'}.<br>
            Removed contacts lose access immediately. Changes can interrupt connections and invalidate existing routes. Review routes before enabling them again.`,
          run: async () => {
            if (locked || route.name !== 'console' || route.id !== 'services') return;
            await admin.updateService(old.name, {expected:old, port:s.port, http:s.http, people:s.people});
            await refreshShares(dev.id);
            toast('Service updated');
          } });
        return;
      }
      btn.disabled = true;
      try {
        if (enable) await admin.setSolnet(true);
        if (dev.this && s.people.length) await admin.addService(s);
        else await admin.shareService(dev.id, s, 'add');
        close();
        await refreshShares(dev.id);
        toast('Shared from ' + dev.name);
      } catch (err) { btn.disabled = false; fail(err); }
    };
  });
}

async function refreshShares(id) {
  await Promise.all([load('services'), load('status')]);
  if (directory?.id === id) await showServices(id);
}

function stopService(el) {
  const dev = list(state.devices).find((d) => d.id === el.dataset.device);
  if (!dev || (!dev.this && directory?.id !== dev.id)) return;
  const s = list(dev.this ? state.services : directory.services).find((v) => v.name === el.dataset.id);
  if (!s) return;
  const contacts = list(s.people).length;
  confirmDialog({ title: 'Stop sharing ' + s.name + '?', text: `Remove port ${s.port} on ${dev.name} from My devices${contacts ? ' and its selected contacts' : ''}? Open connections will close.`, action: 'Stop sharing', run: async () => {
    if (dev.this && contacts) await admin.removeService(s.name);
    else await admin.shareService(dev.id, s, 'remove');
    await refreshShares(dev.id);
  } });
}


function onionDialog() {
  dialog('Host on Tor', html`<form class="form"><p class="muted">Anyone who has the address can reach this port, without a Sol login: the service must protect itself. Tor must be on.</p>
    <label>Name<input name="name" placeholder="blog" required pattern="[a-z0-9][a-z0-9-]*" maxlength="32" autocomplete="off"></label>
    <label>Local port<input name="port" type="number" min="1" max="65535" placeholder="8080" required></label>
    <label>Port on the .onion (optional)<input name="onion_port" type="number" min="1" max="65535" placeholder="80"></label>
    <div class="dlg-actions"><button type="button" data-no>Cancel</button><button class="primary" type="submit">Host</button></div></form>`, (d, close) => {
    d.querySelector('[data-no]').onclick = close;
    d.querySelector('form').onsubmit = async (ev) => {
      ev.preventDefault();
      const f = new FormData(ev.target);
      const s = { name: f.get('name').trim(), port: Number(f.get('port')), onion_port: Number(f.get('onion_port')) || 0 };
      close();
      confirmDialog({ title:'Expose port ' + s.port + ' publicly?', action:'Host on Tor',
        text:'Anyone with the onion address can reach this port directly. Console route limits and private credentials do not apply.',
        run: async () => {
          if (locked || route.name !== 'console' || route.id !== 'routes') return;
          await admin.addOnion(s); await load('onions'); toast('Waiting for Tor to publish the address');
        } });
    };
  });
}

function tunnelDialog() {
  const opts = [];
  for (const p of list(state.people)) for (const s of list(p.shares_with_me)) if (s.kind === 'service') opts.push({ p, s });
  dialog('Open a service', opts.length ? html`<form class="form"><label>Service<select name="o">${opts.map((o, i) => html`<option value="${i}">${o.s.name} from ${nameOf(o.p)}</option>`)}</select></label>
    <label>Local port (optional)<input name="port" type="number" min="1" max="65535" placeholder="Pick one for me"></label>
    <div class="dlg-actions"><button type="button" data-no>Cancel</button><button class="primary" type="submit">Open</button></div></form>`
    : html`<p class="muted">Nobody shares a service with you yet.</p>`, (d, close) => {
    d.querySelector('[data-no]')?.addEventListener('click', close);
    const form = d.querySelector('form');
    if (form) form.onsubmit = async (ev) => {
      ev.preventDefault();
      const f = new FormData(ev.target), o = opts[Number(f.get('o'))];
      const t = { person: o.p.id, service: o.s.name }; if (f.get('port')) t.port = Number(f.get('port'));
      close(); await act(() => admin.openTunnel(t), 'Opened');
    };
  });
}

function backupFlow() {
  const words = list(state.backup?.words);
  if (!words.length) return;
  dialog('Your backup words', html`<p>These 24 words are the only way to restore your Sol if you lose every device. Write them down on paper and keep them private. Sol shows them once.</p>
    <ol class="words hidden" id="wl">${words.map((w) => html`<li>${w}</li>`)}</ol>
    <div class="dlg-actions"><button type="button" data-show>Show words</button><button type="button" class="primary" data-next disabled>I wrote them down</button></div>`, (d, close) => {
    const wl = d.querySelector('#wl');
    d.querySelector('[data-show]').onclick = () => { wl.classList.remove('hidden'); d.querySelector('[data-next]').disabled = false; };
    d.querySelector('[data-next]').onclick = () => { close(); confirmBackup(words); };
  });
}
function confirmBackup(words) {
  const idx = [...words.keys()].sort(() => Math.random() - .5).slice(0, 3).sort((a, b) => a - b);
  dialog('Check your backup', html`<form class="form"><p class="flush">Type these words from your list to confirm.</p>
    ${idx.map((i) => html`<label>Word ${i + 1}<input name="w${i}" autocomplete="off" autocapitalize="off" spellcheck="false" required></label>`)}
    <div class="dlg-actions"><button type="button" data-no>Cancel</button><button class="primary" type="submit">Confirm</button></div></form>`, (d, close) => {
    d.querySelector('[data-no]').onclick = close;
    d.querySelector('form').onsubmit = async (ev) => {
      ev.preventDefault();
      const f = new FormData(ev.target);
      if (!idx.every((i) => f.get('w' + i).trim().toLowerCase() === words[i].toLowerCase())) { toast('Those words do not match. Check your list.', { kind: 'error' }); return; }
      close(); await act(async () => { await admin.confirmBackup(); await load('backup'); }, 'Backup confirmed');
    };
  });
}

/** New agent key: name, what it may do, how long; then the key, shown once. */
async function newAgentDialog() {
  let apps = [];
  try { apps = await admin.actions(); } catch (e) { fail(e); return; }
  const group = (a) => html`<fieldset><legend>${a.name || a.id}</legend>
    <label class="check"><input type="checkbox" name="app" value="${a.id}"> All ${a.name || a.id} actions</label>
    <details class="adv"><summary>Pick single actions</summary>${list(a.actions).map((x) => html`<label class="check"><input type="checkbox" name="act" value="${x.name}" data-of="${a.id}"> <span><code class="inline">${x.name}</code>${x.effect === 'read' ? ' (read only)' : ''}</span></label>`)}</details></fieldset>`;
  dialog('New agent key', html`<form class="form"><label>Name<input name="name" placeholder="claude-laptop" required maxlength="64" autocomplete="off" autocapitalize="off" spellcheck="false"></label>
    <label>Expires<select name="days"><option value="7">in 7 days</option><option value="30" selected>in 30 days</option><option value="90">in 90 days</option></select></label>
    <label class="check"><input type="checkbox" name="all"> Everything: every action of every app</label>
    ${apps.map(group)}
    <div class="dlg-actions"><button type="button" data-no>Cancel</button><button class="primary" type="submit">Create key</button></div></form>`, (d, close) => {
    d.querySelector('[data-no]').onclick = close;
    d.querySelector('form').onsubmit = async (ev) => {
      ev.preventDefault();
      const f = new FormData(ev.target);
      const name = String(f.get('name')).trim();
      const scopes = agentScopes({ all: f.has('all'), apps: f.getAll('app'), actions: f.getAll('act') });
      if (!AGENT_NAME_RE.test(name)) { toast('A name is lowercase letters, digits, . _ -', { kind: 'error' }); return; }
      if (!scopes.length) { toast('Pick what the agent may do', { kind: 'error' }); return; }
      let res;
      try { res = await admin.newAgent({ name, scopes, days: Number(f.get('days')) }); } catch (e) { fail(e); return; }
      close(); load('agents');
      agentKeyDialog(res); // shown once; never put into state or the cache
    };
  });
}

function agentKeyDialog(res) {
  const name = res.agent?.name || 'agent', cmd = agentCommand(name, `./${name}.key`);
  dialog('Your agent key', html`<div class="form"><p class="flush">Copy it now: Sol shows this key once. Anyone with it can run <strong>${list(res.agent?.scopes).join(', ')}</strong> until it expires.</p>
    <textarea class="keybox" readonly rows="6" spellcheck="false" aria-label="Agent key">${res.key_file}</textarea>
    <div class="dlg-actions"><button type="button" class="tinted" data-copy-key>${ic('copy')}Copy key</button></div>
    <p class="flush"><strong>On this computer</strong> the key is already saved as <code class="inline">${res.path}</code>:</p>
    <div class="link-line"><code>${cmd.here}</code><button type="button" class="tinted" data-copy-here>${ic('copy')}Copy</button></div>
    <p class="flush"><strong>On another machine</strong> save the key as <code class="inline">${name}.key</code>, then:</p>
    <div class="link-line"><code>${cmd.elsewhere}</code><button type="button" class="tinted" data-copy-else>${ic('copy')}Copy</button></div>
    <div class="dlg-actions"><button type="button" class="primary" data-ok>Done</button></div></div>`, (d, close) => {
    d.querySelector('[data-copy-key]').onclick = () => copy(res.key_file);
    d.querySelector('[data-copy-here]').onclick = () => copy(cmd.here);
    d.querySelector('[data-copy-else]').onclick = () => copy(cmd.elsewhere);
    d.querySelector('[data-ok]').onclick = close;
  });
}

/** Add your own wallpaper: pick an image, upload it, make it the wallpaper. */
function addWallpaper() {
  const input = document.createElement('input');
  input.type = 'file'; input.accept = 'image/png,image/jpeg,image/webp';
  input.onchange = () => {
    const file = input.files?.[0];
    if (!file) return;
    const bad = wallpaperFileError(file);
    if (bad) { toast(bad, { kind: 'error' }); return; }
    act(async () => { const w = await admin.addWallpaper(file); await load('wallpapers'); await setSetting({ wallpaper: w.setting }); }, 'Wallpaper added');
  };
  input.click();
}

/** Puts a changed profile (`MeInfo`) into the status at once, so the screen shows it before the next event. */
async function withMe(p) {
  const me = await p;
  const st = state.status || {};
  return { ...st, me: { ...(st.me || {}), person: { ...(st.me?.person || {}), name: me.name }, profile: me } };
}

/** Change picture: pick an image, crop and shrink it to a small square here, upload it. */
function changePicture() {
  const input = document.createElement('input');
  input.type = 'file'; input.accept = 'image/*';
  input.onchange = () => {
    const file = input.files?.[0];
    const bad = avatarFileError(file);
    if (bad) { toast(bad, { kind: 'error' }); return; }
    act(async () => {
      let pic;
      try { pic = await encodeAvatar(file); } catch { throw new Error('Sol could not read that image'); }
      state.status = await withMe(admin.setAvatar(pic)); draw();
    }, 'Picture changed');
  };
  input.click();
}

/** "Remove Sol from this device": warns, asks for the person's name, then the daemon stops and serves setup here. */
function resetDialog() {
  const bk = state.backup || {}, me = meName();
  const warn = bk.confirmed ? '' : html`<p class="warn"><strong>You haven’t confirmed your backup words.</strong> Without them you can’t restore this identity on another device.</p>`;
  if (isAndroidApp() && typeof window.SolAndroid?.reset === 'function') {
    dialog('Remove Sol from this phone?', html`${warn}<p>Sol, its keys and the files stored on this phone are erased. Files your other devices have stay there and sync back if you add this phone again or restore.</p>
      <div class="dlg-actions"><button type="button" data-no>Cancel</button><button type="button" class="primary danger" data-yes>Remove</button></div>`, (d, close) => {
      d.querySelector('[data-no]').onclick = close;
      d.querySelector('[data-yes]').onclick = () => { close(); window.SolAndroid.reset(); };
    });
    return;
  }
  dialog('Remove Sol from this device?', html`${warn}<p>Sol stops here and opens setup, where you can start new, add this computer to your Sol, or restore from your backup words. Your identity is moved aside, not deleted, and <code>${state.status?.files || 'your synced folder'}</code> is left as it is.</p>
    <form class="form"><label>Type your name (${me}) to confirm<input name="c" autocomplete="off" required></label>
    <div class="dlg-actions"><button type="button" data-no>Cancel</button><button class="primary danger" type="submit">Remove</button></div></form>`, (d, close) => {
    d.querySelector('[data-no]').onclick = close;
    d.querySelector('form').onsubmit = async (ev) => {
      ev.preventDefault();
      try {
        const r = await admin.reset(new FormData(ev.target).get('c'));
        close();
        stream?.close?.();
        locked = false;
        render(document.body, html`<main class="setup"><div class="setup-card glass">${solLogo('locked-logo')}<h1>Removing Sol…</h1><p class="muted">Setup opens in a moment.</p></div></main>`);
        // The daemon stops and the setup server takes over this address: wait for it, then go.
        for (let i = 0; i < 100; i++) {
          await new Promise((x) => setTimeout(x, 300));
          try { const s = await fetch('/admin/v1/status', { cache: 'no-store' }); if (s.status === 404) { location.replace(r.setup); return; } } catch { /* between servers */ }
        }
        location.replace(r.setup);
      } catch (e) { fail(e); }
    };
  });
}

// ---------- views ----------

function personRow(p) {
  const on = isOnline(p), n = onlineDevices(p);
  // Per-device presence only when they chose to show me their devices (PROTOCOL.md §Device privacy).
  const online = p.devices_shown && n ? `Online on ${n} device${n === 1 ? '' : 's'}` : 'Online';
  return html`<a data-item data-chevron href="#/people/${encodeURIComponent(p.id)}"><sol-avatar name="${nameOf(p)}" id="${p.id}" src="${p.avatar || ''}" ${on ? raw('online') : ''}></sol-avatar>
    <span class="grow"><span class="row-title">${nameOf(p)}</span><span class="row-sub">${on ? online : (p.last_seen ? `Last seen ${relTime(p.last_seen)}` : 'Offline')}${p.anonymous ? ' · Anonymous' : ''}</span></span></a>`;
}

function pageHead(title, actions = '', back = '') {
  return html`<header class="page-head">${back ? html`<a class="btn plain back" href="${back}" aria-label="Back" title="Back">${ic('back')}</a>` : ''}<div class="grow"><h1>${title}</h1></div>${actions}</header>`;
}

function peopleView() {
  const ppl = list(state.people);
  return html`<div class="page">${pageHead('People', html`<button class="primary" type="button" data-act="add-person">${ic('plus')}Add a person</button>`)}
    ${ppl.length ? html`<div class="list">${ppl.map(personRow)}</div>` : html`<div class="empty"><h3>Just you so far</h3><p>Add a person to share files, notes and more, privately and directly.</p><button class="primary" type="button" data-act="add-person">Add a person</button></div>`}</div>`;
}

function shareRow(s) {
  const open = s.url ? html`<a class="btn tinted" href="${s.url}">Open</a>` : '';
  return html`<div data-item><span class="row-icon">${ic(s.kind === 'service' ? 'globe' : s.kind === 'folder' ? 'folder' : 'grid')}</span><span class="grow"><span class="row-title">${s.name}</span><span class="row-sub">${s.kind || 'app'}</span></span>${open}</div>`;
}

function personView(id) {
  const p = list(state.people).find((x) => x.id === id);
  if (!p) return html`<div class="page">${pageHead('Person', '', '#/people')}<div class="empty"><h3>Not found</h3><p>This person is not in your contacts any more.</p></div></div>`;
  const on = isOnline(p);
  return html`<div class="page">${pageHead('', '', '#/people')}
    <div class="person-head"><sol-avatar name="${nameOf(p)}" id="${p.id}" size="84px" src="${p.avatar || ''}" ${on ? raw('online') : ''}></sol-avatar><h1>${nameOf(p)}</h1>
      <span class="muted">${p.name_source === 'petname' || (!p.name_source && p.renamed) ? `${p.profile_name || p.name} · ` : ''}<span class="${on ? 'dot-online' : 'dot-off'}"></span>${on ? 'Online' : `Last seen ${relTime(p.last_seen)}`}</span>
      <div class="person-actions">${messageLink(p)}<button type="button" data-act="rename-person" data-id="${p.id}">${ic('edit')}Rename</button><button type="button" class="danger" data-act="unpair" data-id="${p.id}">Unpair</button></div></div>
    <section class="section"><h3 class="group-title">Privacy</h3><div class="list"><div data-item><span class="grow">Anonymous<span class="row-sub">${p.anonymous ? 'Tor only, both ways: they only know your onion address' : 'Off: the fastest path (WireGuard, then direct, Tor last)'}</span></span><input type="checkbox" role="switch" data-anon="${p.id}" aria-label="Anonymous" ${p.anonymous ? raw('checked') : ''}></div>
      <div data-item class="wrap"><span class="grow">Show my devices<span class="row-sub wraps">${p.show_devices ? `${nameOf(p)} sees your device names and which of them are online` : `Off: ${nameOf(p)} sees only whether you are online, not which devices you have`}</span></span><input type="checkbox" role="switch" data-showdev="${p.id}" aria-label="Show my devices" ${p.show_devices ? raw('checked') : ''}></div></div></section>
    ${p.devices_shown ? html`<section class="section"><h3 class="group-title">Their devices</h3><div class="list">${list(p.devices).map((d) => html`<div data-item><span class="row-icon">${ic('device')}</span><span class="grow"><span class="row-title">${d.name}</span><span class="row-sub">${d.online ? 'Online' : 'Offline'}</span></span>${d.anchor ? html`<span class="badge tint">Anchor</span>` : ''}</div>`)}</div></section>` : ''}
    <section class="section"><h3 class="group-title">Shared with me</h3>${list(p.shares_with_me).length ? html`<div class="list">${p.shares_with_me.map(shareRow)}</div>` : html`<div class="list"><div data-item class="muted">Nothing yet</div></div>`}</section>
    <section class="section"><h3 class="group-title">I share with them</h3>${list(p.i_share).length ? html`<div class="list">${p.i_share.map(shareRow)}</div>` : html`<div class="list"><div data-item class="muted">Nothing yet</div></div>`}</section></div>`;
}

/**
 * "Message" on a person page: Raychat's conversation with them, when Raychat is installed here.
 * The web app opens it by hash (#<person id>); the Android app opens Raychat itself.
 */
function messageLink(p) {
  const rc = list(state.apps).find((a) => a && a.id === 'raychat');
  if (!rc) return '';
  const kind = appOpenKind(rc);
  if (kind === 'web') return html`<a class="btn primary" href="${rc.url}#${encodeURIComponent(p.id)}">${ic('send')}Message</a>`;
  if (kind === 'native') return html`<button type="button" class="primary" data-act="open-native" data-id="raychat" data-peer="${p.id}">${ic('send')}Message</button>`;
  return '';
}

let directory = null;
async function showServices(id) {
  if (list(state.devices).some((d) => d.id === id && d.this)) {
    directory = { id, local: true, manage: true }; draw(); return;
  }
  const current = directory = { id, state: 'loading', reachable: list(state.status?.solnet?.devices).find((d) => d.id === id)?.reachable };
  draw();
  const net = state.status?.solnet;
  if (!net?.enabled || !list(net.devices).some((d) => d.id === id && d.online)) return;
  let reply;
  try { reply = await admin.solnetServices(id); } catch { reply = { state: 'unavailable' }; }
  if (directory === current) { directory = { ...reply, id, reachable: current.reachable }; draw(); }
}

function devicesView() {
  const ds = list(state.devices);
  return html`<div class="page">${pageHead('Devices', html`<button class="primary" type="button" data-act="add-device">${ic('plus')}Add my device</button>`)}
    <div class="list">${ds.map((d) => html`<button data-item data-chevron type="button" data-act="device" data-id="${d.id}"><span class="row-icon">${ic(/phone/i.test(d.name) ? 'phone' : 'device')}</span>
      <span class="grow"><span class="row-title">${d.name}</span><span class="row-sub"><span class="${d.online ? 'dot-online' : 'dot-off'}"></span>${d.online ? 'Online' : `Last seen ${relTime(d.last_seen)}`}</span></span>
      ${d.this ? html`<span class="badge tint">This device</span>` : ''}${d.anchor ? html`<span class="badge">Anchor</span>` : ''}</button>
      <button data-item type="button" data-services-for="${d.id}" aria-expanded="${directory?.id === d.id}">${ic('link')}Shared Services on ${d.name}</button>
      ${directory?.id === d.id ? servicePanel(d, state.status?.solnet, d.this ? { ...directory, services: state.services } : directory) : ''}`)}</div>
    <p class="group-footer">An anchor is a device that stays on and keeps your data available to the people you share it with.</p>
    ${solnetView((state.status || {}).solnet)}
    ${exitControls(state.status?.solnet, ds, exitBusy)}
    ${location.origin === 'https://home.sol' ? html`<a class="btn" href="http://localhost:${state.status?.solnet?.ui_port}/?local=1#/devices">Open local routing controls</a>` : ''}</div>`;
}

function inboxItem(i, mini = false) {
  // Only an open approval is answered; a notice or an answered approval is dismissed (removed).
  const open = (i.kind || 'approval') === 'approval' && !i.answer;
  const approval = open;
  const actions = html`<span class="${mini ? 'mini-actions' : 'inline-actions'}">${open ? html`<button class="primary" type="button" data-act="approve" data-id="${i.id}">Approve</button><button type="button" data-act="deny" data-id="${i.id}">Deny</button>` : html`<button type="button" class="ghost dismiss" data-act="dismiss" data-id="${i.id}" aria-label="Dismiss ${i.title}" title="Dismiss">${ic('close')}</button>`}</span>`;
  return mini
    ? html`<div class="mini ${open ? '' : 'notice'}"><span><span class="row-title">${i.title}</span><span class="row-sub">${i.app} · ${relTime(i.time)}</span></span>${actions}</div>`
    : html`<div data-item class="wrap"><span class="grow"><span class="row-title wraps">${i.title}</span><span class="row-sub wraps">${i.body || ''}</span>${approval && !i.answer && i.action ? html`<span class="row-sub wraps"><code class="inline">${callText(i.action)}</code></span>` : ''}<span class="row-sub">${i.app} · ${relTime(i.time)}</span></span>${actions}</div>`;
}
function inboxView() {
  const items = list(state.inbox);
  const clearable = items.some((i) => (i.kind || 'approval') !== 'approval' || i.answer);
  return html`<div class="page">${pageHead('Inbox', clearable ? html`<button type="button" data-act="clear-inbox">Clear all</button>` : '')}${items.length ? html`<div class="list">${items.map((i) => inboxItem(i))}</div>` : html`<div class="empty"><h3>All caught up</h3><p>Requests from your apps and the people you share with appear here.</p></div>`}</div>`;
}

function sharingView() {
  const svcs = list(state.services), tns = list(state.tunnels);
  const who = (id) => { const p = list(state.people).find((x) => x.id === id); return p ? nameOf(p) : id; };
  const local = list(state.devices).find((d) => d.this);
  return html`<div>
    <header class="console-heading"><h2>Shared services</h2><button type="button" class="primary" data-act="add-service">${ic('plus')}Share a service</button></header>
    <p class="console-note">Private Share gives your devices and selected contacts encrypted access to a local port. It creates no public route.</p>
    <div class="list section">${local && svcs.length ? svcs.map(v => serviceRow(local, state.status?.solnet, v, true, ['My devices', ...list(v.people).map(who)].join(' + '))) : html`<div data-item class="muted">Nothing shared</div>`}
      <a data-item data-chevron href="#/devices">${ic('device')}Services on my other devices</a></div>
    <section class="section"><h3 class="group-title">Tunnels I opened</h3>${tns.length ? html`<div class="list">${tns.map((t) => html`<div data-item><span class="row-icon">${ic('link')}</span><span class="grow"><span class="row-title">${t.service} from ${who(t.person)}</span><span class="row-sub"><code>127.0.0.1:${t.port}</code> · ${t.state}</span></span>${t.http ? html`<a class="btn tinted" href="http://127.0.0.1:${t.port}/">Open</a>` : ''}<button type="button" data-act="close-tunnel" data-id="${t.id}">Close</button></div>`)}</div>` : html`<div class="list"><div data-item class="muted">No tunnels open</div></div>`}
      <p class="group-footer"><button type="button" class="tinted" data-act="open-tunnel">${ic('plus')}Open a service</button></p></section></div>`;
}

function directOnions() {
  const onions = list(state.onions);
  return html`<div class="direct-onions">
    <header class="console-heading"><h2>Direct public Tor ports</h2></header>
    <p class="console-note">Anyone with the address can reach the port. These direct connections bypass all managed route controls.</p>
    <section class="section">${onions.length ? html`<div class="list">${onions.map((o) => html`<div data-item><span class="row-icon">${ic('globe')}</span><span class="grow"><span class="row-title">${o.name}</span><span class="row-sub">Port ${o.port} · ${o.address ? html`<code>${o.address}${o.onion_port && o.onion_port !== 80 ? ':' + o.onion_port : ''}</code>` : 'getting its address from Tor…'}</span></span>${o.address ? html`<button type="button" data-act="copy-onion" data-id="${o.address}${o.onion_port && o.onion_port !== 80 ? ':' + o.onion_port : ''}">Copy</button>` : ''}<button class="danger" type="button" data-act="rm-onion" data-id="${o.name}">Remove</button></div>`)}</div>` : html`<div class="list"><div data-item class="muted">No public ports</div></div>`}
      <p class="group-footer"><button type="button" class="tinted" data-act="add-onion">${ic('plus')}Host on Tor</button></p></section>
</div>`;
}

const ACCENTS = ['#E8A100', '#FF6B4A', '#E0489B', '#8E5CF7', '#0A84FF', '#1FB5A0', '#34C759'];
const seg = (key, opts, cur, label = key) => html`<div class="segmented" role="group" aria-label="${label}">${opts.map(([v, l]) => html`<button type="button" data-set="${key}" data-v="${v}" aria-pressed="${cur === v}">${l}</button>`)}</div>`;
const wallpaperLabel = id => id[0].toUpperCase() + id.slice(1);

// Solnet (design/SOLNET.md): this device's opt-in private network with my other devices. User
// mode: programs reach my devices through the SOCKS5 proxy and `sol nc`; system routing (opt-in,
// the OS's permission once) adds an interface for only my /48 and a .sol resolver, so every
// program does. My devices reach only this device's shared services (Console → Services), never
// anything else.
let exitBusy = false;
let routingBusy = false, routingFeedback = '';
function solnetView(network) {
  if (!network) return '';
  const on = network.enabled, devs = list(network.devices), svcs = list(network.services);
  const routing = network.routing === 'system' ? 'System route active. Links use private addresses when name resolution is unavailable.'
    : network.routing === 'user' ? 'Running in user mode. Open websites from Services on your devices.'
    : network.routing === 'error' ? `Not running: ${network.detail || 'the network stack did not start'}.` : '';
  const sysSub = !on ? 'Turn on Solnet to use system routing.' : network.routing === 'system' ? html`Interface <code>${network.interface}</code>, only <code>${network.prefix}</code>. Names: ${network.resolver || 'not set'}.`
    : network.system && network.system_error ? `Not running: ${network.system_error}`
    : 'Lets ssh, git and browsers reach your devices by .sol name with no proxy. Routes only your private network, never other traffic. Requires system permission.';
  const reach = (d) => d.this ? 'Here' : d.reachable ? `Reachable over Solnet${d.path ? ` (${d.path})` : ''}`
    : d.online ? 'Connected to Sol, no Solnet route' : 'Not connected';
  const row = (d) => {
    const cmd = solnetCommands(d.alias || d.host, network.proxy);
    return html`<div data-item class="wrap solnet-dev"><span class="row-icon">${ic(/phone/i.test(d.name) ? 'phone' : 'device')}</span>
    <span class="grow"><span class="row-title wraps">${d.name}${d.this ? html` <span class="badge tint">This device</span>` : ''}</span>
      <span class="row-sub wraps"><code>${d.alias || d.host}</code></span>
      <span class="row-sub wraps"><code>${d.address}</code> · <span class="${d.reachable ? 'dot-online' : 'dot-off'}"></span>${reach(d)}</span>
      ${d.this ? '' : html`<span class="row-sub wraps"><code>${cmd.ssh}</code></span>`}</span>
    <button type="button" class="tinted" data-copy-solnet="${d.alias || d.host}" aria-label="Copy ${d.alias || d.host}">${ic('copy')}Copy name</button>
    ${d.this ? '' : html`<button type="button" data-copy-solnet="${cmd.ssh}" aria-label="Copy the ssh command for ${d.name}">${ic('copy')}Copy ssh</button>`}</div>`;
  };
  const proxyOn = network.proxy_port > 0;
  const proxySub = network.proxy ? html`Listening on <code>${network.proxy}</code> for your OS user only. Browsers using SOCKS5 hostname resolution can open <code>http://home.sol</code> to reach this device’s Sol home. curl: <code>${solnetCommands('NAME.sol', network.proxy).curl}</code>`
    : network.proxy_error ? `Not running: ${network.proxy_error}.` : proxyOn ? `Port ${network.proxy_port}, starts with Solnet.`
    : 'A SOCKS5 proxy on this computer for programs that support one (browsers, curl, git). ssh needs no proxy: use sol nc.';
  return html`<section class="section"><h3 class="group-title">Private network <span class="badge">Preview</span></h3><div class="list">
    <div data-item><span class="grow">Solnet on this device<span class="row-sub wraps">${on ? routing || 'Your devices have stable private addresses and .sol names.' : 'A private network between your own devices, like a home network that follows you, with a stable address and .sol name for each. Never contacts. Turning it on shares nothing new.'}</span></span>
      <input type="checkbox" role="switch" data-solnet aria-label="Solnet on this device" ${on ? raw('checked') : ''}></div>
    ${on ? html`<div data-item><span class="grow">Proxy<span class="row-sub wraps">${proxySub}</span></span>
      <input type="checkbox" role="switch" data-solnet-proxy aria-label="Solnet proxy" ${proxyOn ? raw('checked') : ''}></div>` : ''}
    <div data-item><span class="grow">System routing<span class="row-sub wraps">${sysSub}</span></span>
      <input type="checkbox" role="switch" data-solnet-system aria-label="Solnet system routing" ${!on ? raw('disabled') : (network.routing === 'system' || (network.system && network.authorization === 'sudo')) ? raw('checked') : ''}></div>
    ${routingControls(network, routingBusy, routingFeedback)}
    ${on ? devs.map(row) : ''}</div>
    ${on ? html`<h3 class="group-title">Services shared from this device</h3><div class="list">${svcs.length
      ? svcs.map((v) => html`<div data-item><span class="row-icon">${ic('link')}</span><span class="grow"><span class="row-title">${v.name}</span><span class="row-sub">Port ${v.port}</span></span></div>`)
      : html`<div data-item class="muted">None. Your other devices reach only the services this device shares (for ssh: a service on port 22).</div>`}</div>
      <p class="group-footer"><a href="#/console/services">Manage shared services on Console → Services</a></p>` : ''}
    ${on && network.prefix ? html`<p class="group-footer">Your network: <code>${network.prefix}</code>. Each device turns Solnet on for itself.</p>` : ''}</section>`;
}

let updateRows = [], updateMessage = '', updateBusy = false;

function updateView() {
  return html`<section class="section"><h3 class="group-title">Updates</h3>
    <button type="button" class="plain" data-act="check-latest" data-terms="software upgrade version refresh" ${updateBusy ? raw('disabled') : ''}>${ic('refresh')}Check for updates</button>
    <div class="list">
    ${updateRows.map((r) => html`<div data-item class="wrap">
      <span class="grow"><span class="row-title wraps">${r.ID} · ${r.Installed}</span>
      <span class="row-sub wraps">${r.Available || r.Status}</span>
      ${r.Publisher ? html`<span class="row-sub wraps">Publisher · <code>${r.Publisher}</code></span>` : ''}</span>
      ${r.Offer ? html`<button type="button" data-act="install-latest" data-id="${r.ID}" ${updateBusy ? raw('disabled') : ''}>Install ${r.Available}</button>` : ''}
    </div>`)}</div>
    <p class="row-sub wraps" role="status">${updateMessage || 'Checks signed releases and connected Android app channels. Bundled apps update with Sol. Update hosted apps on their host from Apps.'}</p></section>`;
}

async function manualUpdate(id) {
  if (updateBusy) return;
  updateBusy = true;
  updateMessage = id ? 'Verifying the download…' : 'Checking signed releases…';
  draw();
  try {
    if (window.SolAndroid?.refreshUpdateVersions?.() === false) throw Error('Could not read installed Android versions.');
    if (!id) {
      updateRows = await admin.checkLatest();
      updateMessage = '';
      return;
    }
    const item = updateRows.find((r) => r.ID === id);
    const result = await admin.installLatest(id, item.Offer);
    if (result.APK) {
      if (!window.SolAndroid?.installUpdate?.(id, result.APK)) throw Error('Open Sol on Android to install.');
      updateMessage = 'Confirm the update in Android, then reopen the app.';
    } else if (id === 'sol') {
      updateMessage = 'Restarting Sol…';
      draw();
      // Bounded local health check after this explicit install only.
      for (let n = 0; n < 40; n++) {
        await new Promise((resolve) => setTimeout(resolve, 1000));
        try {
          const st = await admin.status();
          if (st.version?.replace(/^v/, '') === item.Available.replace(/^v/, '')) {
            if (st.solnet?.authorization) location.hash = '#/devices';
            location.reload(); return;
          }
        } catch { /* daemon is restarting */ }
      }
      throw Error('Sol did not return. Check restart.log and the saved .previous executable.');
    } else updateMessage = 'Installed ' + id + ' ' + item.Available;
    updateRows = updateRows.filter((r) => r !== item);
  } catch (err) { updateMessage = err.message; }
  finally { updateBusy = false; draw(); }
}

const hosting = createHosting({ admin, draw, dialog, confirmDialog, toast, fail, copy, section:() => route.id });
const gateway = createGateway({ admin, draw, dialog, confirmDialog, toast, fail, pageHead, copy });
const atHosting = () => !locked && route.name === 'console' && !['gateway','services'].includes(route.id);
const atGateway = () => !locked && route.name === 'console' && route.id === 'gateway';

function refreshHosting() {
  if (atHosting()) hosting.refresh();
  if (atGateway()) gateway.refresh();
}

function consoleView() {
  const content = atGateway() ? gateway.view({embedded:true}) :
    route.id === 'services' ? sharingView() :
    route.id === 'routes' ? html`${hosting.view()}${directOnions()}` : hosting.view();
  return consolePage(route.id, state.status?.me?.device?.name, content);
}

// A saved Inter preference stays in use until the owner picks another face.
// With no override, a custom theme can supply its own font.
function typeSettings(s) {
  const themeDefault = (!s.font || s.font === 'system') && state.theme?.name && state.theme.name !== 'sol';
  const font = themeDefault ? '' : ['serif', 'mono'].includes(s.font) ? s.font : 'sans';
  return html`<section class="section type-settings">
    <div class="type-head"><h3 class="group-title">Text &amp; spacing</h3>
      <button type="button" class="ghost" data-act="reset-type" aria-label="Reset font and density">Reset</button></div>
    <div class="list">
      <div data-item><span class="grow">Font${themeDefault ? html`<span class="row-sub">Theme default</span>` : ''}</span>
        ${seg('font', [['sans', 'Sans serif'], ['serif', 'Serif'], ['mono', 'Mono']], font, 'Font')}</div>
      <div data-item><span class="grow">Density</span>
        ${seg('density', [['comfortable', 'Comfortable'], ['compact', 'Compact']], s.density || 'comfortable', 'Density')}</div>
    </div></section>`;
}

function settingsView() {
  const s = settings(), st = state.status || {};
  const bk = state.backup || {};
  const grants = packageRows(connectedGrants(list(state.apps)));
  const acc = accentChoice(s.accent, ACCENTS);
  const wp = wallpaperOf(s.wallpaper, state.wallpapers);
  const customs = list(state.wallpapers).filter((c) => /^[a-f0-9]{16}$/.test(c.id));
  const inApp = isAndroidApp();
  return html`<div class="page">${pageHead('Settings')}
    ${st.upgrade ? html`<section class="section"><h3 class="group-title">Quantum-safe upgrade</h3><div class="list"><div data-item class="wrap"><span class="grow"><span class="row-title wraps">This Sol moved to post-quantum keys</span><span class="row-sub wraps">Your files, notes, tasks, calendars and settings came along${st.upgrade.entries_copied ? ` (${st.upgrade.entries_copied} entries of app data)` : ''}. Still to do: ${list(st.upgrade.redo).join('; ')}.</span></span></div></div></section>` : ''}
    ${finder('Search settings')}
    <div class="list section" data-results hidden></div>
    ${phoneQ.matches ? html`<div class="list section" data-filter="Devices Sharing pairing network services"><a data-item data-chevron href="#/devices"><span class="row-icon">${ic('device')}</span><span class="grow">Devices</span></a></div>` : ''}
    ${category('account', 'user', 'Account', 'Profile, picture and browser sessions', html`
    ${profileCard(st)}
    <section class="section"><h3 class="group-title">Browser sessions</h3><div class="list">${list(st.sessions).map((b) => html`<div data-item><span class="row-icon">${ic('globe')}</span><span class="grow"><span class="row-title">${b.client || b.name || 'Browser'}</span><span class="row-sub">Last used ${relTime(b.last_used)}</span></span>${b.current ? html`<span class="badge tint">This browser</span>${inApp ? '' : html`<button type="button" data-act="logout">Sign out of this browser</button>`}` : html`<button type="button" class="danger" data-act="revoke-session" data-id="${b.id}">Revoke</button>`}</div>`)}</div></section>
    `, 'name avatar photo sign out logout revoke')}
    ${category('appearance', 'sun', 'Appearance', 'Font, density, theme and wallpaper', html`
    ${typeSettings(s)}
    <section class="section"><div class="list">
      <div data-item><span class="grow">Look</span>${seg('scheme', [['auto', 'Auto'], ['light', 'Light'], ['dark', 'Dark']], s.scheme || 'auto')}</div>
      <div data-item><span class="grow">Accent</span><span class="swatches">${ACCENTS.map((c) => html`<button type="button" class="swatch" data-var-sw="${c}" data-set="accent" data-v="${c === ACCENTS[0] ? '' : c}" aria-label="Accent ${c}" aria-pressed="${acc.kind === 'swatch' && acc.value.toLowerCase() === (c === ACCENTS[0] ? '' : c.toLowerCase())}"></button>`)}
        <label class="swatch-pick" data-on="${acc.kind === 'custom'}" data-var-sw="${acc.kind === 'custom' ? acc.value : ACCENTS[0]}" title="Pick any colour"><input type="color" data-accent-picker value="${acc.kind === 'custom' ? acc.value : ACCENTS[0].toLowerCase()}" aria-label="Custom accent colour"></label></span></div>
      <div data-item><span class="grow">Corners</span>${seg('radius', [['rounded', 'Rounded'], ['square', 'Square']], s.radius || 'rounded')}</div>
      <label data-item><span class="grow">Glass<span class="row-sub">Translucent bars and panels</span></span><input type="checkbox" role="switch" data-toggle="glass" aria-label="Glass" ${s.glass === 'off' ? '' : raw('checked')}></label>
      <div data-item><span class="grow">Theme</span><select data-select="theme" class="fit" aria-label="Theme">${list(state.themes?.themes).map((t) => html`<option value="${t.name}" ${t.name === (state.theme?.name || state.themes?.active) ? raw('selected') : ''}>${t.title || t.name}</option>`)}</select></div></div></section>
    <section class="section wallpaper-picker"><h3 class="group-title">Wallpaper${!wp.id && !WALLPAPERS.includes(wp.name) ? ` · Current: ${wallpaperLabel(wp.name)}` : ''}</h3><div class="list">
      <div data-item><span class="grow">Add your own<span class="row-sub">PNG, JPEG or WebP, up to 15 MB</span></span><button type="button" class="tinted" data-act="add-wallpaper" data-terms="custom picture wallpaper photo background change upload">${ic('plus')}Choose image</button></div>
      <div class="wps">${WALLPAPERS.map(v => html`<div class="wps-item"><button type="button" data-set="wallpaper" data-v="${v}" aria-pressed="${wp.name === v}"><span class="wp" data-picture data-wallpaper="${v}"></span>${wallpaperLabel(v)}</button></div>`)}
      ${customs.map((c, n) => html`<div class="wps-item personal"><button type="button" data-set="wallpaper" data-v="${c.setting}" aria-pressed="${wp.id === c.id}"><span class="wp" data-picture data-wallpaper="custom" data-var-wp-image="url(/wallpapers/${c.id})"></span>Mine ${n + 1}</button><button type="button" class="wp-del" data-act="del-wallpaper" data-id="${c.id}" aria-label="Delete wallpaper ${n + 1}" title="Delete wallpaper">${ic('trash')}</button></div>`)}</div></div></section>
    `, 'font typeface typography sans serif mono text spacing accent density compact comfortable corners glass light dark look colour background')}
    <a hidden data-search-only class="category-link" href="#/apps" data-filter="Apps Home installed pinned shortcuts locations default device">${ic('grid')}Apps &amp; Home${ic('chevron')}</a>
    <a hidden data-search-only class="category-link" href="#/console" data-filter="Console Sharing Hosting Public WebSocket domain website publishing service route ingress Tor onion I2P">${ic('storage')}Console${ic('chevron')}</a>
    ${category('updates', 'refresh', 'Updates & about', 'Check for new versions of Sol and apps', html`
    ${updateView()}
    <section class="section"><h3 class="group-title">About</h3><div class="list"><div data-item><span class="grow">Version</span><span class="muted">${st.version ? `Sol ${st.version}` : 'Unknown'}</span></div></div></section>
    `, 'version release')}
    ${grants.length || window.SolAndroid?.revokeDeviceAccess ? category('access', 'lock', 'Permissions', 'Connected apps and device access', html`
    ${grants.length ? html`<section class="section"><h3 class="group-title">Connected apps</h3><div class="list">${grants.map(({app,grants:entries}) => html`<div data-item class="package-row">
      <span class="row-icon ext-icon">${appArt(app)}</span><div class="grow">
        <strong>${app.name || app.id}</strong>
        ${app.package ? html`<div class="row-sub wraps">${app.package}</div>` : ''}
        ${entries.map(a => html`<div class="grant">
          <span class="grow">Grant ${a.id}<span class="row-sub wraps">${list(a.scopes).join(', ') || 'no scopes'}</span></span>
          <button type="button" class="danger" data-act="rm-ext-app" data-id="${a.id}" data-name="${a.name || a.id}" aria-label="Remove ${a.name || a.id} grant ${a.id}" title="Remove access">${inApp ? ic('trash') : 'Remove'}</button>
        </div>`)}
      </div></div>`)}</div>
      <p class="group-footer">Apps on this device that you allowed to use Sol. Removing a grant ends only that grant’s access.</p></section>` : ''}
    ${window.SolAndroid?.revokeDeviceAccess ? html`<section class="section"><h3 class="group-title">Device access</h3><div class="list"><button type="button" data-item data-act="revoke-device"><span class="grow">Revoke access…<span class="row-sub">Microphone, photo backup and files for all apps</span></span>${ic('chevron')}</button></div></section>` : ''}
    `, 'privacy remove revoke microphone files security ' + list(state.apps).filter(a => a.external).map(a => a.name || a.id).join(' ')) : ''}
    ${category('recovery', 'storage', 'Storage & data', 'Local storage, backup words and recovery', html`
    ${storageView(st.storage) ? html`<p>${storageView(st.storage).value} · ${storageView(st.storage).sub}</p>` : ''}
    <section class="section"><h3 class="group-title">Backup</h3><div class="list"><div data-item><span class="grow">Backup words<span class="row-sub">${bk.confirmed ? 'You confirmed your backup.' : 'Write down your 24 words so you can restore Sol.'}</span></span>${bk.confirmed ? html`<span class="badge ok">Backed up</span>` : list(bk.words).length ? html`<button class="primary" type="button" data-act="backup">Show words</button>` : ''}</div></div>
      <p class="group-footer">To restore on a new device, choose “Restore from backup words” when you set up Sol.</p></section>
    `)}
    ${state.notifications?.supported ? category('notifications', 'bell', 'Notifications', 'Desktop approvals and app notices', html`
    <section class="section"><h3 class="group-title">Notifications</h3><div class="list"><label data-item><span class="grow">Desktop notifications<span class="row-sub">${state.notifications.override ? 'SOL_NOTIFY=' + state.notifications.override + ' overrides this on this device.' : 'Approvals and notices from your apps, on this device'}</span></span><input type="checkbox" role="switch" data-notify aria-label="Desktop notifications" ${state.notifications.desktop ? raw('checked') : ''}></label></div></section>
    `) : ''}
    ${category('adv', 'globe', 'Connections & advanced', 'Network, addresses and automation keys', html`
    <section class="section"><h3 class="group-title">Automation keys</h3>${list(state.agents).length ? html`<div class="list">${list(state.agents).map((a) => html`<div data-item><span class="row-icon">${ic('agent')}</span><span class="grow"><span class="row-title">${a.name}</span><span class="row-sub">${[...new Set(list(a.scopes))].join(', ') || 'no scopes'} · expires ${relTime(a.expires)}</span></span><button type="button" class="danger" data-act="revoke-agent" data-id="${a.name}">Revoke</button></div>`)}</div>` : html`<div class="list"><div data-item class="muted">No agent keys</div></div>`}
      <p class="group-footer"><button type="button" class="tinted" data-act="new-agent">${ic('plus')}New automation key</button></p>
      <p class="group-footer">For scripts, CI or external agents that call <code class="inline">sol do</code> with limited access. Raygent on your paired Sol devices doesn’t need a key here.</p></section>
      <h3 class="group-title">Addresses</h3><div class="list">${list(st.endpoints).map((e) => html`<div data-item><span class="grow"><code>${e.addr}</code></span><span class="badge">${e.kind}</span></div>`)}</div>
      <h3 class="group-title">Transports</h3><div class="list">${transportRows(list(st.transports))}${wifiDirectRow()}${bleRow()}</div>
      <h3 class="group-title">Connections</h3><div class="list">${list(st.peer_sessions).length ? list(st.peer_sessions).map((x) => html`<div data-item><span class="grow"><span class="row-title">${x.peer}</span><span class="row-sub">${x.relation || ''} · since ${relTime(x.since)}</span></span></div>`) : html`<div data-item class="muted">None</div>`}</div>
      <p class="group-footer"><button type="button" class="tinted" data-act="network" data-terms="connectivity diagnostics test">${ic('refresh')}Check network now</button></p>
    `, 'transport wireguard tor nearby bluetooth wifi agent scripts')}
    ${category('reset', 'device', 'Remove Sol', 'Reset this device', html`
    <section class="section"><h3 class="group-title">This device</h3><div class="list"><div data-item><span class="grow">Remove Sol from this device<span class="row-sub">${inApp ? 'Erases Sol and its files on this phone. You can then start new, add it to your Sol again, or restore from your backup words.' : 'Your identity is moved aside (not deleted) and the synced folder stays. You can then start new, add this computer to your Sol, or restore from your backup words.'}</span></span><button type="button" class="danger" data-act="reset">Remove…</button></div></div></section>
    `)}
</div>`;
}

const TRANSPORTS = { wg: ['WireGuard', 'Direct and fast; punches through home routers'], direct: ['Direct (TLS)', 'For networks that block UDP'], tor: ['Tor', 'Works anywhere; hides your address'], clearnet: ['Clearnet', 'Unencrypted; tests and LAN only'], nearby: ['Nearby', 'Find your devices and people on the same Wi-Fi, even offline'] };
/** Wi-Fi Direct (Android only): the shell asks for the Nearby devices permission when it is turned on. */
function wifiDirectRow() {
  const bridge = window.SolAndroid;
  if (!bridge?.wifiDirect) return '';
  let on = false;
  try { on = !!bridge.wifiDirectEnabled(); } catch { /* an older shell */ }
  return html`<div data-item><span class="grow">Wi-Fi Direct<span class="row-sub">Link two phones with no Wi-Fi network or mobile data at all</span></span><input type="checkbox" role="switch" data-wifidirect aria-label="Wi-Fi Direct" ${on ? raw('checked') : ''}></div>`;
}
/** Bluetooth LE (Android only): the shell asks for the Bluetooth permissions when it is turned on. */
function bleRow() {
  const bridge = window.SolAndroid;
  if (!bridge?.ble) return '';
  let on = false;
  try { on = !!bridge.bleEnabled(); } catch { /* an older shell */ }
  return html`<div data-item><span class="grow">Bluetooth<span class="row-sub">Find nearby devices with Wi-Fi off; sync notes and tasks when nothing else connects</span></span><input type="checkbox" role="switch" data-ble aria-label="Bluetooth" ${on ? raw('checked') : ''}></div>`;
}
// The shell answers a switch (after the permission prompt) with these events.
addEventListener('sol-wifi-direct', (e) => { if (e.detail?.error) toast(e.detail.error, { kind: 'error' }); draw(); });
addEventListener('sol-solnet-vpn', (e) => { stream?.networkChanged(); if (e.detail?.error) toast(e.detail.error, { kind: 'error' }); load('status').then(draw); });
addEventListener('sol-ble', (e) => { if (e.detail?.error) toast(e.detail.error, { kind: 'error' }); draw(); });

function transportRows(ts) {
  // Nearby only finds devices; it carries nothing, so it never counts as the last one on.
  const on = ts.filter((t) => t.enabled && t.name !== 'nearby').length;
  return ts.map((t) => {
    const [title, sub] = TRANSPORTS[t.name] || [t.name, ''];
    const last = t.enabled && on === 1 && t.name !== 'nearby';
    return html`<div data-item><span class="grow">${title}<span class="row-sub">${t.enabled && t.detail ? t.detail : sub}</span></span>${t.enabled ? html`<span class="badge ${t.state === 'up' ? 'ok' : ''}">${t.state}</span>` : ''}<input type="checkbox" role="switch" data-transport="${t.name}" aria-label="${title}" ${t.enabled ? raw('checked') : ''} ${last ? raw('disabled') : ''}></div>`;
  });
}

// Home: a calm overview on the wallpaper: greeting and date, glass widgets, app grid, Inbox preview.
let firstPaint = true;
/** The installed apps that have a UI to open. */

function homeTile(app, i) {
  const tile = appTile(app, i);
  return isAndroidApp() ? html`<div class="android-tile">${tile}<button type="button" class="plain" data-act="app-actions" data-app="${app.id}" data-device="${app.device}" aria-haspopup="menu" aria-label="Actions for ${app.name}">${ic('more')}</button></div>` : tile;
}
function homeView() {
  const now = new Date();
  const ppl = list(state.people), online = ppl.filter(isOnline), ds = list(state.devices);
  const st = storageView(state.status?.storage);
  const items = list(state.inbox), apps = launcherApps();
  const preview = items.slice(0, 3);
  const tiles = resolvePins(pins(), apps, ds).map(a => homeShortcut(a));
  return html`<div class="home">
    <header class="hero">
      ${meAvatar() ? html`<a class="hero-profile" href="#/settings/account" title="Account" aria-label="Account"><sol-avatar class="hero-avatar" name="${meName() || '?'}" id="${meView(state.status).id}" size="56px" src="${meAvatar()}"></sol-avatar></a>` : ''}
      <div><h1 class="greet" id="greet">${greetingFor(meName(), now)}</h1><p class="date" id="date">${dateText(now)}</p></div>
      <a class="change-wallpaper" href="#/settings/wallpaper" title="Change wallpaper" aria-label="Change wallpaper">${ic('image')}</a>
    </header>
    <div class="widgets">
      <a class="widget" data-var-i="0" href="#/people"><span class="widget-title">${ic('people')}People online</span><span class="widget-body"><span class="widget-value">${online.length}</span>
        <span class="widget-row"><span class="faces">${online.slice(0, 4).map((p) => html`<sol-avatar name="${nameOf(p)}" id="${p.id}" size="24px" src="${p.avatar || ''}"></sol-avatar>`)}</span><span class="widget-sub">${ppl.length ? `of ${ppl.length}` : 'No one yet'}</span></span></span></a>
      <a class="widget" data-var-i="1" href="#/devices"><span class="widget-title">${ic('device')}My devices</span><span class="widget-body"><span class="widget-value">${ds.length}</span><span class="widget-sub">${ds.filter((d) => d.online).length} online</span></span></a>
      ${st ? html`<a class="widget" data-var-i="2" href="#/settings/recovery"><span class="widget-title">${ic('storage')}Storage</span><span class="widget-body"><span class="widget-value">${st.value}</span><span class="widget-sub">${st.sub}</span></span></a>` : ''}
    </div>
    <div class="home-cols">
      <section aria-label="Apps"><h2 class="home-apps">Shortcuts<a href="#/apps">Apps${ic('chevron')}</a></h2>
        ${tiles.length ? html`<div class="app-grid">${tiles.map(homeTile)}</div>` :
          html`<a class="home-empty glass" href="#/apps">${ic('plus')}${isAndroidApp() ? 'Add shortcuts to Sol Home' : 'Choose shortcuts in Apps'}</a>`}
        ${siteTiles()}</section>
      <aside class="inbox-card glass" aria-label="Inbox"><h2>Inbox <a href="#/inbox">${items.length > preview.length ? `See all (${items.length})` : 'See all'}</a></h2>${preview.length ? preview.map((i) => inboxItem(i, true)) : html`<div class="empty-sm">All caught up</div>`}</aside>
    </div></div>`;
}

// Fetch one directory per active sibling on connection or a pushed change.
// Never persist live URLs or treat a share as a manifest.
const siteDirectories = new Map();
function refreshSites(net, force = false) {
  const live = new Set();
  if (net?.enabled) for (const peer of list(net.devices)) {
    if (peer.this || !peer.online || !peer.reachable) continue;
    live.add(peer.id);
    const key = JSON.stringify([peer.host,peer.alias,net.routing,net.resolver]);
    if (!force && siteDirectories.get(peer.id)?.key === key) continue;
    const entry = {key};
    siteDirectories.set(peer.id, entry);
    admin.solnetServices(peer.id).then(reply => {
      if (siteDirectories.get(peer.id) !== entry) return;
      if (reply.state === 'ready') entry.services = list(reply.services);
      else siteDirectories.delete(peer.id);
      draw();
    }).catch(() => { if (siteDirectories.get(peer.id) === entry) siteDirectories.delete(peer.id); });
  }
  for (const id of siteDirectories.keys()) if (!live.has(id)) siteDirectories.delete(id);
}
function siteTiles() {
  const links = websiteLinks(state.status?.solnet, siteDirectories);
  return links.length ? html`<section aria-label="Shared websites"><h3>Shared websites</h3>
    <div class="app-grid">${links.map(site => html`<a class="app" rel="noopener noreferrer" href="${site.url}">
      <sol-app-icon glyph="globe" hue="205"></sol-app-icon><span>${site.name} · ${site.device}</span>
    </a>`)}</div></section>` : '';
}

// Last discovered private launcher entries stay visible while a host is offline.
const pairedLaunchers = new Map();
function readLocation(key) {
  try { return localStorage.getItem('sol.instances.' + key); } catch { return null; }
}
function launcherApps() {
  return instances(packageRows(list(state.apps).filter(a => !a.unavailable), pins()).map(row => row.app), list(state.devices), pairedLaunchers, readLocation);
}
// Coalesce an early pin tap with discovery. Discard late replies after a
// directory change, logout or upgrade. No cached entry can publish an icon.
const iconJobs = new WeakMap();
function syncIcon(entry, device, app) {
  if (!app?.icon || !window.SolAndroid?.setHostedIcon) return;
  if (!iconJobs.has(app)) iconJobs.set(app, shortcutPNG(app, device).then(png => {
    if (png && !locked && entry === pairedLaunchers.get(device) && !entry.error)
      window.SolAndroid.setHostedIcon(app.id, entry.key, png);
  }).catch(() => {}));
  return iconJobs.get(app);
}
function syncShortcuts(immediate = false) {
  if (window.SolAndroid?.syncHostedShortcuts && state.devices) {
    // Publish a single snapshot after discovery, avoiding a launcher rewrite per device.
    if (!immediate && state.devices.some(d => !d.this && pairedLaunchers.get(d.id)?.error === 'Checking…')) return;
    const live = hostedShortcuts(state.devices, pairedLaunchers);
    window.SolAndroid.syncHostedShortcuts(JSON.stringify(live));
    for (const [device, entry] of pairedLaunchers) {
      if (!entry.key || entry.error) continue;
      for (const app of entry.rows) {
        if (live.some(a => a.host === entry.key && a.id === app.id)) syncIcon(entry, device, app);
      }
    }
  }
}
async function refreshPairedLauncher(d) {
  if (d.this) return;
  const key = 'host.' + d.id;
  let rows = [];
  try { rows = JSON.parse(readLocation(key) || '[]').map(({id,name,version,icon}) => ({id,name,version,icon})); } catch {}
  const entry = {rows, error: d.online ? 'Checking…' : 'Offline'};
  pairedLaunchers.set(d.id, entry);
  draw();
  if (!d.online) return;
  try {
    if (window.SolAndroid?.syncHostedShortcuts) entry.key = await deviceKey(d.id);
    const fresh = await admin.hostedApps(d.id);
    if (pairedLaunchers.get(d.id) !== entry) return;
    entry.rows = list(fresh);
    entry.error = '';
    try { localStorage.setItem('sol.instances.' + key, JSON.stringify(entry.rows.map(({id,name,version,icon}) => ({id,name,version,icon})))); } catch {}
  } catch (e) {
    if (pairedLaunchers.get(d.id) !== entry) return;
    const denied = e.status === 403 || e.code === 'forbidden';
    if (denied) {
      entry.rows = [];
      try { localStorage.removeItem('sol.instances.' + key); } catch {}
    }
    entry.error = denied ? 'Not authorized' : 'Unavailable';
  }
  syncShortcuts();
  draw();
}
let hostApps = null;
async function loadHostApps(id) {
  const current = hostApps = {id, pending: true};
  draw();
  try {
    const [rows, health] = await Promise.all([admin.hostApps(id), admin.hostStatus(id).catch(() => null)]);
    current.rows = rows;
    current.health = health;
  }
  catch (error) { current.error = error.message; }
  finally { current.pending = false; if (hostApps === current) draw(); }
}
function hostApprovalControls(devices) {
  const others = devices.filter((d) => !d.this);
  return others.length ? html`<div data-host-grants><label>Approve on this host for
    <select aria-label="Paired device" data-grant-device>${others.map((d) => html`<option value="${d.id}">${d.name}</option>`)}</select>
    </label><button type="button" data-act="host-grant">Allow one install or update</button>
    <button type="button" data-act="host-revoke">Revoke pending approval</button></div>` : '';
}
function requestedAccess(review) {
  const access = [...(review.paired_ui ? ['UI on your paired devices'] : []), ...list(review.scopes), ...list(review.reads).map((id) => `read ${id} feeds`),
    ...list(review.folders).map((f) => `${f.mode} folder ${f.path}`)];
  return 'Requested Sol access: ' + (access.join(', ') || 'none');
}
function appHostView() {
  const devices = list(state.devices);
  const host = hostApps && devices.find((d) => d.id === hostApps.id);
  return html`<section class="section"><h3 class="group-title">Install on a device</h3><div class="list">
    ${devices.map((d) => html`<button type="button" data-item data-act="app-host" data-id="${d.id}" aria-pressed="${host?.id === d.id}">${d.name}${d.anchor ? ' · Anchor' : ''}</button>`)}
    </div>${host ? html`<h4>${host.name}</h4>
    ${hostApps.health ? html`<p data-host-health>Sol ${hostApps.health.version} · ${hostApps.health.channels} followed channels</p>` : ''}
    <p role="status">${hostApps.pending ? 'Checking available releases…' : (hostApps.error || hostApps.notice || (!list(hostApps.rows).length ? (hostApps.health?.channels === 0 ? 'This host follows no channels yet.' : 'No signed offers on this host yet.') : ''))}</p>
    ${!hostApps.pending ? html`<button type="button" data-act="app-host" data-id="${host.id}">Refresh ${host.name}</button>
    <button type="button" data-act="follow-directory-channel" data-host="${host.id}">Follow a publisher</button>
    <p class="muted">Channels sync across your devices. A publisher must offer a signed build for this host. Sol itself uses a separate updater.</p>` : ''}
    <div class="list">${list(hostApps.rows).map((a, index) => html`<div data-item><span class="grow">${a.id} · ${a.version}</span>
    ${a.installed ? html`<span>Installed: ${a.installed}${a.process ? ' · '+a.process : ''}${a.previous ? ' · Previous version kept on host: '+a.previous : ''}</span>${a.url ? html`<a class="btn" href="${a.url}">Open on ${host.name}</a>` : ''}` : ''}
    ${a.owner_ui && !host.this && a.installed ? html`<span>Use Apps for verified updates.</span>` : !a.installable ? html`<span>No compatible build</span>` : a.installed === a.version ? '' :
    hostApps.confirm?.row === a ? html`<span>Publisher: ${a.channel} · Release ${a.seq}</span><span>${requestedAccess(hostApps.confirm.review)}</span><span>Only proceed if you trust this publisher. Native apps run as your OS user on ${host.name}.</span><button type="button" class="primary" data-act="host-install" data-index="${index}">Confirm ${a.installed ? 'update' : 'install'}</button>${host.this ? hostApprovalControls(devices) : ''}<button type="button" data-act="host-cancel">Cancel</button>` :
    html`<button type="button" data-act="host-review" data-index="${index}">${a.installed ? 'Update' : 'Install'} on ${host.name}</button>`}</div>`)}</div>` : ''}</section>`;
}

let appDirectory = null;
async function openAppDirectory() {
  const next = { rows: [], pending: true, error: '' };
  appDirectory = next;
  draw();
  try { next.rows = list(await admin.availableApps()); }
  catch (err) { next.error = err.message || 'Cannot load signed releases.'; }
  finally { next.pending = false; draw(); }
}
function appDirectoryView() {
  if (!appDirectory) return html`<button type="button" data-act="open-app-directory">Browse app directory</button>`;
  return html`<section class="section" aria-label="App directory"><h2>App directory</h2>
    <p>Browse signed releases from channels you follow. No external account required.</p>
    <button type="button" data-act="open-app-directory" ${appDirectory.pending ? raw('disabled') : ''}>Refresh releases</button>
    <p role="status">${appDirectory.pending ? 'Checking signed releases…' : (appDirectory.error || (!appDirectory.rows.length ? 'No signed releases from followed channels yet.' : ''))}</p>
    <div class="list">${appDirectory.rows.map((r, i) => html`<div data-item class="wrap"><span class="grow"><strong>${r.id}</strong> ${r.version}<span class="row-sub wraps">Publisher <code>${r.channel}</code></span><span class="row-sub wraps">${list(r.platforms).join(', ')} · ${r.installed ? 'Installed '+r.installed : (r.installable ? 'Compatible with this device' : 'No build for this device')}</span></span>${r.installable && !r.installed && Number.isSafeInteger(r.seq) && r.seq > 0 && r.channel ? html`<button type="button" data-act="install-directory-app" data-row="${i}">Install here</button>` : ''}</div>`)}</div>
    <p class="muted">Only install from publishers you trust. Following a channel does not install an app.</p>
    <button type="button" data-act="follow-directory-channel">Follow a channel</button>

  </section>`;
}

function pinKey() {
  const me = state.status?.me;
  if (!freshKeys.has('status') || !freshKeys.has('apps') || !freshKeys.has('devices') || !me?.person?.id || !me.device?.id) return '';
  return 'sol.home.pins.' + me.person.id + '.' + me.device.id;
}
function storedPins() {
  try {
    const key = pinKey();
    if (!key) return [];
    const raw = JSON.parse(localStorage.getItem(key) || '[]');
    return readPins(JSON.stringify(raw.map(id => typeof id === 'string' ? id.split(':').reverse() : id)));
  } catch { return []; }
}
function pins() {
  const saved = storedPins();
  const rows = packageRows(list(state.apps), saved);
  return saved.filter(([id,device]) => device !== 'local' ||
    !rows.some(row => row.app.id !== id && row.grants.some(a => a.id === id)));
}
function appMenu(anchor) {
  const {app, device} = anchor.dataset;
  const scope = pinKey();
  const pinned = pins().some(([id, host]) => app === id && device === host);
  const [item] = resolvePins([[app, device]], launcherApps(), list(state.devices));
  const actions = pinActions(item, pinned);
  const launcher = actions.find(a => a.act === 'phone-pin');
  const host = device === 'local' ? '' : pairedLaunchers.get(device)?.key;
  if (launcher && host !== undefined && window.SolAndroid?.shortcutPinned?.(app, host)) {
    Object.assign(launcher, {label:'On Android home screen', icon:'check', disabled:true});
  }
  if (window.SolAndroid?.editShortcuts) actions.push({act:'edit', label:'Manage long-press shortcuts', icon:'list'});
  if (!actions.length) return;
  showMenu(actions.map(action => ({
    ...action, onSelect: () => action.act === 'edit' ? window.SolAndroid.editShortcuts() : changePin(action.act, app, device, scope),
  })), {anchor, placement:'bottom-end'});
  // The kit dismisses on selection, Escape, outside click, blur or resize.
  const menu = document.querySelector('body > .menu');
  if (!menu) return;
  if (phoneQ.matches) {
    const viewport = $('main').getBoundingClientRect();
    menu.style.maxHeight = Math.max(48, viewport.height - 16) + 'px';
    const rect = menu.getBoundingClientRect();
    menu.style.top = Math.max(viewport.top + 8, Math.min(rect.top, viewport.bottom - rect.height - 8)) + 'px';
  }
  anchor.setAttribute('aria-expanded', 'true');
  const onClose = new MutationObserver(() => {
    if (menu.isConnected) return;
    anchor.removeAttribute('aria-expanded');
    onClose.disconnect();
  });
  onClose.observe(document.body, {childList:true});
}
// WebView versions differ in whether a long touch on a link emits contextmenu.
// Cancel on scroll or multi-touch and suppress the release click after a hold.
let hold, consumed;
const optionsFor = target => target.closest('.android-tile, .registration')?.querySelector('[data-act="app-actions"]');
function cancelHold() { clearTimeout(hold?.timer); hold = null; }
document.addEventListener('pointerdown', e => {
  cancelHold();
  consumed = null;
  const button = optionsFor(e.target);
  if (!button || !e.isPrimary || e.pointerType !== 'touch') return;
  hold = {x:e.clientX, y:e.clientY, timer:setTimeout(() => {
    if (!button.isConnected) return;
    consumed = button;
    appMenu(button);
  }, 550)};
});
document.addEventListener('pointermove', e => {
  if (hold && Math.hypot(e.clientX - hold.x, e.clientY - hold.y) > 10) cancelHold();
});
for (const type of ['pointerup','pointercancel','scroll']) document.addEventListener(type, cancelHold, true);
document.addEventListener('click', e => {
  // The release may land on the newly opened menu. A fresh
  // pointerdown clears consumed, and keyboard clicks have zero detail.
  if (consumed && e.detail) {
    e.preventDefault();
    e.stopImmediatePropagation();
  }
  consumed = null;
}, true);
document.addEventListener('contextmenu', e => {
  const button = optionsFor(e.target);
  if (!button) return;
  e.preventDefault();
  cancelHold();
  if (button !== consumed) appMenu(button);
  consumed = button;
});

async function changePin(act, app, device, scope) {
  const key = pinKey();
  if (!key || key !== scope || locked) return toast('Waiting for this device', {kind:'error'});
  const choice = launcherApps().find(g => g.id === app)?.choices.find(c => c.device === device);
  const same = ([id, host]) => id === app && host === device;
  try {
    if (act !== 'unpin' && !canLaunch(choice)) {
      toast('This app is unavailable. Check its device and try again.', {kind:'error'});
      return;
    }
    if (act === 'phone-pin') {
      syncShortcuts(true);
      const host = hostedShortcuts(list(state.devices), pairedLaunchers)
        .find(a => a.id === app && a.host === pairedLaunchers.get(device)?.key)?.host;
      if (host) {
        const entry = pairedLaunchers.get(device);
        await syncIcon(entry, device, entry.rows.find(a => a.id === app));
        if (locked || pinKey() !== scope || pairedLaunchers.get(device) !== entry) return;
      }
      if (window.SolAndroid?.shortcutPinned?.(app, host || ''))
        return toast('Already on the Android home screen');
      const ok = device === 'local' ? window.SolAndroid?.addToHomeScreen?.(app, choice.name) :
        host && window.SolAndroid?.pinHostedApp?.(app, host, choice.name + ' · ' + choice.location);
      if (ok) toast('Confirm placement in Android');
      else toast('Could not request a phone shortcut', {kind:'error'});
      return;
    }
    const next = pins().filter(p => !same(p));
    if (act === 'pin') next.push([app, device]);
    localStorage.setItem(key, JSON.stringify(next.map(([id, host]) => host + ':' + id)));
    draw();
    toast(act === 'pin' ? 'Added to Sol Home' : 'Removed from Sol Home');
  } catch { toast('Could not save the shortcut', {kind:'error'}); }
}
addEventListener('storage', e => { if (e.key === pinKey()) draw(); });

function finder(label) {
  return html`<input type="search" data-find aria-label="${label}" placeholder="${label}">
    <p role="status" data-no-results hidden>No matches. Try another search.</p>`;
}
// Search uses visible control labels, never personal field values, session rows or backup words.
// A result only navigates. The destination still requires its ordinary action and permissions.
let findReturn = null, findTarget = null;
function settingResults(q, matches) {
  const results = [], categories = new Set(), saved = pins();
  for (const el of $('main').querySelectorAll('details.category button[data-act]:not([data-id],[data-index])')) {
    const category = el.closest('[data-category]');
    const label = el.textContent.trim();
    if (!label || !matches(label + ' ' + (el.dataset.terms || ''))) continue;
    const id = category.dataset.category;
    const context = category.querySelector('summary .grow').firstChild.textContent;
    results.push(html`<a data-item data-chevron href="#/settings/${id}/${el.dataset.act}" data-result="${el.dataset.act}">
      <span class="grow"><strong class="row-title wraps">${label}</strong><span class="row-sub">${context}</span></span></a>`);
    categories.add(category);
  }
  for (const a of launcherApps().flatMap(g => g.choices)) {
    if (!matches('pin shortcut sol home app ' + a.name + ' ' + a.id + ' ' + a.location)) continue;
    const available = canLaunch(a);
    const pinned = saved.some(([id, device]) => a.id === id && a.device === device);
    results.push(html`<a data-item data-chevron href="#/apps" data-result="pin" data-app="${a.id}" data-device="${a.device}">
      <span class="grow"><strong class="row-title wraps">${a.name} · ${a.location}</strong>
      <span class="row-sub wraps">${pinned ? 'On Sol Home' : available ? 'Pin to Sol Home' : a.status || 'Unavailable here'}</span></span></a>`);
  }
  const host = state.status?.me?.device?.name || 'This device';
  if (matches('nostr relay gateway https wss current host console ' + host))
    results.push(html`<a data-item data-chevron href="#/console/gateway" data-result="gateway"><span class="grow">
      <strong class="row-title wraps">HTTPS &amp; Nostr relay</strong><span class="row-sub wraps">Console · ${host}</span></span></a>`);
  if (!results.length && /^(pin|shortcut)\b/.test(q))
    results.push(html`<a data-item data-chevron href="#/apps" data-result="apps">Check apps and paired devices</a>`);
  const box = $('main').querySelector('[data-results]');
  render(box, html`${results}`);
  box.hidden = !results.length;
  return categories;
}

function filterRows(input) {
  const q = input.value.trim().toLowerCase();
  const terms = q.split(/\s+/);
  const matches = text => terms.every(t => text.toLowerCase().includes(t));
  const results = $('main').querySelector('[data-results]');
  if (results) { results.hidden = true; results.replaceChildren(); }
  const represented = results && q ? settingResults(q, matches) : new Set();
  let count = results && !results.hidden ? 1 : 0;
  for (const el of $('main').querySelectorAll('[data-filter]')) {
    el.hidden = (!q && el.hasAttribute('data-search-only')) || represented.has(el) || !matches(el.dataset.filter);
    if (!el.hidden) count++;
  }
  $('main').querySelector('[data-no-results]').hidden = !q || count > 0;
}
document.addEventListener('input', e => { if (e.target.matches('[data-find]')) filterRows(e.target); });

// Keep only an opaque marker in history. A query and its app/device never go into URLs or storage.
document.addEventListener('click', e => {
  const a = e.target.closest('a[data-result]');
  if (!a || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
  if (a.hash === location.hash) a.hash = a.hash.slice(0, a.hash.lastIndexOf('/'));
  const marker = performance.now();
  history.replaceState({...history.state, marker}, '');
  findReturn = {marker, query:$('main').querySelector('[data-find]').value, ...a.dataset};
  findTarget = {...findReturn, hash:a.hash};
});
document.addEventListener('keydown', e => {
  if (e.defaultPrevented || e.isComposing) return;
  if (e.key === 'Enter' && !e.repeat && e.target.matches('[data-find]')) {
    $('main').querySelector('[data-results]:not([hidden]) a')?.click();
  }
  // A live refresh may replace the focused segment between space-down and space-up.
  if (e.key === ' ' && e.target.matches('.type-settings button[data-set]')) {
    e.preventDefault();
    if (!e.repeat) e.target.click();
  }
});

function category(id, icon, label, hint, content, terms = '') {
  return html`<details class="category ${id}" data-filter="${label} ${hint} ${terms}" data-category="${id}">
    <summary>${ic(icon)}<span class="grow">${label}<small>${hint}</small></span>${ic('chevron')}</summary>
    <div class="category-body">${content}</div></details>`;
}

function appsView() {
  const apps = launcherApps();
  const saved = pins();
  const rows = apps.flatMap(g => g.choices);
  const missing = resolvePins(saved, apps, list(state.devices)).filter(a => !rows.includes(a));
  const hostNotes = list(state.devices).filter(d => !d.this).map(d => {
    const entry = pairedLaunchers.get(d.id);
    const status = !d.online ? 'Offline' : !entry ? 'Checking…' : entry.error ||
      (!entry.rows.length ? 'No hosted apps available to this device' : '');
    return status ? html`<div data-item><span class="grow wraps">${d.name} · ${status}</span>
      ${d.online && status !== 'Checking…' ? html`<button type="button" class="ghost" data-act="refresh-instance" data-id="${d.id}">Retry</button>` : ''}</div>` : '';
  }).filter(Boolean);
  const controls = apps.filter(a => a.device !== 'local' || a.choices.length > 1);
  return html`<div class="page">${pageHead('Apps')}
    ${finder('Search by app or device')}
    <section class="section"><h2 class="group-title">Your apps</h2>
      <p class="group-footer">${ic('pin')} Pin to Sol Home${window.SolAndroid?.pinHostedApp || window.SolAndroid?.addToHomeScreen ? ' · More (…) → Add to Android home screen' : ''}</p>
      <div class="list">${[...rows, ...missing].map(a => registrationRow(a, saved.some(([id, device]) => id === a.id && device === a.device)))}</div>
      ${hostNotes.length ? html`<div class="list host-notes" role="status">${hostNotes}</div>` : ''}
      ${rows.length ? '' : html`<p>No apps available. Check your paired devices or browse signed releases.</p>`}
    </section>${siteTiles()}
    ${controls.length ? category('locations', 'device', 'App locations', 'Preferred device, connection status and updates', controls.map(instanceControls)) : ''}
    ${category('install', 'download', 'Get apps', 'Signed releases, publishers and installation devices', html`${appHostView()}${appDirectoryView()}`, 'directory channels')}
    ${window.SolAndroid?.editShortcuts ? html`<button type="button" data-act="edit-shortcuts">Long-press shortcuts</button>` : ''}
  </div>`;
}

const NAV = [['home', 'Home', 'home', '#/'], ['people', 'People', 'people', '#/people'], ['devices', 'Devices', 'device', '#/devices'], ['inbox', 'Inbox', 'inbox', '#/inbox'], ['console', 'Console', 'storage', '#/console'], ['settings', 'Settings', 'settings', '#/settings']];
// Sidebar: Apps group first, then these. Phone tab bar: Home, Apps, People, Inbox, Console, Settings.
const SIDE = ['people', 'devices', 'inbox', 'console', 'settings'];
const TABS = [['home', 'Home', 'home', '#/'], ['apps', 'Apps', 'grid', '#/apps'], ['people', 'People', 'people', '#/people'], ['inbox', 'Inbox', 'inbox', '#/inbox'], ['console', 'Console', 'storage', '#/console'], ['settings', 'Settings', 'settings', '#/settings']];
const badge = (n, cls) => (n ? html`<span class="${cls}">${n}</span>` : '');
const current = (name) => (route.name === name || (name === 'settings' && route.name === 'devices') ? 'page' : 'false');

// Home can use a dark wallpaper over a light theme. System icon contrast
// follows each visible surface independently of the phone's theme.
function syncBars() {
  if (!window.SolAndroid?.lightBars) return;
  const theme = document.documentElement.dataset.theme;
  const light = theme ? theme === 'light' : !matchMedia('(prefers-color-scheme: dark)').matches;
  const wallpaper = !$('wallpaper').hidden && (route.name === 'home' || !phoneQ.matches);
  window.SolAndroid.lightBars(!wallpaper && light, phoneQ.matches ? light : !wallpaper && light);
}
matchMedia('(prefers-color-scheme: dark)').addEventListener('change', syncBars);
addEventListener('pageshow', syncBars);
addEventListener('focus', syncBars);
function chrome() {
  const apps = launcherApps();
  render($('side'), html`<a class="brand" href="${isAndroidApp() ? 'http://home.sol' : '#/'}" aria-label="Sol home" aria-current="${route.name === 'home' ? 'page' : 'false'}">${solLogo("brand-sun")}Sol</a>
    <a class="side-item" href="#/apps" aria-current="${current('apps')}">${ic('grid')}Apps</a>
    <div class="side-group" role="group" aria-label="Apps">${apps.length ? apps.map((a) => sideApp(a)) : html`<span class="side-none">No apps available</span>`}</div>
    <div class="side-sep"></div>
    ${NAV.filter((n) => SIDE.includes(n[0])).map(([n, l, i, h]) => html`<a class="side-item" href="${h}" aria-current="${n === route.name ? 'page' : 'false'}">${ic(i)}${l}${n === 'inbox' ? badge(inboxCount(), 'badge tint') : ''}</a>`)}<span class="spacer"></span>
    <a class="me" href="#/settings/account" title="Account"><sol-avatar name="${meName() || '?'}" id="${meView(state.status).id}" src="${meAvatar()}"></sol-avatar><span><strong>${meName()}</strong><small class="muted">${state.status?.me?.device?.name || ''}</small></span></a>`);
  render($('tabs'), html`${TABS.map(([n, l, i, h]) => html`<a href="${n === 'home' && isAndroidApp() ? 'http://home.sol' : h}" aria-current="${current(n)}">${ic(i)}${l}${n === 'inbox' ? badge(inboxCount(), 'badge') : ''}</a>`)}`);
}

// ---------- render loop ----------

let queued = false;
// Paint on the next frame, or within 100 ms when frames are throttled (background tabs, headless
// browsers): new data must never wait for the tab to become visible again.
function draw() {
  if (queued) return;
  queued = true;
  const run = () => { if (queued) { queued = false; paint(); } };
  requestAnimationFrame(run);
  setTimeout(run, 100);
}

function paint() {
  $('locked').hidden = !locked;
  $('signin').hidden = isAndroidApp(); // the Android app signs in through its own flow
  $('shell').hidden = locked;
  const shell = $('shell'), main = $('main');
  shell.dataset.route = route.name;
  syncBars();
  const top = main.scrollTop;
  const views = { home: homeView, people: () => (route.id ? personView(route.id) : peopleView()), apps: appsView, devices: devicesView, inbox: inboxView, console: consoleView, settings: settingsView };
  if (directory && !directory.local) {
    const net = state.status?.solnet;
    const live = net?.enabled && list(net.devices).find((d) => d.id === directory.id && d.online);
    if (!live) directory = { id: directory.id, state: 'inactive' };
    else if (directory.state === 'inactive' || directory.reachable !== live.reachable) showServices(directory.id);
  }
  // Live data replaces the DOM. Keep the current search, disclosures and keyboard position.
  const samePage = main.dataset.view === location.hash;
  const consoleFocus = samePage && route.name === 'console' && main.contains(document.activeElement) ? document.activeElement : null;
  const open = samePage ? Array.from(main.querySelectorAll('details[open][data-category]'), el => el.dataset.category) : [];
  const result = !samePage && findTarget?.hash === location.hash && findTarget;
  const back = !samePage && findReturn && history.state?.marker === findReturn.marker && route.name === 'settings';
  if (!samePage) findTarget = null;
  const shortcut = !samePage && route.name === 'settings' && ['account', 'recovery', 'wallpaper'].includes(route.id);
  if (result && route.name === 'settings') open.push(route.id);
  else if (shortcut) open.push(route.id === 'wallpaper' ? 'appearance' : route.id);
  const search = samePage && main.querySelector('[data-find]');
  const focus = samePage && main.contains(document.activeElement) ? document.activeElement : null;
  const cursor = search && search.selectionStart;
  const end = search && search.selectionEnd;
  main.dataset.view = location.hash;
  render(main, views[route.name]());
  for (const el of main.querySelectorAll('details[data-category]')) el.open = open.includes(el.dataset.category);
  const input = main.querySelector('[data-find]');
  if ((search || back) && input) {
    input.value = back ? findReturn.query : search.value;
    filterRows(input);
    if (search && focus === search) {
      input.focus({preventScroll:true});
      input.setSelectionRange(cursor, end);
    }
  }
  if (focus?.matches('summary, [data-act="add-wallpaper"], [data-act="app-actions"], [data-act="toggle-pin"]')) {
    const match = [...main.querySelectorAll('summary, [data-act="add-wallpaper"], [data-act="app-actions"], [data-act="toggle-pin"]')].find(el =>
      focus.tagName === el.tagName && (el.tagName === 'SUMMARY' ?
        el.parentElement.dataset.category === focus.parentElement.dataset.category :
        el.dataset.act === focus.dataset.act && el.dataset.app === focus.dataset.app && el.dataset.device === focus.dataset.device));
    (match || input)?.focus({preventScroll:true});
  }
  if (focus?.matches('[data-set], [data-act="reset-type"]')) {
    const next = [...main.querySelectorAll('[data-set], [data-act="reset-type"]')].find(el =>
      el.dataset.set === focus.dataset.set && el.dataset.v === focus.dataset.v);
    next?.focus({preventScroll:true});
  }
  if (consoleFocus && !consoleFocus.matches('summary')) {
    // A pushed status change must not drop keyboard focus or select a different action.
    const candidates = main.querySelectorAll('a,button,[data-console-item]');
    const match = [...candidates].find(el => el.tagName === consoleFocus.tagName &&
      el.getAttribute('href') === consoleFocus.getAttribute('href') && JSON.stringify(el.dataset) === JSON.stringify(consoleFocus.dataset));
    match?.focus({preventScroll:true});
  }
  chrome();
  main.scrollTop = top;
  if (result || back || focus?.matches('[data-result], [data-found]')) {
    const key = back ? findReturn : result || focus.dataset;
    const sameApp = el => el.dataset.app === key.app && el.dataset.device === key.device;
    let target;
    if (back || (!result && key.result)) {
      target = [...main.querySelectorAll('[data-result]')].find(el => el.dataset.result === key.result && sameApp(el)) || input;
    } else if (route.name === 'apps') {
      const row = [...main.querySelectorAll('.registration')].find(sameApp);
      target = row?.querySelector('[data-act="toggle-pin"]') || row || input;
    } else if (route.name === 'console') {
      target = main.querySelector('.console-nav [aria-current=page]');
    } else {
      target = [...main.querySelectorAll('details[open] [data-act]')].find(el => el.dataset.act === (key.act || key.result));
    }
    if (target) {
      if (!target.dataset.result) target.dataset.found = '';
      target.focus({preventScroll:true});
      if (result || back) target.scrollIntoView({block:route.name === 'apps' ? 'nearest' : 'center'});
    }
  } else if (shortcut) {
    const picture = route.id === 'wallpaper';
    const target = main.querySelector(picture ? '.wallpaper-picker' : 'details[open]');
    target?.scrollIntoView({block:'start'});
    target?.querySelector(picture ? '[data-act="add-wallpaper"]' : 'summary')?.focus({preventScroll:true});
  }
  if (consoleJump && route.name === 'console') {
    const row = [...main.querySelectorAll('[data-console-item]')].find(el => el.dataset.consoleItem === consoleJump.name);
    if (row) {
      consoleJump = null;
      row.focus({preventScroll:true});
      row.scrollIntoView({block:'center'});
    }
  }
  if (firstPaint && route.name === 'home' && state.apps) { firstPaint = false; document.body.classList.add('first'); setTimeout(() => document.body.classList.remove('first'), 2600); }
  const t = route.name === 'apps' ? 'Apps' : (NAV.find((n) => n[0] === route.name) || NAV[0])[1];
  document.title = route.name === 'home' ? 'Sol' : `${t} · Sol`;
}

// The greeting and date change on the minute boundary, from a timer aligned to it (not polling).
function tick() {
  const now = new Date();
  const set = (id, v) => { const e = $(id); if (e && e.textContent !== v) e.textContent = v; };
  set('date', dateText(now)); set('greet', greetingFor(meName(), now));
  setTimeout(tick, msToNextMinute() + 20);
}

// ---------- actions ----------

const personOf = (id) => list(state.people).find((p) => p.id === id);
const ACTIONS = {
  'add-person': addPerson, 'add-device': addDevice, 'add-service': (el) => { const target = list(state.devices).find((d) => d.id === el.dataset.device); if (!el.dataset.device || target) serviceDialog(target); },
  'enable-solnet': () => act(async () => { await admin.setSolnet(true); await load('status'); }), 'add-onion': onionDialog,
  'copy-onion': (el) => act(() => navigator.clipboard.writeText(el.dataset.id), 'Address copied'),
  'rm-onion': (el) => confirmDialog({ title: `Remove ${el.dataset.id}?`, text: 'Its .onion address is gone for good: hosting it again gives a new one.', action: 'Remove', run: async () => { await admin.removeOnion(el.dataset.id); await load('onions'); toast('Removed'); } }), 'open-tunnel': tunnelDialog, backup: backupFlow,
  device: (el) => { const d = list(state.devices).find((x) => x.id === el.dataset.id); if (d) deviceDialog(d); },
  'rename-person': (el) => { const p = personOf(el.dataset.id); if (p) renameDialog('Rename', nameOf(p), (v) => admin.renamePerson(p.id, v)); },
  unpair: (el) => { const p = personOf(el.dataset.id); if (p) confirmDialog({ title: `Unpair from ${nameOf(p)}?`, text: 'You both lose the connection. Things you already shared stay with whoever has them.', action: 'Unpair', run: async () => { await admin.unpair(p.id); location.hash = '#/people'; toast('Unpaired'); } }); },
  approve: (el) => act(() => admin.approve(el.dataset.id), 'Approved'),
  deny: (el) => act(() => admin.deny(el.dataset.id), 'Denied'),
  dismiss: (el) => act(() => admin.dismiss(el.dataset.id), 'Dismissed'),
  'clear-inbox': () => act(() => admin.clearInbox(), 'Cleared'),
  'rm-ext-app': (el) => confirmDialog({ title: `Remove ${el.dataset.name}?`, text: `Grant ${el.dataset.id} will lose access immediately. Other grants and saved data stay in Sol.`, action: 'Remove', run: async () => { await admin.removeApp(el.dataset.id); await load('apps'); toast('Removed');
    requestAnimationFrame(() => document.querySelector('[data-category="access"] summary')?.focus()); } }),
  'edit-service': el => {
    if (locked || route.name !== 'console' || route.id !== 'services') return;
    const old = list(state.services).find(s => s.name === el.dataset.id);
    if (old) serviceDialog(null, old);
  },
  'rm-service': stopService,
  'close-tunnel': (el) => confirmDialog({title:'Close this tunnel?', text:'Disconnect clients using this local port. The original service stays available.', action:'Close tunnel',
    run:async () => { await admin.closeTunnel(el.dataset.id); await load('tunnels'); } }),
  'revoke-agent': (el) => confirmDialog({ title: `Revoke ${el.dataset.id}?`, text: 'Its key stops working right away.', action: 'Revoke', run: async () => { await admin.revokeAgent(el.dataset.id); await load('agents'); toast('Revoked'); } }),
  'revoke-session': (el) => confirmDialog({ title: 'Revoke this browser session?', text: 'This browser will have to sign in again.', action: 'Revoke', run: async () => { await admin.revokeSession(el.dataset.id); await load('status'); } }),
  logout: () => act(async () => { await admin.logout(); lock(); }),
  reset: () => resetDialog(),
  network: () => act(() => admin.networkChanged(), 'Checking the network'),
  'new-agent': newAgentDialog,
  'add-wallpaper': addWallpaper,
  'profile-name': () => { const v = meView(state.status); renameDialog('Change name', v.name, async (name) => { state.status = await withMe(admin.setName(name)); draw(); }); },
  'profile-picture': changePicture,
  'profile-clear': () => confirmDialog({ title: 'Remove your picture?', text: 'Your devices and contacts see your initial again.', action: 'Remove', run: async () => { state.status = await withMe(admin.clearAvatar()); draw(); toast('Picture removed'); } }),
  'del-wallpaper': (el) => confirmDialog({ title: 'Delete this wallpaper?', text: 'The image is removed from this device.', action: 'Delete', run: async () => { await admin.removeWallpaper(el.dataset.id); await load('wallpapers'); await load('theme'); toast('Deleted'); } }),
  signin: () => act(async () => { await admin.signIn(); locked = false; stream?.close(); await loadAll(); connect(); refreshHosting(); draw(); }),
};

/** The person page's Anonymous switch: turning it on warns first (an IP already seen stays seen). */
function setAnonymous(input) {
  const p = personOf(input.dataset.anon);
  if (!p) return;
  const run = async () => { await admin.setAnonymous(p.id, input.checked); await load('people'); };
  if (!input.checked) { act(run, `${nameOf(p)} is a buddy again`); return; }
  input.checked = false; // until confirmed
  confirmDialog({ title: `Make ${nameOf(p)} anonymous?`, text: ANON_WARNING, action: 'Make anonymous', danger: false,
    run: async () => { input.checked = true; await run(); toast(`${nameOf(p)} is anonymous`); } });
}

/** The person page's Show my devices switch (PROTOCOL.md §Device privacy). */
function setShowDevices(input) {
  const p = personOf(input.dataset.showdev);
  if (!p) return;
  const on = input.checked;
  act(async () => { await admin.setShowDevices(p.id, on); await load('people'); },
    on ? `${nameOf(p)} can see your devices` : `${nameOf(p)} sees only you from now on`).then(() => draw());
}

/** Opens a connected Android app through the shell, which checks the id against the node's apps. */
function openNative(id, peer) {
  let ok = false;
  try {
    // A person (Message on a Person page) opens the app at them, on shells that can.
    ok = peer && window.SolAndroid?.openAppFor ? !!window.SolAndroid.openAppFor(id, peer) : !!window.SolAndroid?.openApp?.(id);
  } catch { /* not in the Android app */ }
  if (!ok) toast('Could not open the app', { kind: 'error' });
}

/** Saves an appearance setting: updates the screen first, then tells the daemon. */
function setSetting(patch) {
  // Show every choice now, then commit in order so a slow reply cannot undo a later tap.
  pendingSettings.add(patch);
  applyTheme(); draw();
  saveQueue = saveQueue.then(async () => {
    try {
      if (locked) return;
      await admin.themeSettings(patch);
      if (!locked) state.theme = { ...state.theme, settings: { ...state.theme?.settings, ...patch } };
    } catch (e) {
      if (!locked) fail(e);
    } finally {
      pendingSettings.delete(patch);
      if (!locked) { applyTheme(); draw(); }
    }
  });
  return saveQueue;
}

document.addEventListener('click', async (e) => {
  const jump = e.target.closest('a[data-jump]');
  if (jump && e.isTrusted && !e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey) {
    consoleJump = {hash:jump.hash, name:jump.dataset.jump};
  }
  const host = e.target.closest('[data-hosting]');
  if (host && e.isTrusted && !locked && route.name === 'console' && host.dataset.hosting === 'refresh') {
    if (route.id === 'services') return Promise.all(['status','services','tunnels','people','devices'].map(load));
    if (route.id === 'routes') load('onions');
  }
  if (host && atHosting() && e.isTrusted) return hosting.click(host.dataset);
  const gw = e.target.closest('[data-gateway]');
  if (gw && atGateway() && e.isTrusted) return gateway.click(gw.dataset);
  const exit = e.target.closest('[data-exit]');
  if (exit && ['status','on','off'].includes(exit.dataset.exit)) {
    if (!e.isTrusted || exitBusy) return;
    if (window.SolAndroid?.solnetVpn) {
      const op = exit.dataset.exit;
      if (op === 'status') { await load('status'); draw(); return; }
      if (!['on','off'].includes(op)) return;
      if (window.prompt('sol.anchor.v1', op === 'on' ? 'on:' + exit.dataset.peer : 'off') !== 'queued')
        toast('Open Devices on this phone to change routing.', { kind:'error' });
      return;
    }
    exitBusy = true;
    draw();
    // Keep one snapshot. A click result must never mask subsequent status
    // loads, including a full refresh after EventSource reconnects.
    const before = loadSeq.status;
    try {
      const result = await admin.exit(exit.dataset.exit, exit.dataset.peer);
      if (loadSeq.status === before && state.status?.solnet) {
        state.status.solnet.exit = result;
        // A status fetch issued before this click may still be in flight.
        loadSeq.status = (before || 0) + 1;
      } else {
        await load('status');
      }
    }
    catch (err) { fail(err); await load('status'); }
    finally {
      exitBusy = false;
      if (exit.dataset.exit !== 'status') stream?.networkChanged();
      draw();
    }
    return;
  }
  const routing = e.target.closest('[data-routing]');
  if (routing) {
    if (!e.isTrusted || routingBusy) return;
    routingBusy = true;
    routingFeedback = 'Checking the private route and system DNS…';
    draw();
    try {
      const net = await requestRouting(admin, routing.dataset.routing);
      routingFeedback = 'Verified the sol0 route and home.sol through the system resolver. Browser settings are separate.';
      state.status = { ...state.status, solnet: net };
    } catch (err) { routingFeedback = err.message; }
    finally { routingBusy = false; await load('status'); draw(); }
    return;
  }
  if (e.target.closest('[data-route-setup]')) {
    const toggle = $('main').querySelector('[data-solnet-system]');
    if (toggle && !toggle.checked) toggle.click();
    return;
  }
  const retry = e.target.closest('[data-retry-services]')?.dataset.retryServices;
  if (retry && directory?.id === retry && ['timeout', 'unavailable'].includes(directory.state)) {
    showServices(retry);
    return;
  }
  const id = e.target.closest('[data-services-for]')?.dataset.servicesFor;
  if (id) {
    if (directory?.id === id) { directory = null; draw(); } else showServices(id);
    return;
  }
  const c = e.target.closest('[data-copy-solnet]');
  if (c) { copy(c.dataset.copySolnet); return; }
  const opened = e.target.closest('a[data-location]');
  if (opened?.dataset.location) {
    try { localStorage.setItem('sol.instances.' + opened.dataset.instanceId, opened.dataset.location); } catch {}
  }
  const t = e.target.closest('[data-act],[data-set]');
  if (!t) return;
  if (t.dataset.act === 'reset-type') return setSetting({font: '', density: ''});
  if (t.dataset.set) { setSetting({ [t.dataset.set]: t.dataset.v }); return; }
  if (t.dataset.act === 'choose-instance') {
    try { localStorage.setItem('sol.instances.' + t.dataset.app, t.dataset.device); draw(); }
    catch { toast('Could not save location', {kind: 'error'}); }
    return;
  }
  if (['refresh-instance','update-instance'].includes(t.dataset.act)) {
    const d = list(state.devices).find(d => !d.this && d.id === t.dataset.id);
    if (!d) return;
    if (t.dataset.act === 'update-instance') {
      const {channel,seq,from,to,digest} = t.dataset;
      t.disabled = true;
      try { await admin.updateHosted({id:t.dataset.app,device:d.id,channel,seq,from,to,...(digest ? {digest} : {})}); }
      catch (err) { toast(err.message, {kind:'error'}); }
    }
    return refreshPairedLauncher(d);
  }
  if (t.dataset.act === 'open-app-directory') return openAppDirectory();
  if (t.dataset.act === 'follow-directory-channel') {
    const selected = t.dataset.host;
    return dialog('Follow an app channel', html`<form><label>Publisher’s Sol channel link <input name="channel" type="text" placeholder="sol://channel?…" maxlength="8192" required></label><p>Follow a trusted publisher across your devices. Review each signed release before installing. A GitHub URL is not a Sol channel link.</p><div class="dlg-actions"><button type="submit" class="primary">Follow</button></div></form>`, (root, close) => {
      root.querySelector('form').addEventListener('submit', (event) => {
        event.preventDefault();
        const link = event.currentTarget.elements.channel.value.trim();
        if (!link.startsWith('sol://channel?')) { fail(new Error('Enter a sol://channel link.')); return; }
        const button = event.currentTarget.querySelector('button');
        button.disabled = true;
        act(async () => { await admin.followAppChannel(link); close();
          if (!selected) await openAppDirectory();
          else if (hostApps?.id === selected) await loadHostApps(selected);
         }, 'Channel followed').finally(() => { button.disabled = false; });
      });
    });
  }

  if (t.dataset.act === 'install-directory-app') {
    const offer = appDirectory?.rows[Number(t.dataset.row)];
    if (!offer?.installable || offer.installed || !offer.channel || !Number.isSafeInteger(offer.seq) || offer.seq < 1) return;
    const directory = appDirectory;
    let review;
    try { review = await admin.previewApp(list(state.devices).find((d) => d.this)?.id, offer); }
    catch (err) { fail(err); return; }
    if (directory !== appDirectory) return;
    return confirmDialog({ title: `Install ${offer.id} ${offer.version} here?`,
      text: `On ${state.status?.me?.device?.name || 'this device'} from publisher ${offer.channel}. ${requestedAccess(review)}. Native apps run as software on this device and are not isolated from your OS user. Continue only if you trust this publisher and app.`,
      action: 'Install', danger: false, run: async () => {
        await admin.installReviewedApp(offer.id, offer.channel, offer.seq);
        await Promise.all([openAppDirectory(), load('apps')]);
        toast('App installed');
      } });
  }
  if (t.dataset.act === 'check-latest') return manualUpdate();
  if (t.dataset.act === 'install-latest') return manualUpdate(t.dataset.id);
  if (t.dataset.act === 'app-host') { await loadHostApps(t.dataset.id); return; }
  if (t.dataset.act === 'host-review' || t.dataset.act === 'host-cancel') {
    if (!hostApps || hostApps.pending) return;
    const row = hostApps.rows?.[Number(t.dataset.index)];
    const current = hostApps;
    current.confirm = null;
    if (t.dataset.act === 'host-review' && row?.installable) {
      current.pending = true;
      current.error = '';
      draw();
      try {
        const review = await admin.previewApp(current.id, row);
        current.confirm = { row, host: current.id, app: row.id, channel: row.channel, seq: row.seq, update: !!row.installed, review };
      } catch (err) { current.error = err.message; }
      finally { current.pending = false; }
    }
    draw(); return;
  }
  if (t.dataset.act === 'host-grant' || t.dataset.act === 'host-revoke') {
    const current = hostApps, approval = current?.confirm;
    const self = list(state.devices).find((d) => d.this);
    const device = t.closest('[data-host-grants]')?.querySelector('[data-grant-device]')?.value;
    if (!approval || approval.host !== self?.id || current.pending || !device || device === self.id) return;
    const {app, channel, seq, update} = approval;
    const revoke = t.dataset.act === 'host-revoke';
    await act(() => revoke ? admin.revokeHostGrant(device) : admin.hostGrant(device, {app, channel, seq, update}),
      revoke ? 'Pending approval revoked' : 'Approved once for five minutes');
    return;
  }
  if (t.dataset.act === 'host-install') {
    const current = hostApps, choice = current?.rows?.[Number(t.dataset.index)];
    const host = list(state.devices).find((d) => d.id === current?.id);
    if (!host || !choice?.installable || choice.installed === choice.version || current.pending) return;
    const approval = current.confirm;
    if (!approval || approval.host !== host.id || approval.row !== choice) return;
    current.confirm = null;
    current.pending = true; current.error = ''; current.notice = ''; draw();
    try {
      await admin.hostInstall(approval.host, {app: approval.app, channel: approval.channel, seq: approval.seq, update: approval.update});
      if (hostApps === current) await loadHostApps(host.id);
      refreshPairedLauncher(host);
    } catch (error) {
      current.error = error.message;
    } finally { current.pending = false; draw(); }
    return;
  }
  if (t.dataset.act === 'revoke-device') return confirmDialog({
    title: 'Revoke phone access?', text: 'This ends microphone, photo backup and file access on this phone.',
    action: 'Revoke access', run: () => window.SolAndroid?.revokeDeviceAccess?.(),
  });
  if (t.dataset.act === 'edit-shortcuts') { window.SolAndroid?.editShortcuts?.(); return; }
  if (t.dataset.act === 'toggle-pin' && e.isTrusted)
    return changePin(t.getAttribute('aria-pressed') === 'true' ? 'unpin' : 'pin', t.dataset.app, t.dataset.device, pinKey());
  if (t.dataset.act === 'app-actions' && e.isTrusted) return appMenu(t);
  if (t.dataset.act === 'open-native') { e.preventDefault(); openNative(t.dataset.id, t.dataset.peer); return; }
  if (!e.isTrusted && ['add-service','edit-service','rm-service','add-onion','rm-onion','open-tunnel','close-tunnel'].includes(t.dataset.act)) return;
  ACTIONS[t.dataset.act]?.(t);
});
document.addEventListener('change', (e) => {
  const t = e.target;
  if (t.dataset.notify !== undefined) act(async () => { state.notifications = await admin.setNotifications(t.checked); draw(); }, t.checked ? 'Notifications on' : 'Notifications off');
  else if (t.dataset.solnet !== undefined) {
    t.disabled = true;
    act(async () => {
      const network = await admin.setSolnet(t.checked);
      state.status = { ...state.status, solnet: network };
    }).then(draw);
  }
  else if (t.dataset.solnetProxy !== undefined) {
    t.disabled = true;
    act(async () => {
      const network = await admin.setSolnetProxy(t.checked ? SOLNET_PROXY_PORT : 0);
      state.status = { ...state.status, solnet: network };
    }).then(draw);
  }
  else if (t.dataset.solnetSystem !== undefined) {
    routingFeedback = '';
    // On Android the app asks for the VPN permission and hands the interface to the node.
    if (typeof window.SolAndroid?.solnetVpn === 'function') { try { window.SolAndroid.solnetVpn(t.checked); } catch (err) { fail(err); } return; }
    t.disabled = true;
    act(async () => {
      const network = await admin.setSolnetSystem(t.checked);
      state.status = { ...state.status, solnet: network };
    }).then(draw);
  }
  else if (t.dataset.toggle) setSetting({ [t.dataset.toggle]: t.checked ? 'on' : 'off' });
  else if (t.dataset.transport) act(async () => { await admin.setTransport(t.dataset.transport, t.checked); await load('status'); }, t.checked ? 'Turned on' : 'Turned off').then(() => draw());
  else if (t.dataset.wifidirect !== undefined) { try { window.SolAndroid.wifiDirect(t.checked); } catch (err) { fail(err); } }
  else if (t.dataset.ble !== undefined) { try { window.SolAndroid.ble(t.checked); } catch (err) { fail(err); } }
  else if (t.dataset.anon) setAnonymous(t);
  else if (t.dataset.showdev) setShowDevices(t);
  else if (t.dataset.select === 'theme') act(async () => { await admin.setTheme(t.value); swapThemeCss(); }, 'Theme changed');
  else if (t.dataset.accentPicker !== undefined) setSetting({ accent: t.value });
});
// Deep links that open a dialog: #/people/add, #/devices/add, #/settings/backup.
const DEEP = { 'people/add': addPerson, 'devices/add': addDevice, 'settings/backup': backupFlow };
function go() {
  directory = null;
  gateway.clear();
  hosting.clear();
  route = parseRoute(location.hash);
  if (consoleJump?.hash !== location.hash) consoleJump = null;
  refreshHosting();
  const deep = DEEP[route.name + '/' + route.id];
  if (deep) { history.replaceState(null, '', '#/' + route.name); route = parseRoute(location.hash); setTimeout(deep, 0); }
  draw();
}
addEventListener('hashchange', () => { go(); $('main').scrollTop = 0; });
phoneQ.addEventListener('change', draw);

// ---------- live updates ----------

let stream = null;
function connect() {
  stream = followAdmin(admin, (type, data) => {
    if (type === 'paired-apps') {
      const host = list(state.devices).find((d) => d.id === data?.device);
      if (host) refreshPairedLauncher(host);
    }
    if (atHosting() && ['console', 'app', 'gateway', 'session', 'service', 'solnet-services', 'onion', 'tunnel', 'person'].includes(type)) hosting.refresh();
    if (atGateway() && ['gateway', 'person', 'session', 'service'].includes(type)) gateway.refresh();
    if (type === 'solnet_exit') load('status');
    if (type === 'session') load('devices');
    if (type === 'solnet-services') { refreshSites(state.status?.solnet, true); if (directory) showServices(directory.id); }
    for (const k of EVENT_KEYS[type] || []) load(k);
    if (type === 'theme') { load('themes'); swapThemeCss(); }
    if (type === 'inbox' || type === 'person') { /* counts live in the same state */ }
  }, {
    allowed: () => !locked,
    refresh: () => loadAll().then(() => { refreshHosting(); if (directory) showServices(directory.id); }),
    lost: () => load('status'),
  });
}

// Only a direct localhost navigation receives a daemon instance marker.
// No credentials or URL state accompany the probe. On failure boot here.
async function preferHome() {
  const expected = document.querySelector('meta[name="sol-home"]')?.content;
  if (!expected || location.hostname !== 'localhost' || location.pathname !== '/' || location.search || location.hash || top !== self) return false;
  try {
    const reply = await fetch('https://home.sol/_sol/home-probe', {
      credentials:'omit', redirect:'error', referrerPolicy:'no-referrer', cache:'no-store', signal:AbortSignal.timeout(1600)
    });
    if (reply.ok && await reply.text() === expected && !location.hash) {
      // A browser can intercept a top-level name after a successful
      // fetch. Preserve a working Back destination without repeating
      // the probe, even when restored from the page cache.
      history.replaceState(null, '', '/?local=1');
      addEventListener('pageshow', e => { if (e.persisted) location.reload(); });
      location.assign('https://home.sol/');
      return true;
    }
  } catch { /* Missing split DNS, browser trust or support leaves localhost usable. */ }
  return false;
}
async function openShortcut() {
  const key = window.SolAndroid?.takeShortcut?.();
  if (!key) return false;
  try {
    const target = await resolveShortcut(key, admin);
    if (target.native) {
      if (!window.SolAndroid.openApp(target.native)) throw new Error('Could not open this Android app.');
    } else {
      location.replace(target.url);
      return true;
    }
  } catch (err) {
    dialog('Cannot open shortcut', html`<p>${err.message || 'This app is unavailable.'}</p><div class="dlg-actions"><a class="btn" href="#/apps">View apps</a></div>`, (d, close) => {
      d.querySelector('a').onclick = close;
    });
  }
  return false;
}
if (!await preferHome() && !await openShortcut()) {
  // A cross-site landing is just a shell. Establish at most one session
  // before starting parallel data requests.
  if (location.origin === 'https://home.sol' || document.querySelector('meta[name="sol-home"]')) await load('status');
  watchFavicon();
  applyTheme();
  go();
  tick();
  loadAll().then(() => { connect(); if (SELFTEST) selftest(); });
}

// ---------- self-test hook ----------

// `?selftest=1` (honoured by the daemon's login redirect only when it runs with SOL_UI_SELFTEST=1)
// walks the main screens and POSTs a summary of the rendered DOM to /__selftest, so `make ui-e2e`
// can assert what a real daemon's data looks like on screen. Normal runs never use it.
const SELFTEST = new URLSearchParams(location.search).has('selftest');
// `?shot=1` (test daemons only) holds the load event for a moment and stops animations, for screenshots.
if (new URLSearchParams(location.search).has('shot')) {
  document.documentElement.toggleAttribute('data-shot', true); // home.css stops animations
  document.head.append(Object.assign(document.createElement('link'), { rel: 'stylesheet', href: '/__hold' }));
}
async function selftest() {
  const txt = (el) => (el?.textContent || '').replace(/\s+/g, ' ').trim();
  const all = (sel) => [...document.querySelectorAll(sel)];
  const settle = async (r) => { for (let i = 0; i < 40 && $('shell').dataset.route !== (r || 'home'); i++) await new Promise((x) => setTimeout(x, 50)); await new Promise((x) => setTimeout(x, 100)); };
  const out = { screens: {}, errors: [] };
  addEventListener('error', (e) => out.errors.push(String(e.message)));
  for (const r of ['', 'apps', 'people', 'devices', 'sharing', 'inbox', 'settings']) {
    location.hash = '#/' + r; await settle(parseRoute(location.hash).name);
    const main = $('main');
    if (r === 'apps') {
      const local = list(state.devices).find((d) => d.this);
      if (local) {
        await loadHostApps(local.id); await settle(r);
        if (!main.querySelector('[data-host-health]') || !main.querySelector('[data-host]')) out.errors.push('Missing host status or channel onboarding');
      }
    }
    if (r === 'settings' && !main.querySelector('details.adv [data-act="new-agent"]')?.closest('section')?.textContent.includes('Automation keys')) out.errors.push('Missing Advanced automation keys');
    out.screens[r || 'home'] = {
      title: txt(main.querySelector('h1.greet, .page-head h1')),
      greet: txt($('greet')),
      widgets: all('.widget').map((w) => ({ title: txt(w.querySelector('.widget-title')), value: txt(w.querySelector('.widget-value')), sub: txt(w.querySelector('.widget-sub')) })),
      apps: all('.app-grid .app').map((a) => txt(a)),
      rows: all('#main [data-item]').map(txt),
      inboxLink: txt(main.querySelector('.inbox-card h2 a')),
      inboxPreview: all('.inbox-card .mini .row-title').map(txt),
      me: txt(document.querySelector('#side .me')),
      avatar: document.querySelector('#side sol-avatar')?.getAttribute('name') || '',
      empty: txt(document.querySelector('.home-empty')),
      overflow: document.documentElement.scrollWidth > innerWidth + 1,
    };
  }
  // Exercise the Home shortcut against the same picker used in Settings.
  location.hash = '#/';
  await settle('home');
  document.querySelector('.change-wallpaper')?.click();
  await settle('settings');
  if (!document.querySelector('details.appearance[open] [data-act="add-wallpaper"]') ||
      all('.type-settings [data-set="font"]').length !== 3 || all('.type-settings [data-set="density"]').length !== 2) {
    out.errors.push('Home did not open the wallpaper picker and text controls');
  }
  const find = $('main').querySelector('[data-find]');
  if (find) {
    for (const [query, result] of [['custom picture','add-wallpaper'], ['check for updates','check-latest'],
      ['check network now','network'], ['Nostr relay','gateway'], ['pin Files','pin']]) {
      find.value = query;
      filterRows(find);
      if ($('main').querySelector('[data-results] a')?.dataset.result !== result) out.errors.push('Missing result: ' + query);
    }
  }
  location.hash = '#/';
  out.errors.push(...cspViolations.map((v) => 'CSP ' + v));
  try { await fetch('/__selftest', { method: 'POST', body: JSON.stringify(out) }); } catch { /* the harness will time out */ }
}
