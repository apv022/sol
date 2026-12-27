// The Apps grid (Home and the Apps page) and the sidebar's app list. A web app opens its own
// origin; an Android app connected to Sol (external, design/APPS_EVERYWHERE.md M5) has no web UI
// and opens natively through the Android shell's bridge (window.SolAndroid.openApp, which checks
// the id against the node's own app list). Without the bridge (a browser) such an app shows as
// "Android app" and is not a link: nothing here could open it. Every value from the API reaches
// the DOM through html`` (escaped).
import { html, raw } from '/sol.js';
import { icons } from '/kit/icons.js';
import { appIconSpec, isAndroidApp } from '/util.js';

/** The apps the grid shows: those with a web UI and the connected Android apps. */
export function gridApps(apps) {
  return (Array.isArray(apps) ? apps : []).filter((a) => a && (a.url || (a.external && a.package)));
}

/**
 * How a grid app opens here: "web" (its URL), "native" (the Android shell launches it) or
 * "none" (an Android app seen from a browser, which cannot start it).
 */
export function appOpenKind(a, win = globalThis) {
  if (a?.url) return 'web';
  if ((!a?.device || a.device === 'local') && a?.external && a.package && isAndroidApp(win) && typeof win.SolAndroid?.openApp === 'function') return 'native';
  return 'none';
}

/** An app's icon: its own (the kit falls back to the tile when it can't be loaded), or a glyph on a gradient. */
export function appArt(a) {
  const spec = appIconSpec(a, icons);
  return html`<sol-app-icon src="${spec.src || ''}" glyph="${spec.glyph}" letter="${spec.letter}" hue="${spec.hue}"></sol-app-icon>`;
}

/** One tile of the grid; i staggers the first paint's animation. */
export function appTile(a, i, win = globalThis) {
  const art = appArt(a);
  const label = a.compactName ? html`aria-label="${a.name}" title="${a.name}"` : '';
  if (a.status && !a.url) return html`<div class="app" aria-disabled="true">${art}<span>${a.name}</span></div>`;
  switch (appOpenKind(a, win)) {
    case 'web': return html`<a class="app" ${label} data-var-i="${i}" data-location="${a.device || ''}" data-instance-id="${a.id}" href="${a.url}" ${a.running === false ? raw('data-off') : ''}>${art}<span>${a.compactName || a.name}</span></a>`;
    case 'native': return html`<a class="app" ${label} data-var-i="${i}" href="#" role="button" data-act="open-native" data-id="${a.id}">${art}<span>${a.compactName || a.name}</span></a>`;
    default: return html`<div class="app" data-var-i="${i}" data-native aria-disabled="true" title="An Android app: open it in Sol on your phone">${art}<span>${a.name}</span><small class="app-where">Android app</small></div>`;
  }
}

/** One app of the sidebar's Apps group. */
export function sideApp(a, win = globalThis) {
  if (a.status && !a.url) return html`<span class="side-item side-app" aria-disabled="true">${appArt(a)}${a.name}</span>`;
  switch (appOpenKind(a, win)) {
    case 'web': return html`<a class="side-item side-app" data-location="${a.device || ''}" data-instance-id="${a.id}" href="${a.url}" ${a.running === false ? raw('data-off') : ''}>${appArt(a)}${a.name}</a>`;
    case 'native': return html`<a class="side-item side-app" href="#" role="button" data-act="open-native" data-id="${a.id}">${appArt(a)}${a.name}</a>`;
    default: return html`<span class="side-item side-app" data-native aria-disabled="true" title="An Android app: open it in Sol on your phone">${appArt(a)}<span class="grow">${a.name}<span class="row-sub">Android app</span></span></span>`;
  }
}

// Only the native directory supplies remote instances. Never pass service rows
// through gridApps: they also have URLs but use a different authorization model.
export function instances(local, devices, hosts, preference) {
  const groups = new Map();
  function add(a) {
    if (!groups.has(a.id)) groups.set(a.id, []);
    groups.get(a.id).push(a);
  }
  for (const a of gridApps(local)) add({...a, device: 'local', location: 'This device'});
  for (const d of devices) {
    if (d.this) continue;
    const host = hosts.get(d.id);
    for (const a of host?.rows || []) {
      const status = !d.online ? 'Offline' : host.error || (!a.running ? 'Stopped' : 'Online');
      add({...a, device: d.id, location: d.name, status, url: status === 'Online' ? a.url : ''});
    }
  }
  return Array.from(groups, ([id, choices]) => {
    for (const c of choices) c.onlyLocal = choices.length === 1 && c.device === 'local';
    const saved = preference(id);
    const choice = saved ? choices.find(a => a.device === saved) : choices.length === 1 && choices[0];
    if (!choice) return {id, choices, name: choices[0].name + ' · Choose location', icon: choices.find(a => a.icon)?.icon, url: '#/apps'};
    const name = choice.onlyLocal ? choice.name :
      choice.name + ' · ' + choice.location;
    return {...choice, choices, name: choice.status && choice.status !== 'Online' ? name + ' · ' + choice.status : name};
  });
}

