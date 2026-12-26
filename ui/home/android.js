// Android shortcuts use the same device label as daemon.websiteDevice. Never derive an
// Android target from a service, offer, last-used location, or a cached display row.
export async function deviceKey(device) {
  const bytes = new TextEncoder().encode('solnet-device/v1/' + device);
  const digest = await crypto.subtle.digest('SHA-256', bytes);
  return Array.from(new Uint8Array(digest, 0, 8), n => n.toString(16).padStart(2, '0')).join('');
}

function pairedURL(app, host, port) {
  if (!app?.running || !app.url) return '';
  // Solnet can supply a friendly URL. The daemon also supplies the scoped loopback route.
  const url = app.fallback || app.url;
  const origin = 'http://' + app.id + '.' + host + '.paired-app.localhost:' + port;
  return url.startsWith(origin + '/') && new URL(url).origin === origin ? url : '';
}

export function hostedShortcuts(devices, hosts, port = location.port) {
  const result = [];
  for (const d of devices) {
    const entry = hosts.get(d.id);
    if (d.this || !d.online || !entry?.key || entry.error) continue;
    for (const app of entry.rows) {
      if (pairedURL(app, entry.key, port)) result.push({id: app.id, host: entry.key, version: app.version || '', hasIcon: !!app.icon, name: app.name + ' · ' + d.name});
    }
  }
  return result;
}

// Private ShortcutActivity supplies this once after login. Check again on every launch,
// including launcher pins created before this Home version. Keep manifest landing paths.
export async function resolveShortcut(key, admin, port = location.port) {
  const match = /^(local|native|[a-f0-9]{16}):([a-z][a-z0-9-]{1,31})$/.exec(key);
  if (!match) throw new Error('Invalid app shortcut.');
  const [, host, id] = match;
  if (host === 'local' || host === 'native') {
    const app = (await admin.apps()).find(a => a.id === id);
    if (host === 'native' && app?.external && app.package) return {native: id};
    if (host === 'local' && app?.url?.startsWith('http://' + id + '.localhost:' + port + '/')) return {url: app.url};
    throw new Error('This app is no longer available on this phone.');
  }
  const devices = (await admin.devices()).filter(d => !d.this);
  const keys = await Promise.all(devices.map(d => deviceKey(d.id)));
  const matches = devices.filter((d, i) => keys[i] === host);
  if (matches.length !== 1) throw new Error('The app host is no longer paired.');
  const device = matches[0];
  if (!device.online) throw new Error(device.name + ' is offline. Try again when it reconnects.');
  const app = (await admin.hostedApps(device.id)).find(a => a.id === id);
  const url = pairedURL(app, host, port);
  if (!url) throw new Error('This app is stopped or no longer shared by ' + device.name + '.');
  return {url};
}

// The daemon revokes by registration ID. Equal labels and package names can belong
// to separate grants. Repeated observations of one registration share one action.
export function connectedGrants(apps) {
  const grants = new Map();
  for (const app of apps) {
    if (!app.external || !app.id) continue;
    const previous = grants.get(app.id);
    grants.set(app.id, {...app, scopes:[...new Set([...(previous?.scopes || []), ...(app.scopes || [])])]});
  }
  return [...grants.values()];
}

// The saved list contains only app and device identifiers. Rebuild links from live
// directory choices so two installations never inherit one another's shortcuts.
export function homeEntries(saved, groups) {
  if (!Array.isArray(saved)) return [];
  const live = new Map();
  for (const group of groups) {
    for (const choice of group.choices) {
      const key = choice.device + ':' + choice.id;
      const name = choice.device === 'local' ? choice.name : choice.name + ' · ' + choice.location;
      live.set(key, {...choice, name: choice.status && !choice.url ? name + ' · ' + choice.status : name});
    }
  }
  return [...new Set(saved)].map(key => live.get(key)).filter(Boolean);
}

// Only local daemon bindings have a verified package. Never group a paired app,
// an unbound client or a similarly named app on the strength of its label.
export function packageRows(rows, saved = []) {
  const groups = new Map();
  const preferred = new Set(saved.filter(([,d]) => d === 'local').map(([id]) => id));
  for (const a of rows) {
    const bound = a.external && (!a.device || a.device === 'local') &&
      /^[A-Za-z][\w]*(\.[A-Za-z][\w]*)+$/.test(a.package || '');
    const key = bound ? a.package + ':' + (a.cert || '') : a;
    if (!groups.has(key)) groups.set(key, []);
    groups.get(key).push(a);
  }
  return [...groups.values()].map(grants => ({
    app: grants.find(a => preferred.has(a.id)) || grants[0], grants,
  }));
}

// Rasterize the authenticated directory icon in image mode (including SVG).
// The Android bridge accepts only the resulting fixed-size PNG, never a URL.
export async function shortcutPNG(app, device) {
  if (!/^[a-z][a-z0-9-]{1,31}$/.test(app.id) || !app.icon?.startsWith('/app-icons/' + app.id + '?')) return '';
  const url = new URL(app.icon, location.origin);
  const q = url.searchParams;
  if (!device || q.getAll('device').length !== 1 || q.get('device') !== device ||
      q.get('v') !== app.version || q.getAll('v').length !== 1 || url.hash) return '';
  const response = await fetch(url, {mode:'same-origin', redirect:'error', signal:AbortSignal.timeout(9000)});
  if (!response.ok) return '';
  // /app-icons checks the file type and caps responses at 512 KiB.
  const data = await response.blob();
  if (data.size > 512 * 1024 || !/^image\/(svg\+xml|png|jpeg)$/.test(data.type.split(';')[0])) return '';
  const img = new Image(192,192);
  img.src = URL.createObjectURL(data);
  try {
    await img.decode();
    const canvas = document.createElement('canvas');
    canvas.width = canvas.height = 192;
    canvas.getContext('2d').drawImage(img,0,0,192,192);
    return canvas.toDataURL('image/png').split(',')[1];
  } finally { URL.revokeObjectURL(img.src); }
}

// One PackageManager check per connected package per registry load. Keep the
// underlying registrations for Settings even when an app is no longer launchable.
export function refreshPackages(rows, bridge) {
  for (const {app, grants} of packageRows(connectedGrants(rows))) {
    if (!app.package || !app.cert) continue;
    let installed = false, png = '';
    try {
      installed = !bridge.isInstalledApp || bridge.isInstalledApp(app.package, app.cert);
      if (installed) png = bridge.packageIcon?.(app.id, app.package, app.cert);
    } catch { /* Package may have changed during the snapshot. */ }
    for (const row of rows) {
      if (!grants.some(g => g.id === row.id)) continue;
      row.unavailable = !installed;
      if (png) row.icon = 'data:image/png;base64,' + png;
      else if (bridge.isInstalledApp) delete row.icon;
    }
  }
}
