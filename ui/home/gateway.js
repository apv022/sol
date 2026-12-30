// Public routes are local to a daemon. Never persist grants in the Home cache.
import { html, raw, render } from '/sol.js';
import { access, isRelay, relayNotice, relayInfo, copyNewToken } from './relay.js';

const rows = v => Array.isArray(v) ? v : [];

const identities = p => html`<span class="row-sub wraps">Person <code>${p.person}</code><br>Device <code>${p.device}</code></span>`;
const certPath = (s, domain) => s.cert_dir + '/' + domain;
const selected = yes => yes ? raw('selected') : '';
const peers = s => rows(s.peers).filter(p => p.person && p.person !== s.person && p.device && p.device !== s.device);
const services = s => rows(s.services).filter(x => x.http);
const samePolicy = (a, b) => a && b && ['domain', 'enabled', 'role', 'person', 'device', 'service', 'port', 'listen', 'mode', 'access_hash', 'prefix'].every(k => a[k] === b[k]);
const blocked = (busy, op) => busy && !(busy === 'check' && (op === 'pause' || op === 'remove'));

// Only the edge knows the listening port. An origin grant cannot infer an external port.
function edgeURL(r) {
  const port = r.listen?.split(':').pop();
  return (isRelay(r.mode) ? 'wss://' : 'https://') + r.domain + (port && port !== '443' ? ':' + port : '') + r.prefix;
}

const routeState = r => r.enabled ? r.state || 'unknown' : 'paused';
const stateTitle = r => ({ready:'Ready', paused:'Paused', blocked:'Blocked', offline:'Offline'})[routeState(r)] || 'Unknown';
const endpoint = r => r.role === 'edge' ? edgeURL(r) : r.domain + r.prefix;
const destination = r => r.role === 'origin' ? r.service + ' · Port ' + r.port : r.service + ' · Listen ' + r.listen;

function summary(routes) {
  const ready = routes.filter(r => routeState(r) === 'ready').length;
  const paused = routes.filter(r => !r.enabled).length;
  const stats = [
    [ready, 'Ready'],
    [routes.length - ready - paused, 'Need attention'],
    [paused, 'Paused'],
    [routes.reduce((n,r) => n + (r.active || 0), 0), 'Active connections'],
  ];
  return html`<div class="gw-stats section" aria-label="Gateway status on this device">
    ${stats.map(([n,label]) => html`<div class="gw-stat"><strong>${n}</strong><span>${label}</span></div>`)}
  </div>`;
}

function routeCard(s, r, pending, check) {
  const origin = r.role === 'origin';
  const busy = pending?.op;
  const peer = peers(s).find(p => p.person === r.person && p.device === r.device);
  const button = (op, label, cls = '') => html`<button type="button" class="${cls}" data-gateway="${op}" data-domain="${r.domain}" ${blocked(busy, op) ? raw('disabled') : ''}>${label}</button>`;
  return html`<section class="gw-route list section" data-console-item="${r.domain}" tabindex="-1" data-state="${routeState(r)}" aria-label="${r.domain}">
    <div data-item class="wrap">
      <span class="grow"><strong class="row-title wraps">${endpoint(r)}</strong>
        <span class="row-sub wraps">${isRelay(r.mode) ? 'WSS · Exact path' : 'HTTPS · Path prefix'} · ${access(r.mode)}</span>
      </span>
      <span class="badge ${routeState(r) === 'ready' ? 'tint' : ''}">${stateTitle(r)}</span>
    </div>
    <div data-item><div class="grow">
      <span class="row-title wraps">${destination(r)} · ${origin ? 'To gateway' : 'From origin'} <bdi>${peer?.name || 'Unknown contact'}</bdi></span>
      <span class="row-sub wraps" role="status">${r.active || 0} active · ${r.detail || (r.enabled ? 'Check the route before use' : 'No traffic accepted on this device')}</span>
      ${check ? html`<span class="row-sub wraps" role="status">Last check · ${check.state} · ${check.detail}</span>` : ''}
      <details data-category="gw-${r.domain}"><summary>Connection details</summary>
        ${identities(r)}
        <span class="row-sub wraps">${origin ? 'Check tests the local service and contact session.' : 'Check tests the TLS configuration and matching grant.'} Verify public DNS and access separately from another network.</span>
        ${!origin ? button('url', isRelay(r.mode) ? 'Copy WSS address' : 'Copy HTTPS address', 'plain') : ''}
        ${isRelay(r.mode) ? relayInfo(r.mode === 'nostr-private') : ''}
        ${r.mode === 'nostr-private' ? html`<span class="row-sub wraps">Use this digest on both sides. Pause both routes to replace it.</span>
          <div class="link-line"><code>sha256:${r.access_hash}</code>${button('digest', 'Copy digest', 'plain')}</div>` : ''}
        ${origin ? '' : html`<span class="row-sub wraps">TLS directory <code>${certPath(s, r.domain)}</code></span>`}
        <span class="row-sub wraps">Inspect locally with <code>sol gateway check --domain ${r.domain}</code></span>
      </details>
    </div></div>
    <div data-item class="wrap gw-actions">
      ${r.enabled ? button('pause', 'Pause') : button('resume', 'Enable', 'primary')}
      ${r.enabled ? button('check', busy === 'check' && pending.domain === r.domain ? 'Checking…' : 'Check') : button('edit', 'Edit')}
      ${button('remove', origin ? 'Revoke' : 'Remove', 'danger')}
    </div>
  </section>`;
}

