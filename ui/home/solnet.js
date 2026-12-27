import { html, raw } from '/sol.js';

const list = (v) => Array.isArray(v) ? v : [];

const desktopDNS = net => ['systemd-resolved', 'dnsmasq'].includes(net.resolver);
const namesConfigured = net => net.resolver === 'vpn' || desktopDNS(net);

// Only the daemon's own device row supplies this address. Check its private /48
// and device suffix before using an IPv6 literal as a browser destination.
function literal(net, device) {
  const ip = device.address;
  if (!/^fd[0-9a-f:]+$/.test(ip)) return '';
  try {
    if (new URL('http://[' + ip + ']/').hostname !== '[' + ip + ']') return '';
  } catch { return ''; }
  const [left, right] = ip.split('::');
  const a = left.split(':'), b = right ? right.split(':') : [];
  const words = [...a, ...Array(8 - a.length - b.length).fill('0'), ...b];
  const suffix = words.slice(4).map((w) => w.padStart(4, '0')).join('');
  const prefix = new URL('http://[' + words.slice(0, 3).join(':') + '::]/').hostname.slice(1, -1);
  return net.prefix === prefix + '/48' && words[3] === '0' && device.host.endsWith('-' + suffix + '.sol') ? '[' + ip + ']' : '';
}

// Use only the local signed directory for the host, never a peer-supplied URL.
function serviceAddress(net, device, service) {
  const host = device?.host, port = service.port;
  if (!/^[a-z0-9][a-z0-9-]{0,45}-[a-f0-9]{16}\.sol$/.test(host) || !Number.isInteger(port) || port < 1 || port > 65535) return null;
  const system = net.routing === 'system';
  // Same isolated origin and live registration checks as user mode.
  // Never construct a fallback from the advertised host or an arbitrary URL.
  const uiPort = location.origin === 'https://home.sol' ? net.ui_port : Number(location.port);
  const local = device.reachable && service.http === true && /^[0-9a-f]{56}$/.test(service.local_site) &&
    (location.origin === 'https://home.sol' || ['localhost', '127.0.0.1'].includes(location.hostname)) && Number.isInteger(uiPort) && uiPort > 0 && uiPort <= 65535
    ? 'http://web.' + service.local_site + '.solnet.localhost:' + uiPort + '/' : '';
  const target = system && !namesConfigured(net) ? literal(net, device) : (device.alias === host.slice(0, -21) + '.sol' ? device.alias : host);
  if (system && desktopDNS(net) && device.reachable && service.http === true &&
      /^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$/.test(service.name) && /^[0-9a-f]{56}$/.test(service.local_site)) {
    const direct = 'http://' + target + ':' + port + '/';
    for (const deviceName of [target, host]) {
      const address = service.name + '.' + deviceName;
      if (service.site === 'https://' + address)
        return {address, url: service.site + '/', fallback: local, direct};
    }
    // A retired or ambiguous name must not be reconstructed in the UI.
    if (local) return {address: target + ':' + port, url: local, direct};
  }
  const address = (target || host) + ':' + port;
  if (net.routing === 'user') return { address: local || address, url: local, withoutDNS: true };
  return { address, url: target && service.http === true && device.reachable && system ? 'http://' + address + '/' : '',
    fallback: system ? local : '' };
}

// A shared port is a website, never a native app or a location choice.
export function websiteLinks(net, directories) {
  if (!net?.enabled) return [];
  const links = [];
  for (const device of list(net.devices)) {
    if (device.this || !device.online || !device.reachable) continue;
    for (const service of list(directories.get(device.id)?.services)) {
      if (!service.http || !/^[0-9a-f]{56}$/.test(service.local_site)) continue;
      const link = serviceAddress(net, device, service);
      if (link?.url) links.push({...link, name:service.name, device:device.name});
    }
  }
  return links;
}

