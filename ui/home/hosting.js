// Hosting data and private token file locations stay in this view, outside Home's cache.
import { html, raw, render } from '/sol.js';
import { overview } from './console.js';
import { access, relayNotice, relayInfo } from './relay.js';

const rows = v => Array.isArray(v) ? v : [];
const networkName = key => key === 'onion' ? 'Tor onion' : 'I2P';
const policy = r => (r.access === 'public' ? 'Public' : 'Token required') + ' · ' +
  access(r.mode);
const same = (a, b) => a && b && ['id','network','address','service','port','prefix','mode','access','limit','rate','enabled']
  .every(k => a[k] === b[k]);
const selected = yes => yes ? raw('selected') : '';
const interruptible = op => op === 'check' || op === 'node';
const disabled = yes => yes ? raw('disabled') : '';

const endpoint = r => r.mode === 'nostr' ? 'ws://' + r.address + r.prefix : r.address;

function card(r, busy, check) {
  const button = (op, title, cls = '') => html`<button type="button" class="${cls}" data-hosting="${op}" data-id="${r.id}"
    ${disabled(busy && !(interruptible(busy) && op === 'pause'))}>${title}</button>`;
  return html`<section aria-label="${r.id}" data-console-item="${r.id}" tabindex="-1" data-state="${r.state}" class="gw-route list section">
    <div data-item class="wrap"><div class="grow">
      <strong class="row-title wraps">${r.id} · ${networkName(r.network)}</strong>
      <span class="row-sub wraps">${r.service} · Port ${r.port} · ${r.prefix}</span>
    </div><span class="badge ${r.state === 'listening' ? 'tint' : ''}">${r.state}</span></div>
    <div data-item><div class="grow">
      <span class="row-title wraps">${policy(r)}</span>
      <span class="row-sub wraps">${r.active || 0} of ${r.limit} active · ${r.rate} requests/min</span>
      ${r.since ? html`<span class="row-sub wraps">${Number(r.requests || 0).toLocaleString()} completed · ${Number(r.bytes_out || 0).toLocaleString()} response bytes since <time>${r.since}</time></span>` : ''}
      <span class="row-sub wraps" role="status">${r.detail}</span>
      ${check ? html`<span class="row-sub wraps" role="status">Last local check · ${check.detail}</span>` : ''}
      ${r.address ? html`<div class="link-line"><code class="wraps">${endpoint(r)}</code>${button('copy', 'Copy', 'plain')}</div>`
        : html`<span class="row-sub wraps">Configure your router, then edit this route to add its hostname.</span>`}
      <details data-category="router-${r.id}"><summary>Router setup &amp; access</summary>
        <span class="row-sub wraps">Point your ${networkName(r.network)} service at <code>${r.socket}</code>. Keep that socket private.</span>
        <pre class="router-steps">${r.instructions}</pre>
        ${r.access === 'private' ? html`<span class="row-sub wraps">Send the token from <code>${r.token_file}</code> in the <code>X-Sol-Access</code> header. Keep it out of URLs and logs. Pause to rotate it.</span>` : ''}
        ${r.mode === 'nostr' ? relayInfo(r.access === 'private') : ''}
        <span class="row-sub wraps">Check tests the local service only. Listening means the socket is open. Test the address separately in a ${networkName(r.network)} client.</span>
      </details>
      <details data-category="events-${r.id}"><summary>Recent requests</summary>
        <span class="row-sub wraps">UTC · HTTP status · Refresh Console for the latest requests.</span>
        ${rows(r.events).length ? r.events.map(e => html`<span class="log-event row-sub"><time>${e.time}</time><code>${e.code}</code></span>`) : html`<span class="row-sub">No requests recorded</span>`}
      </details>
    </div></div>
    <div data-item class="wrap gw-actions">
      ${r.enabled ? button('pause', 'Pause') : html`${r.address ? button('resume', 'Enable', 'primary') : ''}${button('edit', 'Edit', r.address ? '' : 'primary')}`}
      ${button('check', 'Check')}
      ${!r.enabled && r.access === 'private' ? button('rotate', 'Rotate token') : ''}
      ${button('remove', 'Remove', 'danger')}
    </div>
  </section>`;
}

