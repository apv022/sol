import { html, raw } from '/sol.js';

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
  // Same isolated origin and live registration checks as user mode.
  // Never construct a fallback from the advertised host or an arbitrary URL.
  const local = device.reachable && service.http === true && /^[0-9a-f]{56}$/.test(service.local_site) &&
    ['localhost', '127.0.0.1'].includes(location.hostname) && location.port
    ? 'http://web.' + service.local_site + '.solnet.localhost:' + location.port + '/' : '';
  const target = system && !namesConfigured(net) ? literal(net, device) : (device.alias === host.slice(0, -21) + '.sol' ? device.alias : host);
  if (system && net.resolver === 'systemd-resolved' && device.reachable && service.http === true &&
      /^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$/.test(service.name) && /^[0-9a-f]{56}$/.test(service.local_site)) {
    const address = service.name + '.' + target;
    return {address, url: 'http://' + address + '/', fallback: local};
  }
  const address = (target || host) + ':' + port;
  if (net.routing === 'user') return { address, url: local };
  return { address, url: target && service.http === true && device.reachable && system ? 'http://' + address + '/' : '',
    fallback: system ? local : '' };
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
    : 'If the browser intercepts .sol, choose Open without DNS for a private connection through this device.';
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
    ${link.fallback ? html`<a class="btn" rel="noopener noreferrer" target="_blank" href="${link.fallback}">Open without DNS</a>` : ''}
    <button type="button" data-copy-solnet="${link.address}">Copy address</button>
    ${manage && !s.contacts ? html`<button type="button" class="danger" data-act="rm-service" data-device="${device.id}" data-id="${s.name}">Stop sharing</button>` : ''}</div>`;
}

// Only Linux offers this broker. The browser never collects credentials.
export function routingControls(net, busy = false, feedback = '') {
  const grant = net.enabled && net.system && net.routing === 'user' && net.authorization;
  const dns = net.routing === 'system' && net.interface === 'sol0' && net.dns_action;
  const disabled = busy ? raw('disabled') : '';
  const button = (action, label) => html`<button type="button" class="primary" data-routing="${action}" ${disabled}>${label}</button>`;
  return html`${grant === 'polkit' ? html`<div data-item class="wrap"><span class="grow">Allow this signed Linux installation to manage network routes (CAP_NET_ADMIN). Sol makes the executable private to you and restarts after approval. Confirm in your desktop’s permission dialog.</span>${button('authorize', 'Authorize system routing')}</div>` : ''}
    ${grant === 'terminal' ? html`<div data-item class="wrap"><span class="grow">Graphical authorization needs a desktop polkit agent, pkexec and setfattr. For your trusted personal install, run <code>chmod 700 "$(command -v sol)" &amp;&amp; sudo setcap cap_net_admin=ep "$(command -v sol)" &amp;&amp; sol restart</code></span></div>` : ''}
    ${dns === 'start' || dns === 'apply' ? html`<div data-item class="wrap"><span class="grow">${dns === 'start' ? 'Start systemd-resolved if inactive. This does not enable it at boot.' : 'Reapply split DNS after a resolver restart and check system lookup.'} Only .sol names use the Sol resolver. Your normal DNS settings stay in place.</span>${button(dns, dns === 'start' ? 'Start resolver and apply .sol DNS' : 'Apply .sol DNS')}</div>` : ''}
    ${dns === 'terminal' ? html`<div data-item>Without a desktop authorization agent, start the resolver with <code>sudo systemctl start systemd-resolved</code> and refresh Devices.</div>` : ''}
    ${dns === 'missing' ? html`<div data-item>systemd-resolved or resolvectl is missing. Use Open without DNS in Services or install your distribution’s systemd-resolved tools and refresh Devices.</div>` : ''}
    ${net.routing === 'system' && net.interface === 'sol0' ? html`<div data-item><details><summary>Private names in Brave</summary>
      <p>Brave can send .sol names to Solana Name Service (SNS). To keep your settings, choose Open without DNS in Services.</p>
      <p>To use private names, search Brave Settings for “Solana Name Service”. Choose Disabled for SNS resolution if you don’t use it. This affects all .sol sites in Brave. Leave Secure DNS and HTTPS protections in place.</p>
      <p>After verifying system DNS, try a private service name in a new tab. If your browser uses a different resolver, use Open without DNS. Home opens on localhost to protect your admin session.</p>
    </details></div>` : ''}
    ${feedback ? html`<div data-item role="status">${feedback}</div>` : ''}`;
}

export async function requestRouting(admin, action, wait = () => new Promise(resolve => setTimeout(resolve, 1000))) {
  if (action === 'authorize') {
    const result = await admin.authorizeRouting();
    if (!result?.restarting || !result.pid) throw Error('Sol did not confirm authorization.');
    let restarted = false;
    for (let n = 0; n < 40; n++) {
      await wait();
      let st;
      try { st = await admin.status(); } catch { continue; }
      if (!st.pid || st.pid === result.pid) continue;
      if (st.solnet?.routing !== 'system') throw Error(st.solnet?.system_error || 'System routing did not start.');
      restarted = true;
      break;
    }
    if (!restarted) throw Error('Sol did not return after authorization.');
  } else if (action === 'start' || action === 'apply') {
    await admin.repairSplit(action === 'start');
  } else throw Error('Unknown routing request.');
  const net = await admin.checkRoute();
  if (net?.routing !== 'system' || net.interface !== 'sol0') throw Error('Could not verify the private route.');
  return net;
}
