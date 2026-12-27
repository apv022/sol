// The operator surface uses a transient owner snapshot. Do not cache routes or access material.
import { html } from '/sol.js';
import { access } from './relay.js';

const sections = [['', 'Overview'], ['services', 'Services'], ['nodes', 'Nodes'], ['gateway', 'Gateway'], ['routes', 'Tor & I2P']];
const link = id => '#/console' + (id ? '/' + id : '');
const icon = name => html`<sol-icon name="${name}"></sol-icon>`;
const rows = value => Array.isArray(value) ? value : [];

export function consolePage(tab, device, content) {
  return html`<div class="page console">
    <header class="page-head">
      <h1>Console</h1><span class="console-host">${icon('device')}<bdi>${device || 'This device'}</bdi></span>
      ${tab === 'gateway' ? html`<button class="ghost icon-btn" title="Refresh gateway" aria-label="Refresh gateway" data-gateway="refresh">${icon('refresh')}</button>` : html`<button class="ghost icon-btn" title="Refresh Console" aria-label="Refresh Console" data-hosting="refresh">${icon('refresh')}</button>`}
    </header>
    <nav class="console-nav" aria-label="Console">${sections.map(([id, label]) =>
      html`<a href="${link(id)}" aria-current="${(tab || '') === id ? 'page' : 'false'}">${label}</a>`)}</nav>
    ${content}
  </div>`;
}

function stat(count, label, glyph, tab) {
  return html`<a class="console-stat" href="${link(tab)}">${icon(glyph)}<span>${label}</span><strong>${count}</strong></a>`;
}

function entry(tab, name, detail, badge, state = '', target = name) {
  return html`<a href="${link(tab)}" data-jump="${target}" data-item data-chevron>
    <span class="grow"><strong class="row-title wraps"><bdi>${name}</bdi></strong>
    <span class="row-sub wraps">${detail}</span></span>
    <span class="console-state" data-state="${state}">${badge}</span></a>`;
}

export function overview({hosting, gateway, gateway_error: problem, onions, tunnels}) {
  const sites = rows(hosting.services), nodes = rows(hosting.hints).filter(h => h.node);
  const domains = rows(gateway?.routes), overlays = rows(hosting.routes);
  const routes = [...domains, ...overlays];
  const enabled = routes.filter(r => r.enabled).length;
  const active = routes.reduce((sum,r) => sum + (r.active || 0), 0);
  const issues = routes.filter(r => ['blocked', 'offline'].includes(r.state));
  const domainRow = r => {
    const peer = rows(gateway.peers).find(p => p.device === r.device && p.person === r.person);
    const target = r.role === 'origin' ? 'Grant to gateway' : 'HTTPS to origin';
    return entry('gateway', r.domain + r.prefix,
      [target, peer?.name || r.device, r.service, ['read','full'].includes(r.mode) ? 'Public' : '', access(r.mode)].filter(Boolean).join(' · '), r.state, r.state, r.domain);
  };
  return html`<div class="console-overview">
    ${problem ? html`<p class="card" role="alert">Gateway unavailable. ${problem} Gateway counts are excluded.</p>` : ''}
    ${hosting.issue ? html`<p class="card" role="status">${hosting.issue}</p>` : ''}
    <div class="console-stats">
      ${stat(sites.length, 'Services', 'storage', 'services')}
      ${stat(nodes.length, 'App nodes', 'grid', 'nodes')}
      ${stat(domains.length || (problem ? '—' : 0), 'HTTPS grants', 'globe', 'gateway')}
      ${stat(hosting.supported === false ? '—' : overlays.length, 'Tor & I2P', 'link', 'routes')}
    </div>
    <section class="section">
      <header class="console-heading"><h2>Routes</h2>
        <span class="console-note">${enabled} enabled · ${active} active connections</span></header>
      ${issues.length ? html`<p role="status" class="console-alert">${icon('alert')} Review ${issues.map(r => r.domain || r.id).join(', ')} below.</p>` : ''}
      <div class="list">
        ${domains.map(domainRow)}
        ${overlays.map(r => entry('routes', r.id, [r.network === 'onion' ? 'Tor onion' : 'I2P', r.service,
          r.access === 'private' ? 'Token required' : 'Public', access(r.mode)].join(' · '),r.state,r.state))}
        ${!routes.length ? html`<div data-item><span class="grow"><strong>No managed routes</strong>
          <span class="row-sub wraps">Register a website here or pair a gateway VM with a service host. New routes start paused.</span></span></div>` : ''}
        <div class="wrap gw-actions" data-item>
          <a class="btn tinted" href="#/console/gateway">${icon('globe')}HTTPS &amp; Nostr</a>
          <a class="btn tinted" href="#/console/routes">${icon('link')}Tor &amp; I2P</a>
        </div>
      </div>
      ${rows(onions).length ? html`<a href="#/console/routes" class="console-alert">${icon('alert')}${onions.length} direct public Tor ${onions.length === 1 ? 'port' : 'ports'} outside route controls</a>` : ''}
      <p class="group-footer">Local status only. Refresh for connection counts and test external access separately.</p>
    </section>
    <div class="console-columns">
      <section class="section">
        <header class="console-heading"><h2>Services</h2><a href="#/console/services">Manage</a></header>
        <div class="list">
          ${sites.map(s => {
            const count = routes.filter(r => r.role !== 'edge' && r.service === s.name && r.port === s.port).length;
            return entry('services',s.name,(s.http ? 'HTTP' : 'TCP') + ' · Port ' + s.port, count + (count === 1 ? ' route' : ' routes'));
          })}
          ${!sites.length ? html`<div data-item class="muted">Share a local port with your devices or selected contacts.</div>` : ''}
          <div data-item class="wrap"><button data-act="add-service" class="primary">${icon('plus')}Share a service</button>
            ${rows(tunnels).length ? html`<a href="#/console/services">Tunnels (${tunnels.length})</a>` : ''}</div>
        </div>
      </section>
      <section class="section">
        <header class="console-heading"><h2>App nodes</h2><a href="#/console/nodes">Manage</a></header>
        <div class="list">${nodes.length ? nodes.map(h => entry('nodes', h.app, h.service + ' · Port ' + h.node.port, h.version))
        : html`<div data-item class="muted">No installed app offers node controls. You can still register a local HTTP service.</div>`}</div>
      </section>
    </div>
    <details data-category="access-guide" class="category"><summary>${icon('lock')}<span class="grow">Sharing, hosting and publishing</span>${icon('chevron')}</summary>
      <div class="category-body">
        <p><strong>Private Share</strong> grants encrypted access to your devices and selected contacts.</p>
        <p><strong>Host</strong> a service by enabling each route separately. Keep sign-in and permissions on the service.</p>
        <p><strong>Publish</strong> · Unavailable here. Hosting never announces an address or sends a Nostr event. Choose the identity, audience and relays in your app.</p>
      </div>
    </details>
  </div>`;
}