function nodeCard(h, result, busy) {
  const n = h.node;
  const limit = (amount, unit) => amount ? amount.toLocaleString() + ' ' + unit : 'Unspecified';
  const button = (op, label, cls = '') => html`<button type="button" data-hosting="node" data-op="${op}" data-app="${h.app}" class="${cls}" ${disabled(busy)}>${label}</button>`;
  return html`<section class="gw-route list section" data-console-item="${h.app}" tabindex="-1">
    <div data-item class="wrap"><span class="grow">
      <strong class="row-title wraps"><bdi>${h.app}</bdi> · ${h.version}</strong>
      <span class="row-sub wraps"><bdi>${h.description}</bdi></span>
      <span class="row-sub wraps"><bdi>${h.service}</bdi> · HTTP · 127.0.0.1:${n.port}</span>
    </span></div>
    <div data-item><div class="grow">
      <span class="row-title wraps" role="status">${!result ? 'Check status before starting' :
        !result.running ? 'Stopped' : result.healthy ? 'Running · Healthy' : 'Running · Health unconfirmed'}</span>
      <details data-category="node-${h.app}"><summary>App limits &amp; storage</summary>
        <span class="row-sub wraps">The app reports status and is responsible for enforcing its declared limits. Health does not prove external access.</span>
        <span class="row-sub wraps">Capacity · ${limit(n.capacity, 'clients')}<br>Storage · ${limit(n.storage_bytes, 'bytes')}<br>Bandwidth · ${limit(n.bandwidth_bytes_per_second, 'bytes/s')}</span>
        <span class="row-sub wraps">Identity volume <code>${n.identity_volume || 'Unspecified'}</code><br>Data volume <code>${n.data_volume || 'Unspecified'}</code></span>
      </details>
    </div></div>
    <div data-item class="wrap gw-actions">
      ${button('status','Status')}${button('health','Check health')}
      ${!result ? '' : result.running ? button('stop','Stop','danger') : button('start','Start','primary')}
    </div>
  </section>`;
}

function editor(dialog, sites, network, old, save) {
  const title = (old ? 'Edit ' : 'Add ') + networkName(network) + ' route';
  const suffix = network === 'onion' ? '.onion' : '.b32.i2p';
  return dialog(title, html`<form class="form host-form" autocomplete="off">
    <label>Route ID<input required name="id" pattern="[a-z][a-z0-9\\x2d]{0,23}" maxlength="24" autocapitalize="none"
      placeholder="docs-${network}" value="${old?.id || ''}" ${old ? raw('readonly') : ''}>
      <span class="row-sub">Start with a lowercase letter. Use letters, digits or hyphens.</span></label>
    ${old?.address ? html`<label>Local service<input name="service" value="${old.service}" readonly>
      <span class="row-sub wraps">Pinned to port ${old.port}. Use a new route for another service.</span></label>`
      : html`<label>Local service<select name="service" required><option value="">Choose an HTTP service</option>
      ${sites.map(s => html`<option value="${s.name}" ${selected(old?.service === s.name && old.port === s.port)}>${s.name} · Port ${s.port}</option>`)}</select></label>`}
    <label>Router hostname<input name="address" autocapitalize="none" spellcheck="false" placeholder="…${suffix}"
      value="${old?.address || ''}" ${old?.address ? raw('readonly') : ''}>
      <span class="row-sub wraps">Leave blank for setup instructions. Once saved, a hostname is fixed. Use a new route to change it.</span></label>
    <label><span data-path>Path prefix</span><input required name="prefix" value="${old?.prefix || '/'}" autocapitalize="none" spellcheck="false">
      <span class="row-sub" data-http>Use / for all paths or a prefix like /docs.</span></label>
    <label>Who can connect<select name="access">
      <option value="private">Private · Require X-Sol-Access</option>
      <option value="public" ${selected(old?.access === 'public')}>Public · Anyone with the address</option></select></label>
    <label>Requests<select name="mode"><option value="read">Read only</option>
      <option value="full" ${selected(old?.mode === 'full')}>Allow writes</option>
      <option value="nostr" ${selected(old?.mode === 'nostr')}>Nostr relay · WebSocket</option></select></label>
    <p class="flush muted" data-relay hidden></p>
    <div class="host-limits"><label>Concurrent<input name="limit" type="number" min="1" max="64" required value="${old?.limit ?? 8}"></label>
      <label>Requests/min<input name="rate" type="number" min="1" max="600" required value="${old?.rate ?? 60}"></label></div>
    <p class="flush muted">Keep sign-in on your service. Each route has its own access rules. Sol leaves your router configuration unchanged.</p>
    <p role="alert" hidden></p>
    <div class="dlg-actions"><button type="button" data-no>Cancel</button><button type="submit" class="primary">Save paused</button></div>
  </form>`, (d, close) => {
    d.querySelector('[data-no]').onclick = close;
    const form = d.querySelector('form'), submit = form.querySelector('[type=submit]');
    function hints() {
      const relay = form.elements.mode.value === 'nostr';
      form.querySelector('[data-path]').textContent = relay ? 'Exact WebSocket path' : 'Path prefix';
      form.querySelector('[data-http]').hidden = relay;
      const note = form.querySelector('[data-relay]');
      note.hidden = !relay;
      if (relay) render(note, relayNotice(form.elements.access.value === 'private'));
    }
    hints();
    form.oninput = hints;
    form.onsubmit = async e => {
      e.preventDefault();
      if (submit.disabled) return;
      submit.disabled = true;
      try {
        const f = Object.fromEntries(new FormData(form));
        const site = old?.address ? { name:old.service, port:old.port } : sites.find(s => s.name === f.service);
        await save({ id:f.id, network, address:f.address.trim(), service:f.service, prefix:f.prefix.trim(), mode:f.mode,
          access:f.access, limit:Number(f.limit), rate:Number(f.rate), confirm:f.id }, site);
        close();
      } catch (err) {
        const warning = form.querySelector('[role=alert]');
        warning.textContent = err.message;
        warning.hidden = false;
        submit.disabled = false;
      }
    };
  });
}

