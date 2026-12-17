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
  const target = system && !namesConfigured(net) ? literal(net, device) : host;
  const address = (target || host) + ':' + port;
  return { address, url: target && service.http === true && device.reachable && system ? 'http://' + address + '/' : '' };
}

export function servicePanel(device, net, directory) {
  const peer = list(net?.devices).find((d) => d.id === device.id);
  const messages = { loading: 'Loading services…', offline: 'Device offline.', off: `Solnet is off on ${device.name}.`,
    unsupported: `Update Sol on ${device.name} to list services.`, unavailable: 'Could not load services. Try again.' };
  const message = !net?.enabled ? 'Turn on Solnet below to see services.' : !peer ? 'Solnet directory unavailable.'
    : !peer.online ? 'Device offline.' : messages[directory.state];
  if (message) return html`<div data-item class="muted">${message}</div>`;
  const services = list(directory.services);
  if (!services.length) return html`<div data-item class="muted">No services registered on ${device.name}.</div>`;
  const hint = !peer.reachable ? 'Connected to Sol, but the Solnet route is unavailable.'
    : net.routing !== 'system' ? 'Browser access needs system routing on this device.'
    : !namesConfigured(net) ? 'Split DNS is unavailable. Links use private IPv6.'
    : 'If a name fails, check that your browser uses system DNS for .sol.';
  return html`<div data-item><span class="grow">Registered on ${device.name}<span class="row-sub">Apps may be stopped. ${hint}</span>
      ${net.routing === 'user' && services.some((s) => s.http) ? html`<button type="button" data-route-setup>Set up system routing</button>` : ''}</span></div>
    ${services.map((s) => {
      const link = serviceAddress(net, peer, s);
      if (!link) return '';
      return html`<div data-item class="wrap solnet-dev"><span class="grow"><span class="row-title">${link.url ? html`<a rel="noopener noreferrer" target="_blank" href="${link.url}">${s.name}</a>` : s.name} · ${s.http ? 'HTTP' : 'TCP'} ${s.port}</span>
        <span class="row-sub wraps"><code>${link.address}</code></span></span>
        ${link.url ? html`<a class="btn primary" rel="noopener noreferrer" target="_blank" href="${link.url}">Open</a>` : ''}
        <button type="button" data-copy-solnet="${link.address}">Copy address</button></div>`;
    })}`;
}