function overview(s, busy) {
  const disabled = busy ? raw('disabled') : '';
  return html`${summary(rows(s.routes))}
  <h2 class="group-title">HTTPS &amp; Nostr relay</h2>
  <p class="group-footer">For a Nostr relay, choose private or public WSS in the service grant and the matching HTTPS route.</p>
  <div class="list gw-start section">
    <div data-item class="wrap gw-toolbar gw-actions">
      <div class="grow">
        <strong class="row-title wraps">Origin · Service host</strong>
        <span class="row-sub wraps">Grant one service to a separate gateway identity. ${services(s).length} registered HTTP ${services(s).length === 1 ? 'service' : 'services'}.</span>
      </div>
      <button type="button" class="tinted" data-gateway="origin" ${disabled}>Grant a service</button>
    </div>
    <div data-item class="wrap gw-toolbar gw-actions">
      <div class="grow">
        <strong class="row-title wraps">Edge · Public gateway</strong>
        <span class="row-sub wraps">Match a grant on the Linux VM. The VM terminates TLS and can read requests and credentials.</span>
      </div>
      ${s.linux ? html`<button type="button" class="tinted" data-gateway="edge" ${disabled}>Add HTTPS route</button>` : html`<span class="row-sub wraps">Add the HTTPS route on Linux.</span>`}
    </div>
  </div>
  <details class="category gw-setup" data-category="gw-setup"><summary><sol-icon name="globe"></sol-icon><span class="grow">DNS, certificates &amp; setup</span><sol-icon name="chevron"></sol-icon></summary>
    <div class="category-body">
      <ol>
        <li>Give the VM a separate Sol identity. Add it in <a href="#/people">People</a>. Keep it outside your personal device list.</li>
        <li>On the origin, register a <a href="#/console/services">Website (HTTP) in Services</a>. Leave contact sharing off. Grant one service to the VM.</li>
        <li>Point your domain’s A or AAAA record at the VM’s public IP and allow the HTTPS port. Put <code>fullchain.pem</code> and <code>privkey.pem</code> in <code>${certPath(s, 'your.domain')}</code> on the VM. Add the matching route with the same service, domain, path and access. For a private Nostr relay, match the token digest too.</li>
        <li>Enable both sides, then check the route and test from another network. Sol changes no DNS records or firewall rules. Pause to edit, or revoke at the origin to cut access.</li>
      </ol>
      <p>Keep sign-in and permissions on the upstream service. For Tor or I2P without public DNS, use <a href="#/console/routes">overlay routes</a>.</p>
      <strong>This device</strong>${identities(s)}
      <span class="row-sub wraps">In a terminal, run <code>sol gateway status</code>.</span>
    </div>
  </details>`;
}