// Keep local router operations independent of the HTTPS gateway on the same device.
export function createHosting({ admin, draw, dialog, confirmDialog, toast, fail, copy, section = () => null }) {
  let status, error, snapshot, sheet, pending, check, seq = 0, epoch = 0;
  const results = new Map();
  const nodes = () => rows(status?.hints).filter(h => h.node);
  const routes = () => rows(status?.routes);
  const websites = () => rows(status?.services).filter(s => s.http);
  function clear() {
    seq++;
    epoch++;
    results.clear();
    status = error = snapshot = pending = check = null;
    sheet?.close();
    sheet = null;
  }
  async function refresh() {
    const now = ++seq;
    try {
      const next = section() ? {hosting:await admin.hosting('status')} : await admin.hosting('overview');
      if (now !== seq) return;
      snapshot = next;
      status = next.hosting;
      error = null;
      if (check && !routes().some(r => same(r, check))) check = null;
    } catch (err) {
      if (now !== seq) return;
      status = snapshot = null;
      error = err.message;
    }
    draw();
  }
  function view(tab = section()) {
    if (error) return html`<p role="alert" class="card">${error} Open the local Sol session and refresh.</p>`;
    if (!status) return html``;
    if (!tab) return overview(snapshot);
    const sites = websites();
    const suggestions = rows(status.hints).filter(h => !h.node);
    if (tab === 'nodes') return html`<div class="gateway hosting">
      <header class="console-heading"><h2>App nodes</h2></header>
      <p class="console-note">Start or stop a service supplied by an installed app. Starting a node never shares it.</p>
      ${nodes().length ? nodes().map(h => nodeCard(h, results.get(JSON.stringify(h)), pending))
        : html`<p class="card">No installed app offers node controls. Use <a href="#/console/services">Services</a> for an existing HTTP listener.</p>`}
      ${suggestions.length ? html`<h3 class="group-title">Service suggestions</h3>
        <p class="console-note">App descriptions only. Verify the service and port before sharing.</p>
        <div class="list">${suggestions.map(h => html`<div data-item><span class="grow wraps"><bdi>${h.app}</bdi> · <bdi>${h.service}</bdi>
        <span class="row-sub wraps"><bdi>${h.description}</bdi></span></span></div>`)}</div>` : ''}
    </div>`;
    return html`<div class="gateway hosting">
      <header class="console-heading"><h2>Tor &amp; I2P routes</h2></header>
      <p class="console-note">Connect your own router to a local HTTP service or Nostr relay. Save paused, configure the router and verify each address before enabling.</p>
      ${status.issue ? html`<p role="status" class="card">${status.issue}</p>` : ''}
      ${status.supported && sites.length ? html`<div class="console-actions">
        <button class="tinted" data-hosting="onion" ${disabled(pending)}>Add onion route</button>
        <button class="tinted" data-hosting="i2p" ${disabled(pending)}>Add I2P route</button>
      </div>` : status.supported ? html`<p class="card">First <a href="#/console/services">share a website</a> with your devices.</p>` : ''}
      ${routes().map(r => card(r, pending?.op, check?.id === r.id ? check : null))}
    </div>`;
  }
  async function apply(op, route, args, site) {
    if (pending && !(interruptible(pending.op) && op === 'pause')) return;
    const request = pending = { op };
    draw();
    try {
      if (['set','resume','rotate','remove'].includes(op)) {
        const latest = await admin.hosting('status');
        if (request !== pending) return;
        const current = rows(latest.routes).find(r => r.id === args.id);
        if (route ? !same(route, current) : current) throw new Error('Route changed. Review the current settings first.');
        if (op === 'set' && (!site || !rows(latest.services).some(s => s.http && s.name === site.name && s.port === site.port)))
          throw new Error('Website changed. Reopen the editor to review its port.');
      }
      check = null;
      const result = await admin.hosting(op, args);
      if (request !== pending) return;
      if (op === 'check') {
        if (!same(route, result)) throw new Error('Route changed. Refresh and check again.');
        check = result;
      } else toast({set:'Saved paused', resume:'Route enabled', pause:'Route paused', rotate:'Token rotated', remove:'Route removed'}[op]);
    } catch (err) {
      if (request !== pending) return;
      if (op === 'set') throw err;
      fail(err);
    } finally {
      if (pending === request) { pending = null; await refresh(); }
    }
  }
  function nodeAction(h, operation) {
    if (!h || pending || !['status','health','start','stop'].includes(operation)) return;
    const key = JSON.stringify(h), session = epoch;
    const start = operation === 'start', stop = operation === 'stop';
    async function run() {
      if (pending || session !== epoch) return;
      const request = pending = { op:'node' };
      draw();
      try {
        if (start || stop) {
          const latest = await admin.hosting('status');
          if (request !== pending) return;
          if (!rows(latest.hints).some(row => JSON.stringify(row) === key)) throw new Error('App changed. Review it again.');
        }
        const response = await admin.hosting('node', {app:h.app, operation, confirm:h.app});
        if (request === pending) results.set(key, response);
      } catch (err) {
        if (request === pending) { results.delete(key); fail(err); }
      } finally {
        if (request === pending) { pending = null; await refresh(); }
      }
    }
    if (!start && !stop) return run();
    if (!results.has(key) || start === results.get(key).running) return;
    const action = start ? 'Start' : 'Stop';
    sheet = confirmDialog({title: action + ' ' + h.app + '?', action, run, danger:stop,
      text: start ? 'Run ' + h.version + ' on 127.0.0.1:' + h.node.port + '. This does not register a service or create a grant. Remove any service registration on this port before starting.'
        : 'Revoke routes and remove the service registration before stopping. Stopping the app does not delete routes.'});
  }
  function click({ hosting: op, id, app, op:operation }) {
    if (op === 'refresh') { results.clear(); return refresh(); }
    if (op === 'node') return nodeAction(nodes().find(h => h.app === app), operation);
    if (!status) return;
    const r = routes().find(row => row.id === id);
    const session = epoch;
    if (op === 'onion' || op === 'i2p' || (op === 'edit' && r && !r.enabled)) {
      if (!status.supported || !websites().length || pending) return;
      sheet = editor(dialog, websites(), r?.network || op, r, (args, site) => {
        if (session !== epoch || pending) throw new Error('Reopen the route and try again.');
        return apply('set', r, args, site);
      });
      return;
    }
    if (!r) return;
    if (op === 'copy') return copy(endpoint(r));
    if (op === 'pause' || op === 'check') return apply(op, r, {id});
    const run = () => session === epoch && apply(op, r, {id, confirm:id});
    if (op === 'resume' && !r.enabled && r.address) {
      sheet = confirmDialog({ title:'Enable ' + id + '?', action:'Enable', run,
        text: html`<strong class="wraps">${r.address}${r.prefix}</strong><br>${r.service} · Port ${r.port} · ${policy(r)}<br>
        ${r.mode === 'nostr' ? relayNotice(r.access === 'private') : r.access === 'public' ? 'Anyone with this address can send requests without a Sol login.' : 'Clients need the X-Sol-Access token.'}
        Keep the website’s own sign-in and permissions enabled.` });
    } else if (op === 'rotate' && !r.enabled && r.access === 'private') {
      sheet = confirmDialog({ title:'Rotate token for ' + id + '?', action:'Rotate', run,
        text:'The old token stops working. Update clients from the local token file before enabling this route again.' });
    } else if (op === 'remove') {
      sheet = confirmDialog({ title:'Remove ' + id + '?', action:'Remove', run,
        text:'This deletes the local route. Remove its configuration in the external router separately. Other routes keep working.' });
    }
  }
  return { clear, refresh, view, click };
}
