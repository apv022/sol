import { html } from '/sol.js';

const list = (v) => Array.isArray(v) ? v : [];

const namesConfigured = (net) => ['vpn', 'systemd-resolved'].includes(net.resolver);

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
  const target = system && !namesConfigured(net) ? literal(net, device) : (device.alias === host.slice(0, -21) + '.sol' ? device.alias : host);
  if (system && net.resolver === 'systemd-resolved' && device.reachable && service.http === true &&
      /^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$/.test(service.name) && /^[0-9a-f]{56}$/.test(service.local_site)) {
    const address = service.name + '.' + target;
    return {address, url: 'http://' + address + '/'};
  }
  const address = (target || host) + ':' + port;
  if (net.routing === 'user' && device.reachable && service.http === true && /^[0-9a-f]{56}$/.test(service.local_site) && ['localhost', '127.0.0.1'].includes(location.hostname) && location.port) {
    return { address, url: 'http://web.' + service.local_site + '.solnet.localhost:' + location.port + '/' };
  }
  return { address, url: target && service.http === true && device.reachable && system ? 'http://' + address + '/' : '' };
}

export function servicePanel(device, net, directory) {
  const peer = list(net?.devices).find((d) => d.id === device.id);
  const messages = { loading: 'Loading services…', offline: 'Device offline.', off: `Solnet is off on ${device.name}.`,
    unsupported: `Update Sol on ${device.name} to list services.`, unavailable: 'Could not load services. Try again.' };
  const message = !net?.enabled ? 'Turn on Solnet below to see services.' : !peer ? 'Solnet directory unavailable.'
    : !peer.online ? 'Device offline.' : messages[directory.state];
  if (!net?.enabled && !device.this) return html`<div data-item><button data-act="enable-solnet">Turn on Solnet here</button></div>`;
  if (message && !device.this) return html`<div data-item class="muted">${message}</div>`;
  const services = list(directory.services);
  const add = directory.manage ? html`<div data-item><button class="primary" type="button" data-act="add-service" data-device="${device.id}">Share a service</button></div>` : html`<div data-item class="muted">To manage shares, use an admin device and update Sol on ${device.name}.</div>`;
  if (!services.length) return html`${add}<div data-item class="muted">No services registered on ${device.name}.</div>`;
  if (device.this) return html`${add}${services.map((s) => serviceRow(device, net, s, true, list(s.people).length ? 'My devices + contacts' : 'My devices'))}`;
  const hint = !peer.reachable ? 'Connected to Sol, but the Solnet route is unavailable.'
    : net.routing !== 'system' ? services.some((s) => s.local_site) ? 'Open here without changing network settings.' : 'Enable system routing to open websites.'
    : !namesConfigured(net) ? 'Sol could not confirm split DNS. Links use private IPv6.'
    : 'If a name fails, check that your browser uses system DNS for .sol.';
  return html`${add}<div data-item><span class="grow">Registered on ${device.name}<span class="row-sub">Apps may be stopped. ${hint} ${net.system_error || ''}</span>
      ${net.routing === 'user' && services.some((s) => s.http && !s.local_site) ? html`<button type="button" data-route-setup>Enable system routing</button>` : ''}</span></div>
    ${services.map((s) => serviceRow(peer, net, s, directory.manage))}`;
}

export function serviceRow(device, net, s, manage, audience) {
  const local = device.this;
  const link = local ? { address: '127.0.0.1:' + s.port, url: s.http ? 'http://127.0.0.1:' + s.port + '/' : '' } : serviceAddress(net, device, s);
  if (!link) return '';
  const title = html`${s.name} · Port ${s.port} · ${s.http ? 'HTTP' : 'TCP'}`;
  return html`<div data-item class="wrap solnet-dev"><span class="grow">
    <span class="row-title wraps">${link.url ? html`<a rel="noopener noreferrer" target="_blank" href="${link.url}">${title}</a>` : title}</span>
    <span class="row-sub wraps">${device.name} · ${audience || (s.contacts ? 'My devices + contacts' : 'My devices')} · ${local && !net?.enabled ? 'Solnet off' : 'Registered'}</span>
    <span class="row-sub wraps"><code>${link.address}</code></span></span>
    ${link.url ? html`<a class="btn tinted" rel="noopener noreferrer" target="_blank" href="${link.url}">Open</a>` : ''}
    <button type="button" data-copy-solnet="${link.address}">Copy address</button>
    ${manage && !s.contacts ? html`<button type="button" class="danger" data-act="rm-service" data-device="${device.id}" data-id="${s.name}">Stop sharing</button>` : ''}</div>`;
}
