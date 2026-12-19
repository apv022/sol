// Installed app UIs are distinct from release offers and Solnet port shares.
// Pins store only explicitly chosen IDs and labels. Never trust a saved URL or a disconnected host.
import { html } from '/sol.js';

export function hostedDirectory(admin, draw, storage) {
  const hosts = new Map();
  const key = d => 'sol.hosted.' + d.id;
  function pins(d) {
    try {
      const data = JSON.parse(storage().getItem(key(d)) || '[]');
      return data.filter(a => typeof a.id === 'string' && typeof a.name === 'string')
        .map(({id,name}) => ({id,name}));
    } catch { return []; }
  }
  function save(d, rows) {
    if (rows.length) storage().setItem(key(d), JSON.stringify(rows.map(({id,name}) => ({id,name}))));
    else storage().removeItem(key(d));
  }
  function toggle(d, id) {
    const chosen = pins(d);
    const a = hosts.get(d.id)?.rows.find(row => row.id === id);
    if (chosen.some(row => row.id === id)) save(d, chosen.filter(row => row.id !== id));
    else if (d.online && a) save(d, [...chosen, a]);
    draw();
  }
  async function refresh(d) {
    if (d.this) return;
    const entry = { state: d.online ? 'Checking…' : 'Offline', rows: [] };
    hosts.set(d.id, entry);
    if (!d.online) return;
    try {
      const rows = await admin.hostedApps(d.id);
      if (!Array.isArray(rows)) throw Error();
      entry.rows = rows;
      entry.state = rows.length ? 'Online' : 'Online · No apps available to this device';
    } catch (e) {
      entry.state = e.code === 'forbidden' ? 'Not authorized' :
        e.code === 'not_found' ? 'Update Sol on this host' : 'Unavailable';
    }
    if (hosts.get(d.id) !== entry) return;
    // A denial or a successful list without this app retires its old label.
    if (entry.state === 'Not authorized' || entry.state.startsWith('Online')) {
      const chosen = pins(d);
      try { save(d,entry.rows.filter(a => chosen.some(row => row.id === a.id))); } catch { /* storage unavailable */ }
    }
    draw();
  }
  function view(devices, sidebar = false) {
    const place = matchMedia('(max-width: 760px)').matches ? 'Home' : 'sidebar';
    const others = devices.filter((d) => !d.this).sort((a,b) => Number(!!b.anchor) - Number(!!a.anchor));
    for (const id of hosts.keys()) if (!others.some((d) => d.id === id)) hosts.delete(id);
    const sections = others.map((d) => {
      const host = hosts.get(d.id);
      const chosen = pins(d);
      const pinned = a => chosen.some(row => row.id === a.id);
      const offline = !d.online;
      const status = offline ? 'Offline' : host?.state || 'Checking…';
      const inactive = offline || status === 'Unavailable' || status === 'Checking…';
      const rows = inactive ? chosen : host?.rows || [];
      if (sidebar) return rows.filter(pinned).map((a) => a.running && a.url
        ? html`<a class="side-item side-app wraps" href="${a.url}">${a.name} · ${d.name}</a>`
        : html`<span class="side-item side-app wraps" aria-disabled="true">${a.name} · ${d.name} · ${inactive ? status : 'Stopped'}</span>`);
      return html`<section class="section" data-app-host="${d.id}">
        <h3 class="group-title">Apps on ${d.name}${d.anchor ? ' · Anchor' : ''}</h3>
        <div class="list"><div data-item class="wrap">
          <span class="grow" role="status">${status}</span>
          ${d.online ? html`<button type="button" data-act="refresh-hosted" data-id="${d.id}">Refresh</button>` : ''}
        </div>${rows.map((a) => html`<div data-item class="wrap">
          <span class="grow"><span class="row-title wraps">${a.name} · ${d.name}</span><span class="row-sub">${inactive ? status : a.version + (a.running ? ' · Running' : ' · Stopped')}</span></span>
          ${a.running && a.url ? html`<a class="btn primary" href="${a.url}" aria-label="Open ${a.name} on ${d.name}">Open</a>` : ''}
          <button type="button" data-act="pin-sidebar" data-id="${d.id}" data-app="${a.id}" aria-pressed="${pinned(a)}">${pinned(a) ? 'Unpin from ' : 'Pin to '}${place}</button>
        </div>`)}
        </div><p class="group-footer">Runs on ${d.name}. Open here with Sol, without installing another app or sharing a port.</p>
      </section>`;
    });
    return html`${sections}`;
  }
  return { refresh, toggle, view };
}
