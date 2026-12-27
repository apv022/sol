// Pure helpers for the Sol app: greeting, clock, relative time, app icon specs, sizes. No DOM,
// no imports, so browser tests can call them directly.

/** "Good morning" etc. for a Date; small hours get a plain "Hello". */
export function greeting(date = new Date()) {
  const h = date.getHours();
  if (h >= 5 && h < 12) return 'Good morning';
  if (h >= 12 && h < 17) return 'Good afternoon';
  if (h >= 17 && h < 22) return 'Good evening';
  return 'Hello';
}

/** The greeting with the person's first name: "Good morning, Alice". */
export function greetingFor(name, date = new Date()) {
  const first = String(name || '').trim().split(/\s+/)[0];
  return first ? `${greeting(date)}, ${first}` : greeting(date);
}

/** Time for the big clock, in the person's locale ("9:41"); the AM/PM marker is dropped. */
export function clockText(date = new Date(), locale) {
  return date.toLocaleTimeString(locale, { hour: 'numeric', minute: '2-digit' }).replace(/\s?[AP]M$/i, '');
}

/** "Thursday, 19 November" in the person's locale. */
export function dateText(date = new Date(), locale) {
  return date.toLocaleDateString(locale, { weekday: 'long', day: 'numeric', month: 'long' });
}

/** Milliseconds until the next minute starts, so the clock ticks exactly when it changes. */
export function msToNextMinute(date = new Date()) {
  return 60000 - (date.getSeconds() * 1000 + date.getMilliseconds());
}

/** "just now", "5 minutes ago", "yesterday", "3 Nov". `ts` is unix seconds or milliseconds or ISO. */
export function relTime(ts, now = Date.now()) {
  const ms = toMs(ts);
  if (!ms) return 'never';
  const s = Math.round((now - ms) / 1000);
  if (s < 45) return 'just now';
  if (s < 3600) { const m = Math.max(1, Math.round(s / 60)); return `${m} minute${m === 1 ? '' : 's'} ago`; }
  if (s < 86400) { const h = Math.round(s / 3600); return `${h} hour${h === 1 ? '' : 's'} ago`; }
  if (s < 172800) return 'yesterday';
  return new Date(ms).toLocaleDateString(undefined, { day: 'numeric', month: 'short' });
}

/** Normalises unix seconds, unix milliseconds or an ISO string to milliseconds (0 if unknown). */
export function toMs(ts) {
  if (!ts) return 0;
  if (typeof ts === 'string' && !/^\d+$/.test(ts)) { const t = Date.parse(ts); return Number.isNaN(t) ? 0 : t; }
  const n = Number(ts);
  return n < 1e12 ? n * 1000 : n;
}

/** Minutes left until `expires` (at least 0), for "Valid for 9 more minutes". */
export function minutesLeft(expires, now = Date.now()) {
  return Math.max(0, Math.ceil((toMs(expires) - now) / 60000));
}

/** Bytes as "1.4 GB". */
export function bytes(n) {
  const u = ['B', 'KB', 'MB', 'GB', 'TB'];
  let i = 0, v = Number(n) || 0;
  while (v >= 1000 && i < u.length - 1) { v /= 1000; i++; }
  return `${v >= 10 || i === 0 ? Math.round(v) : v.toFixed(1)} ${u[i]}`;
}

/** A stable hue 0..359 from a string (same idea as the kit's avatar). */
// Hues of the built-in apps, picked to be far apart so the grid tells them apart at a glance.
const HUES = { files: 250, notes: 300, tasks: 150, calendar: 25, music: 0, photos: 330, video: 50, chat: 200, browser: 225 };

/** The icon hue of an app: a fixed one for built-in apps, else one derived from the id. */
export function hueOf(key) {
  if (Object.hasOwn(HUES, key)) return HUES[key];
  let h = 0;
  for (const c of String(key)) h = (h * 31 + c.codePointAt(0)) % 360;
  return h;
}

const GLYPHS = { files: 'folder', notes: 'edit', music: 'music', photos: 'image', video: 'video', tasks: 'check', calendar: 'calendar', chat: 'send', browser: 'globe' };