function editor(s, role, old, dialog, save) {
  const origin = role === 'origin', contacts = peers(s), websites = services(s);
  const title = old ? 'Edit ' + old.domain : origin ? 'Grant a service' : 'Add HTTPS route';
  if (!contacts.length || (origin && !websites.length)) {
    const pair = !contacts.length;
    return dialog(title, html`<p>${pair ? 'First, add the other Sol identity as a contact in People. Use a separate identity for the VM.' : 'Register a local Website (HTTP) in Services first. Choose Website (HTTP) and keep contact sharing off.'}</p>
      <div class="dlg-actions"><a class="btn primary" href="${pair ? '#/people' : '#/console/services'}">${pair ? 'Open People' : 'Open Services'}</a></div>`, (d, close) => { d.querySelector('a').onclick = close; });
  }
  return dialog(title, html`<form class="form gw-form" autocomplete="off">
    <p class="flush muted">${origin ? 'As a manager on this device, allow one gateway to serve this HTTP service.' : 'On the Linux VM, match the grant on the origin. Each domain needs its own certificate.'}</p>
    <label>Domain<input name="domain" required value="${old?.domain || ''}" placeholder="code.example.org" autocapitalize="none" spellcheck="false" maxlength="253" ${old ? raw('readonly') : ''}>
      ${old ? html`<span class="row-sub wraps">To change the domain, create a new grant and HTTPS route on both devices. Test the new domain before retiring the old one.</span>` : ''}</label>
    <label>${origin ? 'Gateway' : 'Origin'} device<select name="contact" required>
      <option value="">Choose a contact’s device</option>
      ${contacts.map((p, i) => html`<option value="${i}" ${selected(p.person === old?.person && p.device === old?.device)}>${p.name} · ${p.device.slice(-10)}</option>`)}
    </select><span class="row-sub wraps" data-ids></span></label>
    ${origin ? html`<label>Local service<select name="service" required><option value="">Choose a service</option>${websites.map(x => html`<option value="${x.name}" ${selected(x.name === old?.service && x.port === old?.port)}>${x.name} · Port ${x.port}</option>`)}</select></label>`
    : html`<label>Service name on origin<input name="service" value="${old?.service || ''}" required maxlength="32" autocapitalize="none" placeholder="code"></label>
      <label>HTTPS listen address<input name="listen" required value="${old?.listen || ':443'}" spellcheck="false"><span class="row-sub wraps">Use 127.0.0.1:8443 for a local test. Install fullchain.pem and privkey.pem in <code data-cert></code>.</span></label>`}
    <label>Access<select name="mode"><option value="read">Read only · Includes Git clone</option>
      <option value="full" ${selected(old?.mode === 'full')}>Allow writes · Includes Git push</option>
      <option value="nostr-private" ${selected(old?.mode === 'nostr-private')}>Nostr relay · Private WSS</option>
      <option value="nostr-public" ${selected(old?.mode === 'nostr-public')}>Nostr relay · Public WSS</option></select></label>
    <label><span data-path>Path prefix</span><input name="prefix" required value="${old?.prefix || '/'}" autocapitalize="none" spellcheck="false">
      <span class="row-sub wraps" data-http>/ covers the entire website. For a subpath, use /public without a trailing slash.</span></label>
    <div data-private hidden>
      <label>Token digest<input name="digest" pattern="sha256:[a-f0-9]{64}" placeholder="sha256:…" autocomplete="off" autocapitalize="none" spellcheck="false"
        value="${old?.access_hash ? 'sha256:' + old.access_hash : ''}"></label>
      <span class="row-sub wraps">Paste the matching digest from Connection details. Never paste a client token here. Generate a new token only once, on the origin.</span>
      ${origin ? html`<button type="button" class="tinted" data-token>Generate &amp; copy new token</button>
        <span class="row-sub wraps" data-result role="status">Clipboard history and sync may expose this token. Use a trusted device. Save the client token securely before copying the digest.</span>` : ''}
    </div>
    <p class="flush muted" data-warning></p>
    <p role="alert" hidden></p>
    <div class="dlg-actions"><button type="button" data-no>Cancel</button><button type="submit" class="primary">Save paused</button></div>
  </form>`, (d, close) => {
    const form = d.querySelector('form'), fields = form.elements, button = form.querySelector('[type=submit]');
    d.querySelector('[data-no]').onclick = close;
    const contact = () => contacts[fields.contact.value];
    const digest = fields.digest;
    const generate = form.querySelector('[data-token]');
    if (generate) generate.onclick = async e => {
      if (!e.isTrusted || generate.disabled || fields.mode.value !== 'nostr-private') return;
      generate.disabled = button.disabled = fields.mode.disabled = digest.disabled = true;
      const result = form.querySelector('[data-result]');
      try {
        digest.value = await copyNewToken(value => navigator.clipboard.writeText(value));
        result.textContent = 'Client token copied once. Save it securely and clear clipboard history. Only its digest will be saved here. Match it on the gateway.';
      } catch {
        result.textContent = 'Copy failed. Use local HTTPS or localhost and allow clipboard access, then try again. The digest has not changed.';
      } finally {
        generate.disabled = button.disabled = fields.mode.disabled = digest.disabled = false;
      }
    };
    function hints() {
      const mode = fields.mode.value, relay = isRelay(mode), restricted = mode === 'nostr-private';
      form.querySelector('[data-path]').textContent = relay ? 'Exact WebSocket path' : 'Path prefix';
      form.querySelector('[data-http]').hidden = relay;
      form.querySelector('[data-private]').hidden = !restricted;
      digest.disabled = !restricted;
      digest.required = restricted;
      const warning = form.querySelector('[data-warning]');
      if (relay) render(warning, html`Saved paused. ${relayNotice(restricted)}`);
      else warning.textContent = 'Saved paused. Enabling both sides allows public requests without a Sol login.';
      const pID = contact()?.person;
      if (origin) {
        websites.forEach((site, i) => {
          const disabled = rows(site.people).includes(pID);
          const option = fields.service.options[i + 1];
          option.disabled = disabled;
          option.textContent = site.name + ' · Port ' + site.port + (disabled ? ' · Already shared directly' : '');
          if (disabled && option.selected) fields.service.value = '';
        });
      }
      const p = contact();
      form.querySelector('[data-ids]').textContent = p ? 'Person ' + p.person + ' · Device ' + p.device : '';
      const name = fields.domain.value.trim().toLowerCase();
      if (!origin) form.querySelector('[data-cert]').textContent = certPath(s, /^[a-z0-9.-]+$/.test(name) ? name : 'your.domain');
    }
    hints();
    form.oninput = hints;
    form.onsubmit = async ev => {
      ev.preventDefault();
      if (button.disabled || !contact()) return;
      button.disabled = true;
      const domain = fields.domain.value.trim().toLowerCase();
      try {
        const restricted = fields.mode.value === 'nostr-private';
        if (restricted && !/^sha256:[a-f0-9]{64}$/.test(digest.value)) throw new Error('Use the sha256: digest from the origin, never the client token.');
        await save({ role, ...(restricted ? {access_hash: digest.value.slice(7)} : {}), domain, peer: contact().person, device: contact().device, service: fields.service.value.trim(),
          mode: fields.mode.value, prefix: fields.prefix.value.trim(), ...(origin ? {} : {listen: fields.listen.value.trim()}), confirm: domain });
        close();
      } catch (err) {
        const warning = form.querySelector('[role=alert]');
        warning.textContent = err.message; warning.hidden = false; button.disabled = false;
      }
    };
  });
}