export function servicePanel(device, net, directory) {
  const peer = list(net?.devices).find((d) => d.id === device.id);
  const messages = { loading: 'Loading services…', offline: 'Device offline.', off: `Solnet is off on ${device.name}.`,
    unsupported: `Update Sol on ${device.name} to list services.` };
  const message = !net?.enabled ? 'Turn on Solnet below to see services.' : !peer ? 'Solnet directory unavailable.'
    : !peer.online ? 'Device offline.' : messages[directory.state];
  if (!net?.enabled && !device.this) return html`<div data-item><button data-act="enable-solnet">Turn on Solnet here</button></div>`;
  if (message && !device.this) return html`<div data-item class="muted">${message}</div>`;
  if (!device.this && ['timeout', 'unavailable'].includes(directory.state)) return html`<div data-item class="wrap">
    <span class="grow"><span class="row-title">${directory.state === 'timeout' ? 'Service list timed out' : 'Could not load services'}</span>
      <span class="row-sub wraps">${device.name} is online, but Sol could not retrieve the shared port list. This check does not use .sol DNS.</span></span>
    <button type="button" data-retry-services="${device.id}">Retry services</button>
  </div>`;
  const services = list(directory.services);
  const add = directory.manage ? html`<div data-item><button class="primary" type="button" data-act="add-service" data-device="${device.id}">Share a service</button></div>` : html`<div data-item class="muted">To manage shares, use an admin device and update Sol on ${device.name}.</div>`;
  if (!services.length) return html`${add}<div data-item class="muted">No services registered on ${device.name}.</div>`;
  if (device.this) return html`${add}${services.map((s) => serviceRow(device, net, s, true, list(s.people).length ? 'My devices + contacts' : 'My devices'))}`;
  const hint = !peer.reachable ? 'Connected to Sol, but the Solnet route is unavailable.'
    : net.routing !== 'system' ? services.some((s) => s.http && s.local_site) ? 'Open without DNS uses an isolated local address. System DNS stays unchanged.' : 'No local website link is available.'
    : !namesConfigured(net) ? 'Sol could not confirm split DNS. Links use private IPv6.'
    : 'Each named site has its own address. Use the port or open without DNS if your browser cannot reach it.';
  return html`${add}<div data-item><span class="grow">Registered on ${device.name}<span class="row-sub">Apps may be stopped. ${hint} ${net.system_error || ''}</span>
      ${net.routing === 'user' && !net.system && services.some((s) => s.http && !s.local_site) ? html`<button type="button" data-route-setup>Enable system routing</button>` : ''}</span></div>
    ${services.map((s) => serviceRow(peer, net, s, directory.manage))}`;
}

export function serviceRow(device, net, s, manage, audience) {
  const local = device.this;
  const link = local ? { address: '127.0.0.1:' + s.port, url: s.http ? 'http://127.0.0.1:' + s.port + '/' : '' } : serviceAddress(net, device, s);
  if (!link) return '';
  const title = html`${s.name} · Port ${s.port} · ${s.http ? 'HTTP' : 'TCP'}`;
  return html`<div data-item class="wrap solnet-dev" data-console-item="${s.name}" tabindex="-1"><span class="grow">
    <span class="row-title wraps">${link.url ? html`<a rel="noopener noreferrer" target="_blank" href="${link.url}">${title}</a>` : title}</span>
    <span class="row-sub wraps">${device.name} · ${audience || (s.contacts ? 'My devices + contacts' : 'My devices')} · ${local && !net?.enabled ? 'Solnet off' : 'Registered'}</span>
    <span class="row-sub wraps"><code>${link.address}</code></span></span>
    ${link.url ? html`<a class="btn tinted" rel="noopener noreferrer" target="_blank" href="${link.url}">${link.withoutDNS ? 'Open without DNS' : 'Open'}</a>` : ''}
    ${link.direct ? html`<a class="btn" rel="noopener noreferrer" target="_blank" href="${link.direct}">Open on port ${s.port}</a>` : ''}
    ${link.fallback ? html`<a class="btn" rel="noopener noreferrer" target="_blank" href="${link.fallback}">Open without DNS</a>` : ''}
    ${!link.withoutDNS || link.url ? html`<button type="button" data-copy-solnet="${link.address}">Copy address</button>` : ''}
    ${manage && local && audience ? html`<button type="button" data-act="edit-service" data-id="${s.name}">Edit</button>` : ''}
    ${manage && !s.contacts ? html`<button type="button" class="danger" data-act="rm-service" data-device="${device.id}" data-id="${s.name}">Stop sharing</button>` : ''}</div>`;
}