/**
 * What to draw for an app: its own icon when it is a safe image (a data: image or a path on this
 * origin), and the tile to draw without one: a glyph its manifest names or its id is known for,
 * else (glyph '') the first letter of its name, on a gradient whose hue comes from the id.
 * `glyphs` is the set of glyph names the kit has.
 */
export function appIconSpec(app, glyphs = null) {
  const icon = String(app?.icon || '');
  const known = (g) => !!g && (!glyphs || g in glyphs);
  const letter = ([...String(app?.name || app?.id || '').trim()][0] || '').toUpperCase();
  const tile = (named) => ({ kind: 'glyph', glyph: [named, GLYPHS[app?.id]].find(known) || '', letter, hue: hueOf(app?.id || '') });
  if (/^data:image\/(png|jpeg|webp|svg\+xml);/i.test(icon) || /^\/(?!\/)/.test(icon)) return { ...tile(''), kind: 'img', src: icon };
  return tile(icon);
}

/** Parses the route from a location hash: "#/people/bob" -> {name: 'people', id: 'bob'}. */
export function parseRoute(hash) {
  const parts = String(hash || '').replace(/^#\/?/, '').split('/').filter(Boolean).map((p) => { try { return decodeURIComponent(p); } catch { return p; } });
  // Preserve old bookmarks and Android history without a second redirect entry.
  if (['services','sharing'].includes(parts[0])) return {name:'console', id:'services'};
  if (parts[0] === 'settings' && ['gateway','hosting','services'].includes(parts[1])) return {name:'console', id:parts[1] === 'hosting' ? null : parts[1]};
  if (parts[0] === 'console') return {name:'console', id:['services','nodes','gateway','routes'].includes(parts[1]) ? parts[1] : null};
  const name = ['apps', 'people', 'devices', 'inbox', 'settings'].includes(parts[0]) ? parts[0] : 'home';
  return { name, id: name === 'home' ? null : parts[1] || null };
}

// ---- appearance ----

/** Bundled artwork for the picker. The original CSS scenes remain valid for saved choices. */
export const WALLPAPERS = ['solstice', 'orbit', 'canopy', 'courtyard'];
export const BUILTIN_WALLPAPERS = [...WALLPAPERS, 'dusk', 'aurora', 'ember', 'slate'];
/** What an uploaded wallpaper may be, and how big (the daemon enforces the same). */
export const WALLPAPER_TYPES = ['image/png', 'image/jpeg', 'image/webp'];
export const MAX_WALLPAPER_BYTES = 15 * 1024 * 1024;

/**
 * The wallpaper a setting value means: `{name, id}` where name is a built-in, or "custom" with
 * the uploaded image's id. An unknown value, or a custom one whose image is not in `customs`
 * (a list of {id}; null while it has not loaded yet, which trusts the setting), is dusk.
 */
export function wallpaperOf(setting, customs = null) {
  const m = /^custom:([a-f0-9]{16})$/.exec(setting || '');
  if (m && (customs === null || customs.some((c) => c.id === m[1]))) return { name: 'custom', id: m[1] };
  return { name: BUILTIN_WALLPAPERS.includes(setting) ? setting : 'dusk', id: '' };
}

/** The dashboard waits for its theme; the independent picker catalog is not a gate. */
export function dashboardWallpaper(theme) {
  return theme?.settings ? wallpaperOf(theme.settings.wallpaper) : null;
}

/** Why a file cannot be a wallpaper, or '' when it can. */
export function wallpaperFileError(file) {
  if (!file || !WALLPAPER_TYPES.includes(file.type)) return 'Choose a PNG, JPEG or WebP image';
  if (file.size > MAX_WALLPAPER_BYTES) return 'That image is over 15 MB';
  return '';
}

/**
 * How the accent row shows `accent` (a saved value, '' for the theme's own): the swatch it
 * equals (`kind` "swatch", the default one being ''), else "custom" with the colour for the picker.
 * `swatches` are the colours offered, the first being the default.
 */
export function accentChoice(accent, swatches) {
  const a = String(accent || '').toLowerCase();
  if (!a) return { kind: 'swatch', value: '' };
  const i = swatches.findIndex((c) => c.toLowerCase() === a);
  if (i === 0) return { kind: 'swatch', value: '' };
  if (i > 0) return { kind: 'swatch', value: swatches[i] };
  return { kind: 'custom', value: /^#[0-9a-f]{6}$/.test(a) ? a : swatches[0] };
}

// ---- home widgets ----

/**
 * The Storage widget's text from status.storage: what the Sol folder holds, and the room the
 * device has left. `used` is the folder, not the disk. Old or missing fields show nothing.
 */
export function storageView(st) {
  if (!st) return null;
  return { value: st.measured === false ? '…' : bytes(st.used), sub: Number.isFinite(st.free) ? `${bytes(st.free)} free on this device` : '' };
}

/** True inside the Android app (its shell exposes window.SolAndroid.isApp, a flag or a method). */
export function isAndroidApp(win = globalThis) {
  const a = win.SolAndroid;
  if (!a) return false;
  try { return typeof a.isApp === 'function' ? !!a.isApp() : !!a.isApp; } catch { return false; }
}

// ---- agent keys ----

/** An agent's name as the daemon accepts it. */
export const AGENT_NAME_RE = /^[a-z0-9][a-z0-9._-]{0,63}$/;

/**
 * The scope list for a new agent from the form's picks: `all` (everything, "*"), `apps` (the app
 * ids picked whole, "<id>.*") and `actions` (single action names). A single action whose app
 * was picked whole is left out, and the list is sorted and without repeats.
 */
export function agentScopes({ all = false, apps = [], actions = [] }) {
  if (all) return ['*'];
  const whole = new Set(apps);
  const out = new Set(apps.map((a) => `${a}.*`));
  for (const act of actions) if (!whole.has(act.split('.')[0])) out.add(act);
  return [...out].sort();
}

/** The command that runs an action as the agent on the computer that holds the key file. */
export function agentCommand(name, keyPath) {
  const q = (s) => (/^[\w@%+=:,./-]+$/.test(s) ? s : `'${String(s).replace(/'/g, `'\\''`)}'`);
  return { here: `sol do --as-agent ${q(name)} <app>.<action>`, elsewhere: `SOL_AGENT_KEY=${q(keyPath)} sol do <app>.<action>` };
}

/** The default port of the Solnet SOCKS5 proxy (daemon.DefaultSolnetProxy). */
export const SOLNET_PROXY_PORT = 1055;

/**
 * The commands that reach one of my devices over Solnet in user mode: ssh through `sol nc`, and
 * curl through the SOCKS5 proxy (when it is on). Host names are DNS labels plus `.sol`; the
 * caller escapes the text before it reaches the DOM.
 */
export function solnetCommands(host, proxy) {
  return {
    ssh: `ssh -o ProxyCommand='sol nc %h %p' ${host}`,
    curl: proxy ? `curl --socks5-hostname ${proxy} http://${host}:PORT/` : '',
  };
}

/** The marker the daemon puts in place of a secret argument (sdk/go/sol.Redacted). */
export const REDACTED = '••••';

/**
 * One line naming the call an open approval would run: `vault.unlock user: "al", password: ••••`.
 * The daemon already redacted secret values; the caller escapes the text before it reaches the DOM.
 */
export function callText(action, max = 200) {
  if (!action || !action.action) return '';
  const args = action.args && typeof action.args === 'object' && !Array.isArray(action.args)
    ? Object.entries(action.args).map(([k, v]) => `${k}: ${v === REDACTED ? REDACTED : JSON.stringify(v)}`).join(', ')
    : (action.args === undefined || action.args === null ? '' : (action.args === REDACTED ? REDACTED : JSON.stringify(action.args)));
  const s = args ? `${action.action} ${args}` : action.action;
  return s.length > max ? `${s.slice(0, max - 1)}…` : s;
}