// Pause and revoke always remain available on a broken or disconnected route.
export function createGateway({ admin, draw, dialog, confirmDialog, toast, fail, pageHead, copy, embedded = false }) {
  let status, error, pending, sheet, check, seq = 0, epoch = 0;
  const routes = () => rows(status?.routes);
  function clear() {
    seq++;
    epoch++;
    status = error = pending = check = null;
    sheet?.close();
    sheet = null;
  }
  async function refresh() {
    const now = ++seq;
    try {
      const result = await admin.gateway('status');
      if (now !== seq) return;
      if (check && !rows(result.routes).some(r => samePolicy(r, check) && r.state === check.previous)) check = null;
      status = result;
      error = null;
    } catch (err) {
      if (now !== seq) return;
      status = check = null;
      error = err.message;
    }
    draw();
  }
  function group(role, title) {
    const entries = routes().filter(r => r.role === role);
    return html`<section class="gw-group" data-role="${role}">
      <h3 class="group-title">${title} · ${entries.length}</h3>
      ${entries.length ? entries.map(r => routeCard(status, r, pending, check?.domain === r.domain ? check : null)) :
        html`<div class="list section"><div data-item class="muted">${role === 'origin' ? 'No services granted from this device' : 'No public listeners on this device'}</div></div>`}
    </section>`;
  }
  function view(opts = {}) {
    const inline = opts.embedded ?? embedded;
    const reload = html`<button type="button" class="ghost icon-btn" aria-label="Refresh gateway" data-gateway="refresh"><sol-icon name="refresh"></sol-icon></button>`;
    return html`<div class="${inline ? '' : 'page '}gateway gw-dashboard">
      ${inline ? '' :
        pageHead('Public Gateway', reload, '#/console')}
      ${error ? html`<p role="alert" class="card">${error} Check the local Sol session and refresh.</p>` : ''}
      ${status ? html`
        ${overview(status, pending)}
        <div class="gw-groups">
          ${group('origin', 'Origin grants')}
          ${group('edge', 'Edge routes')}
        </div>
      ` : ''}
    </div>`;
  }
  async function apply(op, route) {
    if (blocked(pending?.op, op)) return;
    const domain = route.domain;
    const request = pending = { op, domain };
    draw();
    try {
      if (op === 'resume' || op === 'remove') {
        const latest = await admin.gateway('status');
        if (pending !== request) return;
        const current = rows(latest.routes).find(x => x.domain === domain);
        if (!samePolicy(current, route))
          throw new Error('Route changed. Review the current settings before continuing.');
      }
      check = null;
      const result = await admin.gateway(op, { domain });
      if (pending !== request) return;
      if (op === 'check') {
        if (result?.domain !== domain) throw new Error('Cannot verify that route. Refresh and try again.');
        check = { ...result, previous: route.state };
      } else toast(op === 'remove' ? 'Removed from this device' : op === 'pause' ? 'Paused on this device' : 'Enabled on this device');
    } catch (err) { if (pending === request) fail(err); }
    finally {
      if (pending === request) { pending = null; await refresh(); }
    }
  }
  function click({ gateway: op, domain }) {
    if (op === 'refresh') return refresh();
    if (!status || blocked(pending?.op, op)) return;
    const session = epoch;
    const r = routes().find(x => x.domain === domain);
    if (op === 'origin' || (op === 'edge' && status.linux) || (op === 'edit' && r && !r.enabled)) {
      const snapshot = status;
      sheet = editor(snapshot, r?.role || op, r, dialog, async args => {
        if (session !== epoch) return;
        if (!r && routes().some(x => x.domain === args.domain)) throw new Error('This domain already has a route. Edit the existing route instead.');
        const latest = await admin.gateway('status');
        if (session !== epoch) return;
        const current = rows(latest.routes).find(x => x.domain === args.domain);
        if (r ? !samePolicy(current, r) : current) throw new Error('Route changed. Refresh and review the current settings.');
        if (args.role === 'origin') {
          const was = services(snapshot).find(x => x.name === args.service);
          if (!was || !services(latest).some(x => x.name === was.name && x.port === was.port))
            throw new Error('Service changed. Reopen the editor to review its port.');
        }
        await admin.gateway('set', args);
        if (session !== epoch) return;
        check = null;
        toast('Saved paused on this device');
        await refresh();
      });
      return;
    }
    if (!r) return;
    if (op === 'url' && r.role === 'edge') return copy(edgeURL(r));
    if (op === 'digest' && r.mode === 'nostr-private') return copy('sha256:' + r.access_hash);
    if (op === 'check' || op === 'pause') return apply(op, r);
    const origin = r.role === 'origin';
    if (op === 'resume' && !r.enabled) {
      const target = origin ? r.service + ' on port ' + r.port : r.service + ' via ' + r.listen;
      sheet = confirmDialog({
        title: origin ? 'Enable service grant?' : 'Enable HTTPS route?',
        text: html`<strong class="wraps">${endpoint(r)}</strong> · ${target} · ${access(r.mode)}${identities(r)}<br>${isRelay(r.mode) ? relayNotice(r.mode === 'nostr-private') : 'Anyone can request this path when both sides are enabled.'} The gateway can read requests and credentials. The service must enforce its own permissions.`,
        action: 'Enable', run: () => session === epoch && apply(op, r),
      });
    } else if (op === 'remove') {
      const action = origin ? 'Revoke' : 'Remove';
      sheet = confirmDialog({
        title: action + ' ' + domain + '?', action,
        text: html`<strong class="wraps">${endpoint(r)}</strong> · ${destination(r)} · ${access(r.mode)}<br>This stops requests and deletes the local ${origin ? 'grant' : 'route'}. Remove the matching configuration on the other device separately.`,
        run: () => session === epoch && apply(op, r),
      });
    }
  }
  return { clear, refresh, view, click };
}
