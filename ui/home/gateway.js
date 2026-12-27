// Public routes are local to a daemon. Never persist grants in the Home cache.
import { html, raw } from '/sol.js';

const rows = v => Array.isArray(v) ? v : [];
const access = m => m === 'read' ? 'Read only' : 'Allow writes';
const identities = p => html`<span class="row-sub wraps">Person <code>${p.person}</code><br>Device <code>${p.device}</code></span>`;
const certPath = (s, domain) => s.cert_dir + '/' + domain;
const selected = yes => yes ? raw('selected') : '';
const peers = s => rows(s.peers).filter(p => p.person && p.person !== s.person && p.device && p.device !== s.device);
const services = s => rows(s.services).filter(x => x.http);
const samePolicy = (a, b) => a && b && ['domain', 'enabled', 'role', 'person', 'device', 'service', 'port', 'listen', 'mode', 'prefix'].every(k => a[k] === b[k]);
const blocked = (busy, op) => busy && !(busy === 'check' && (op === 'pause' || op === 'remove'));

function routeCard(s, r, pending, check) {
  const origin = r.role === 'origin';
  const busy = pending?.op;
  const peer = peers(s).find(p => p.person === r.person && p.device === r.device);
  const button = (op, label, cls = '') => html`<button type="button" class="${cls}" data-gateway="${op}" data-domain="${r.domain}" ${blocked(busy, op) ? raw('disabled') : ''}>${label}</button>`;
  return html`<section class="gw-route list section" aria-label="${r.domain}">
    <div data-item class="wrap">
      <span class="grow"><strong class="row-title wraps">${r.domain}${r.prefix}</strong>
        <span class="row-sub wraps">${origin ? 'Service grant' : 'HTTPS route'} · ${r.service}${origin ? ' · Port ' + r.port : ' · ' + r.listen} · ${access(r.mode)}</span>
      </span>
      <span class="badge ${r.enabled ? 'tint' : ''}">${r.enabled ? r.state || 'Enabled' : 'Paused'}</span>
    </div>
    <div data-item><div class="grow">
      <span class="row-title wraps">${origin ? 'Gateway' : 'Origin'} · <bdi>${peer?.name || 'Unknown contact'}</bdi></span>
      <span class="row-sub wraps" role="status">${r.active || 0} active${r.detail ? ' · ' + r.detail : ''}</span>
      ${check ? html`<span class="row-sub wraps" role="status">Last check · ${check.state} · ${check.detail}</span>` : ''}
      <details data-category="gw-${r.domain}"><summary>Connection details</summary>
        ${identities(r)}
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
  return html`<div class="list gw-start section">
    <div data-item><div class="grow">
      <span class="row-title wraps">Serve one website through your own Linux VM.</span>
      <span class="row-sub wraps">The VM handles HTTPS and can read traffic. Keep sign-in and permissions on the service.</span>
    </div></div>
    <div data-item class="wrap gw-actions">
      <button type="button" class="tinted" data-gateway="origin" ${disabled}>Grant a service</button>
      ${s.linux ? html`<button type="button" class="tinted" data-gateway="edge" ${disabled}>Add HTTPS route</button>` : html`<span class="row-sub wraps">Add the HTTPS route on Linux.</span>`}
    </div>
  </div>
  <details class="category" data-category="gw-setup"><summary><sol-icon name="globe"></sol-icon><span class="grow">Setup &amp; safety</span><sol-icon name="chevron"></sol-icon></summary>
    <div class="category-body">
      <ol>
        <li>Give the VM a separate Sol identity. Add it in <a href="#/people">People</a>. Keep it outside your personal device list.</li>
        <li>On the origin, register a <a href="#/sharing">website in Sharing</a>. Leave contact sharing off. Grant one service to the VM.</li>
        <li>Point your domain’s A or AAAA record at the VM’s public IP and allow the HTTPS port. Put <code>fullchain.pem</code> and <code>privkey.pem</code> in <code>${certPath(s, 'your.domain')}</code> on the VM. Add the matching route with the same service, domain, path and access.</li>
        <li>Enable both sides, then check the route and test from another network. Sol changes no DNS records or firewall rules. Pause to edit, or revoke at the origin to cut access.</li>
      </ol>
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
    return dialog(title, html`<p>${pair ? 'First, add the other Sol identity as a contact in People. Use a separate identity for the VM.' : 'Register a local website in Sharing first. Choose Website (HTTP) and keep contact sharing off.'}</p>
      <div class="dlg-actions"><a class="btn primary" href="${pair ? '#/people' : '#/sharing'}">${pair ? 'Open People' : 'Open Sharing'}</a></div>`, (d, close) => { d.querySelector('a').onclick = close; });
  }
  return dialog(title, html`<form class="form gw-form" autocomplete="off">
    <p class="flush muted">${origin ? 'As a manager on this device, allow one gateway to serve this website.' : 'On the Linux VM, match the grant on the origin. Each domain needs its own certificate.'}</p>
    <label>Domain<input name="domain" required value="${old?.domain || ''}" placeholder="code.example.org" autocapitalize="none" spellcheck="false" maxlength="253" ${old ? raw('readonly') : ''}></label>
    <label>${origin ? 'Gateway' : 'Origin'} device<select name="contact" required>
      <option value="">Choose a contact’s device</option>
      ${contacts.map((p, i) => html`<option value="${i}" ${selected(p.person === old?.person && p.device === old?.device)}>${p.name} · ${p.device.slice(-10)}</option>`)}
    </select><span class="row-sub wraps" data-ids></span></label>
    ${origin ? html`<label>Local website<select name="service" required><option value="">Choose a website</option>${websites.map(x => html`<option value="${x.name}" ${selected(x.name === old?.service && x.port === old?.port)}>${x.name} · Port ${x.port}</option>`)}</select></label>`
    : html`<label>Service name on origin<input name="service" value="${old?.service || ''}" required maxlength="32" autocapitalize="none" placeholder="code"></label>
      <label>HTTPS listen address<input name="listen" required value="${old?.listen || ':443'}" spellcheck="false"><span class="row-sub wraps">Use 127.0.0.1:8443 for a local test. Install fullchain.pem and privkey.pem in <code data-cert></code>.</span></label>`}
    <label>Path prefix<input name="prefix" required value="${old?.prefix || '/'}" autocapitalize="none" spellcheck="false"><span class="row-sub wraps">/ covers the entire website. For a subpath, use /public without a trailing slash.</span></label>
    <label>Access<select name="mode"><option value="read">Read only · Includes Git clone</option><option value="full" ${selected(old?.mode === 'full')}>Allow writes · Includes Git push</option></select></label>
    <p class="flush muted">Saved paused. Enabling both sides allows public requests without a Sol login.</p>
    <p role="alert" hidden></p>
    <div class="dlg-actions"><button type="button" data-no>Cancel</button><button type="submit" class="primary">Save paused</button></div>
  </form>`, (d, close) => {
    const form = d.querySelector('form'), fields = form.elements, button = form.querySelector('[type=submit]');
    d.querySelector('[data-no]').onclick = close;
    const contact = () => contacts[fields.contact.value];
    function hints() {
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
        await save({ role, domain, peer: contact().person, device: contact().device, service: fields.service.value.trim(),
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
export function createGateway({ admin, draw, dialog, confirmDialog, toast, fail, pageHead }) {
  let status, error, pending, sheet, check, seq = 0;
  const routes = () => rows(status?.routes);
  function clear() {
    seq++;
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
      check = null;
      error = err.message;
    }
    draw();
  }
  function view() {
    const reload = html`<button class="ghost icon-btn" aria-label="Refresh gateway" data-gateway="refresh"><sol-icon name="refresh"></sol-icon></button>`;
    return html`<div class="page gateway">${pageHead('Public Gateway', reload, '#/settings/hosting')}
      ${error ? html`<p role="alert" class="card">${error} Check the local Sol session and refresh.</p>` : ''}
      ${status ? html`
        ${overview(status, pending)}
        <h3 class="group-title">On this device</h3>
        ${routes().length ? routes().map(r => routeCard(status, r, pending, check?.domain === r.domain ? check : null))
          : html`<div class="list"><div data-item class="muted">No routes or grants yet</div></div>`}
      ` : ''}
    </div>`;
  }
  async function apply(op, route) {
    if (blocked(pending?.op, op)) return;
    const domain = route.domain;
    const request = pending = { op, domain };
    draw();
    try {
      if (op === 'resume') {
        const latest = await admin.gateway('status');
        if (pending !== request) return;
        const current = rows(latest.routes).find(x => x.domain === domain);
        if (!samePolicy(current, route))
          throw new Error('Route changed. Review the current settings before enabling.');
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
    const r = routes().find(x => x.domain === domain);
    if (op === 'origin' || (op === 'edge' && status.linux) || (op === 'edit' && r && !r.enabled)) {
      sheet = editor(status, r?.role || op, r, dialog, async args => {
        if (!r && routes().some(x => x.domain === args.domain)) throw new Error('This domain already has a route. Edit the existing route instead.');
        await admin.gateway('set', args);
        check = null;
        toast('Saved paused on this device');
        await refresh();
      });
      return;
    }
    if (!r) return;
    if (op === 'check' || op === 'pause') return apply(op, r);
    const origin = r.role === 'origin';
    if (op === 'resume' && !r.enabled) {
      const target = origin ? r.service + ' on port ' + r.port : r.service + ' via ' + r.listen;
      sheet = confirmDialog({
        title: origin ? 'Enable service grant?' : 'Enable HTTPS route?',
        text: html`<strong>${domain}${r.prefix}</strong> · ${target} · ${access(r.mode)}${identities(r)}<br>Anyone can request this path when both sides are enabled. The gateway can read requests and credentials. The service must enforce its own permissions.`,
        action: 'Enable', run: () => apply(op, r),
      });
    } else if (op === 'remove') {
      const action = origin ? 'Revoke' : 'Remove';
      sheet = confirmDialog({
        title: action + ' ' + domain + '?', action,
        text: 'This stops requests and deletes the local ' + (origin ? 'grant' : 'route') + '. Remove the matching configuration on the other device separately.',
        run: () => apply(op, r),
      });
    }
  }
  return { clear, refresh, view, click };
}
