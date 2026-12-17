import { html } from '/sol.js';

const list = (v) => Array.isArray(v) ? v : [];

// Use only the local signed directory for the host, never a peer-supplied URL.
function serviceAddress(net, device, service) {
  const host = device?.host, port = service.port;
  if (!/^[a-z0-9][a-z0-9-]{0,45}-[a-f0-9]{16}\.sol$/.test(host) || !Number.isInteger(port) || port < 1 || port > 65535) return null;
  const address = host + ':' + port;
  const open = service.http === true && device.reachable && net.routing === 'system' && ['vpn', 'systemd-resolved'].includes(net.resolver);
  return { address, url: open ? 'http://' + address + '/' : '' };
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
    : net.routing !== 'system' ? 'Use sol nc or the proxy. For browser access, enable system routing below.'
    : !['vpn', 'systemd-resolved'].includes(net.resolver) ? 'Split DNS for .sol is unavailable. Check systemd-resolved or use sol nc or the proxy.'
    : 'If a name fails, check that your browser uses system DNS for .sol.';
  return html`<div data-item><span class="grow">Registered on ${device.name}<span class="row-sub">Apps may be stopped. ${hint}</span></span></div>
    ${services.map((s) => {
      const link = serviceAddress(net, peer, s);
      if (!link) return '';
      return html`<div data-item class="wrap solnet-dev"><span class="grow"><span class="row-title">${s.name} · ${s.http ? 'HTTP' : 'TCP'} ${s.port}</span>
        <span class="row-sub wraps"><code>${link.address}</code></span></span>
        ${link.url ? html`<a class="btn primary" rel="noopener noreferrer" target="_blank" href="${link.url}">Open</a>` : ''}
        <button type="button" data-copy-solnet="${link.address}">Copy address</button></div>`;
    })}`;
}