export function instanceControls(a) {
  if (a.onlyLocal) return '';
  const offer = a.offer;
  return html`<section class="section" data-instance="${a.id}"><h3>${a.name}</h3>
    ${a.choices.length > 1 || !a.device ? html`<p>Each location has separate data. Choose where to open this app.</p>
      ${a.choices.map(c => html`<button data-act="choose-instance" data-app="${a.id}" data-device="${c.device}" aria-pressed="${a.device === c.device}">${c.location} · ${c.status || 'Local'}</button>`)}` : ''}
    <p role="status">${a.version || ''} ${a.status || ''} ${a.progress || ''}</p>
    ${a.device && a.url ? html`<a class="btn" data-location="${a.device || ''}" data-instance-id="${a.id}" href="${a.url}">Open</a>` : ''}
    ${a.device && a.url && a.fallback ? html`<a class="btn" href="${a.fallback}">Open without DNS</a>` : ''}
    ${a.device && a.device !== 'local' ? html`<button data-act="refresh-instance" data-id="${a.device}">Refresh</button>` : ''}
    ${offer && a.status === 'Online' ? html`<p>Version ${offer.to} briefly interrupts access. Publisher <code class="wraps">${offer.channel}</code></p>
      <button data-act="update-instance" data-digest="${offer.digest || ''}" data-app="${a.id}" data-id="${a.device}" data-to="${offer.to}" data-from="${offer.from}" data-channel="${offer.channel}" data-seq="${offer.seq}">Update on ${a.location}</button>` : ''}
  </section>`;
}

// A shortcut is a browser display preference. Resolve it against the live
// registration every time. A preferred instance or another host is never a substitute.
export function readPins(value) {
  try {
    const pins = JSON.parse(value);
    if (Array.isArray(pins)) {
      const seen = new Set();
      return pins.filter(p => {
        if (!Array.isArray(p) || p.length !== 2 || !p.every(s => typeof s === 'string' && s.length > 0)) return false;
        const key = JSON.stringify(p);
        if (seen.has(key)) return false;
        seen.add(key);
        return true;
      });
    }
  } catch { /* A damaged preference cannot supply a launch target. */ }
  return [];
}

export function resolvePins(pins, groups, devices) {
  return pins.map(([id, device]) => {
    const app = groups.find(g => g.id === id)?.choices.find(a => a.device === device);
    if (app) return app;
    const location = device === 'local' ? 'This device' : devices.find(d => d.id === device)?.name || 'Paired device';
    return {id, device, location, name: id, status: 'Unavailable'};
  });
}

// Only a daemon-generated paired origin identifies a launcher shortcut.
// DNS mode has a separate loopback fallback. The landing path may be non-root.
export function shortcutHost(a) {
  if (a.device === 'local' || a.status !== 'Online' || !a.url) return '';
  const m = /^http:\/\/([a-z0-9-]+)\.([0-9a-f]{16})\.paired-app\.localhost:\d+\//.exec(a.fallback || a.url);
  return m && m[1] === a.id ? m[2] : '';
}

// running describes the daemon's web process. A connected Android package
// starts through the shell and does not run such a process.
export function canLaunch(a, win = globalThis) {
  const kind = appOpenKind(a, win);
  return kind === 'native' || (kind === 'web' && a.running !== false);
}

export function homeShortcut(a, win = globalThis) {
  const stopped = appOpenKind(a, win) === 'web' && a.running === false;
  const status = a.status || (stopped ? 'Stopped' : '');
  return {...a, status, url: stopped ? '' : a.url,
    compactName: a.onlyLocal && !status ? a.name : '',
    name: [a.name, a.location, status !== 'Online' && status].filter(Boolean).join(' · ')};
}

export function pinActions(a, pinned, win = globalThis) {
  const actions = [];
  const available = canLaunch(a, win);
  if (pinned) actions.push({act:'unpin', label:'Remove from Sol Home', icon:'minus'});
  else if (available) actions.push({act:'pin', label:'Pin to Sol Home', icon:'pin'});
  if (available && (a.device === 'local' ? win.SolAndroid?.addToHomeScreen :
    shortcutHost(a) && win.SolAndroid?.pinHostedApp)) {
    actions.push({act:'phone-pin', label:'Add to Android home screen', icon:'phone'});
  }
  return actions;
}

export function registrationRow(a, pinned, win = globalThis) {
  const kind = appOpenKind(a, win);
  const available = canLaunch(a, win);
  const status = a.status || (kind === 'native' || !a.url ? 'Android app' : a.running === false ? 'Stopped' : '');
  const info = html`${appArt(a)}<span class="grow"><strong>${a.name}</strong>
    <span class="row-sub wraps">${a.location}${status ? ' · ' + status : ''}${pinned ? ' · On Sol Home' : ''}</span></span>`;
  return html`<div data-item class="registration" tabindex="-1" data-app="${a.id}" data-device="${a.device}" data-filter="pin shortcut sol home ${a.name} ${a.id} ${a.location} ${status}">
    ${!available ? html`<span class="app-info" aria-disabled="true">${info}</span>` :
        kind === 'native' ? html`<button type="button" class="app-info" data-act="open-native" data-id="${a.id}">${info}</button>` :
        html`<a class="app-info" href="${a.url}" data-location="${a.device}" data-instance-id="${a.id}">${info}</a>`}
    ${available || pinned ? html`<button type="button" class="ghost" data-act="toggle-pin"
      data-app="${a.id}" data-device="${a.device}" aria-pressed="${pinned ? 'true' : 'false'}"
      aria-label="Pin ${a.name} on ${a.location} to Sol Home" title="${pinned ? 'Remove from Sol Home' : 'Pin to Sol Home'}">
      <sol-icon name="${pinned ? 'check' : 'pin'}"></sol-icon></button>` : ''}
    ${pinActions(a, pinned, win).length > 1 || win.SolAndroid?.editShortcuts ? html`<button type="button" class="ghost" data-act="app-actions"
      data-app="${a.id}" data-device="${a.device}" aria-haspopup="menu" title="More actions" aria-label="Actions for ${a.name} on ${a.location}">
      <sol-icon name="more"></sol-icon></button>` : ''}
  </div>`;
}