// The browser can only copy a fixed command and request read-only checks.
// OS approval stays in the user's terminal.
export function routingControls(net, busy = false, feedback = '') {
  const active = net.routing === 'system' && net.interface === 'sol0';
  if (location.origin !== 'https://home.sol' && active && net.dns_action === 'networkmanager') {
    return html`<div data-item class="wrap"><span class="grow">NetworkManager private routing
      <span class="row-sub">Only this device’s private network and .sol names use sol0. Turning it off removes the temporary connection.</span></span>
      <button type="button" data-routing="check" ${busy ? raw('disabled') : ''}>Check route and DNS</button></div>
      ${feedback ? html`<div data-item role="status">${feedback}</div>` : ''}`;
  }
  if (location.origin === 'https://home.sol' || !net.enabled || !net.system || (net.authorization !== 'sudo' && net.dns_action !== 'sudo')) return html``;
  const command = 'sol network-setup --sudo';
  const configured = active && desktopDNS(net);
  return html`<div data-item class="wrap">
    <span class="grow">
      <span class="row-title">${configured ? 'Private DNS is configured' : 'Finish private routing in a terminal'}</span>
      <span class="row-sub wraps">Run as your regular user with your trusted Sol installation. One sudo request creates or repairs temporary sol0 and routes only your private /48 and .sol names. Starts systemd-resolved if needed. No change to startup or upstream DNS. Requires Python 3 and resolvectl.</span>
      <span class="row-sub wraps">Review with <code>sol network-setup --review</code>. Repeat after restarting Sol or the resolver. Switching off removes sol0 and its DNS settings.</span>
      <code>${command}</code>
    </span>
    <button type="button" data-copy-solnet="${command}">Copy setup command</button>
    ${active ? html`<button type="button" data-routing="check" ${busy ? raw('disabled') : ''}>Check route and DNS</button>` : ''}
  </div>
  ${feedback ? html`<div data-item role="status">${feedback}</div>` : ''}
  <div data-item><details><summary>Private names in Brave</summary>
    <p>Brave can send .sol names to Solana Name Service (SNS). To keep your settings, choose Open without DNS in Services.</p>
    <p>To use private names, search Brave Settings for “Solana Name Service”. Choose Disabled for SNS resolution if you don’t use it. This affects all .sol sites in Brave. Leave Secure DNS and HTTPS protections in place.</p>
    <p>Secure Home uses a trusted certificate for home.sol. Open localhost with ?local=1 to stay on this computer.</p>
  </details></div>`;
}

export async function requestRouting(admin, action) {
  if (action !== 'check') throw Error('Unknown routing request.');
  const net = await admin.checkRoute();
  if (net?.routing !== 'system' || net.interface !== 'sol0' || !desktopDNS(net)) {
    throw Error('Private routing is incomplete. Check the current network and DNS in Devices.');
  }
  return net;
}

// Show prerequisites even when routing cannot safely be enabled. Only
// the loopback UI and Android shell can request a routing change.
export function exitControls(net, devices, busy) {
  const ex = net?.exit;
  if (!ex) return html``;
  const active = ex.mode === 'anchor';
  const anchor = devices.find(d => d.id === ex.anchor);
  const button = (op, text, id = '') => html`<button type="button" data-exit="${op}" data-peer="${id}" ${busy ? raw('disabled') : ''}>${text}</button>`;
  const routes = list(ex.home_lan?.routes);
  const connected = active && ex.state === 'active';
  const lan = !connected ? '' : routes.length ? 'Internet and home LAN · ' + routes.join(', ')
    : 'Internet only. This Anchor has shared no private subnets with this device.';
  const choices = devices.filter(d => !d.this && d.online && d.anchor);
  return html`<section class="section"><h3 class="group-title">Internet via Anchor</h3>
    <div class="list">
      <div data-item class="wrap"><span class="grow">
        <span class="row-title" role="status">${ex.state || 'off'} ${anchor?.name || ''}</span>
        ${lan ? html`<span class="row-sub">${lan}</span>` : ''}
        <span class="row-sub">${ex.reason || (!ex.available ? ex.unavailable || 'Enable system routing and approve VPN access first.' :
          'Public IPv4, IPv6 and DNS go through the Anchor. If the connection drops, traffic stays blocked until it returns or you choose Off.')}</span>
        </span>${ex.available ? button('status','Check status') : ''}${active ? button('off','Off') : ''}</div>
      ${ex.available && !active ? choices.length ? choices.map(d => html`<div data-item class="wrap">
        <span class="grow">Includes only private subnets explicitly shared by this Anchor.</span>
        ${button('on','Route through ' + d.name,d.id)}</div>`) : html`<div data-item>Connect a paired Anchor and ask its owner to offer internet access and authorize this device.</div>` : ''}
      ${ex.serve?.anchor ? html`<div data-item>Manage this Anchor in a terminal with <code>sol anchor status</code>.</div>` : ''}
    </div></section>`;
}
