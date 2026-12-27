// Tests for the Sol app's pure helpers and the admin client's request shapes (stub fetch).
import { test, assert } from '../../kit/testing.js';
import { createAdmin, AdminError, followAdmin } from '../admin.js';
import { greeting, greetingFor, clockText, msToNextMinute, relTime, minutesLeft, bytes, appIconSpec, parseRoute, toMs, hueOf, WALLPAPERS, wallpaperOf, dashboardWallpaper, wallpaperFileError, accentChoice, storageView, isAndroidApp, agentScopes, agentCommand, AGENT_NAME_RE, callText, REDACTED, solnetCommands, SOLNET_PROXY_PORT } from '../util.js';

const at = (h, m = 0) => new Date(2026, 10, 19, h, m, 0, 0);

test('greeting follows the time of day', () => {
  assert.equal(greeting(at(6)), 'Good morning');
  assert.equal(greeting(at(12)), 'Good afternoon');
  assert.equal(greeting(at(18)), 'Good evening');
  assert.equal(greeting(at(23)), 'Hello');
  assert.equal(greeting(at(3)), 'Hello');
});

test('greeting uses the first name only', () => {
  assert.equal(greetingFor('Alice Lindqvist', at(8)), 'Good morning, Alice');
  assert.equal(greetingFor('', at(8)), 'Good morning');
});

test('clock drops the AM/PM marker and ticks on the minute', () => {
  assert.ok(!/[AP]M/i.test(clockText(at(14, 5), 'en-US')));
  assert.equal(clockText(at(14, 5), 'en-US'), '2:05');
  assert.equal(msToNextMinute(new Date(2026, 0, 1, 0, 0, 59, 500)), 500);
});

test('relative time and expiry', () => {
  const now = Date.now();
  assert.equal(relTime(now / 1000 - 5, now), 'just now');
  assert.equal(relTime(now / 1000 - 300, now), '5 minutes ago');
  assert.equal(relTime(now / 1000 - 7200, now), '2 hours ago');
  assert.equal(relTime(0, now), 'never');
  assert.equal(minutesLeft(now / 1000 + 600, now), 10);
  assert.equal(minutesLeft(now / 1000 - 5, now), 0);
  assert.equal(toMs('2026-01-01T00:00:00Z'), Date.parse('2026-01-01T00:00:00Z'));
});

test('bytes', () => {
  assert.equal(bytes(512), '512 B');
  assert.equal(bytes(14_200_000_000), '14 GB');
  assert.equal(bytes(1_500_000), '1.5 MB');
});

test('app icons: safe manifest image, known glyph, or generated from the id', () => {
  const glyphs = { folder: 1, grid: 1, edit: 1 };
  assert.equal(appIconSpec({ id: 'x', icon: 'data:image/png;base64,AAAA' }, glyphs).kind, 'img');
  assert.equal(appIconSpec({ id: 'x', icon: 'https://evil.example/i.png' }, glyphs).kind, 'glyph');
  assert.equal(appIconSpec({ id: 'x', icon: '//evil.example/i.png' }, glyphs).kind, 'glyph');
  assert.equal(appIconSpec({ id: 'x', icon: 'edit' }, glyphs).glyph, 'edit');
  assert.equal(appIconSpec({ id: 'files' }, glyphs).glyph, 'folder');
  assert.equal(appIconSpec({ id: 'zzz', name: 'zed' }, glyphs).glyph, '');
  assert.equal(appIconSpec({ id: 'zzz', name: 'zed' }, glyphs).letter, 'Z');
  assert.equal(appIconSpec({ id: 'x', name: 'Ex', icon: 'icon.svg' }, glyphs).glyph, '', 'a file name is not a glyph');
  assert.equal(appIconSpec({ id: 'x', name: 'Ex', icon: '/app-icons/x?v=1' }, glyphs).letter, 'E', 'the tile to fall back to');
  assert.equal(appIconSpec({ id: 'zzz' }, glyphs).hue, hueOf('zzz'));
});

test('routes', () => {
  assert.deepEqual(parseRoute(''), { name: 'home', id: null });
  assert.deepEqual(parseRoute('#/people'), { name: 'people', id: null });
  assert.deepEqual(parseRoute('#/people/bob%20x'), { name: 'people', id: 'bob x' });
  assert.deepEqual(parseRoute('#/apps'), { name: 'apps', id: null });
  assert.deepEqual(parseRoute('#/nope'), { name: 'home', id: null });
  assert.deepEqual(parseRoute('#/people/100%'), { name: 'people', id: '100%' }); // not an escape: taken as it is
});

// ---- admin client ----

function stub(responses = {}) {
  const calls = [];
  const fetch = async (url, init) => {
    calls.push({ url, ...init, body: init.body ? JSON.parse(init.body) : undefined });
    const r = responses[init.method + ' ' + url] || { status: 200, body: {} };
    return { ok: r.status >= 200 && r.status < 300, status: r.status, statusText: 'x', text: async () => JSON.stringify(r.body) };
  };
  return { calls, fetch };
}

test('admin requests: method, path, cookie credentials, JSON body', async () => {
  const s = stub();
  const a = createAdmin({ fetch: s.fetch });
  await a.status();
  await a.renamePerson('bob 1', 'Bobby');
  await a.unpair('bob');
  await a.updateDevice('d1', { anchor: true });
  await a.invite(true);
  await a.pair('sol://pair?x');
  await a.addService({ name: 'blog', port: 8080, http: true, people: ['carol'] });
  await a.openTunnel({ person: 'bob', service: 'jellyfin' });
  await a.approve('i1');
  await a.deny('i2');
  await a.dismiss('i3');
  await a.clearInbox();
  await a.themeSettings({ density: 'compact' });
  await a.revokeAgent('claude-laptop');
  await a.removeApp('music');
  await a.removeDevice('d1');
  await a.removeDevice('d1', true);
  const got = s.calls.map((c) => `${c.method} ${c.url}`);
  assert.deepEqual(got, [
    'GET /admin/v1/status', 'PATCH /admin/v1/people/bob%201', 'DELETE /admin/v1/people/bob', 'PATCH /admin/v1/devices/d1',
    'POST /admin/v1/invite', 'POST /admin/v1/pair', 'POST /admin/v1/services', 'POST /admin/v1/tunnels',
    'POST /admin/v1/inbox/i1/approve', 'POST /admin/v1/inbox/i2/deny', 'POST /admin/v1/inbox/i3/dismiss', 'POST /admin/v1/inbox/clear', 'POST /admin/v1/theme/settings', 'POST /admin/v1/agents/claude-laptop/revoke',
    'POST /admin/v1/apps/music/remove', 'DELETE /admin/v1/devices/d1', 'DELETE /admin/v1/devices/d1?force=1',
  ]);
  assert.ok(s.calls.every((c) => c.credentials === 'same-origin'));
  assert.deepEqual(s.calls[1].body, { petname: 'Bobby' });
  assert.deepEqual(s.calls[4].body, { join: true, anonymous: false });
  assert.deepEqual(s.calls[5].body, { link: 'sol://pair?x' });
  assert.deepEqual(s.calls[7].body, { person: 'bob', service: 'jellyfin' });
  assert.equal(s.calls[0].body, undefined);
});

test('admin requests: Solnet goes through the sol.solnet.set action', async () => {
  const s = stub();
  const a = createAdmin({ fetch: s.fetch });
  await a.setSolnet(true);
  await a.setSolnet(false);
  await a.setSolnetProxy(1055);
  await a.setSolnetProxy(0);
  await a.setSolnetSystem(true);
  await a.setSolnetSystem(false);
  assert.ok(s.calls.every((c) => `${c.method} ${c.url}` === 'POST /admin/v1/actions/call'));
  assert.deepEqual(s.calls[0].body, { action: 'sol.solnet.set', args: { state: 'on' } });
  assert.deepEqual(s.calls[1].body, { action: 'sol.solnet.set', args: { state: 'off' } });
  assert.deepEqual(s.calls[2].body, { action: 'sol.solnet.set', args: { proxy: 1055 } });
  assert.deepEqual(s.calls[3].body, { action: 'sol.solnet.set', args: { proxy: 0 } });
  assert.deepEqual(s.calls[4].body, { action: 'sol.solnet.set', args: { system: 'on' } });
  assert.deepEqual(s.calls[5].body, { action: 'sol.solnet.set', args: { system: 'off' } });
});

test('solnetCommands: ssh through sol nc, curl through the proxy only when it is on', () => {
  const c = solnetCommands('laptop-0123abcd.sol', '127.0.0.1:1055');
  assert.equal(c.ssh, "ssh -o ProxyCommand='sol nc %h %p' laptop-0123abcd.sol");
  assert.equal(c.curl, 'curl --socks5-hostname 127.0.0.1:1055 http://laptop-0123abcd.sol:PORT/');
  assert.equal(solnetCommands('x.sol', '').curl, '');
  assert.equal(SOLNET_PROXY_PORT, 1055);
});

test('admin requests: transports and per-person privacy', async () => {
  const s = stub();
  const a = createAdmin({ fetch: s.fetch });
  await a.transports();
  await a.setTransport('wg', false);
  await a.setAnonymous('bob 1', true);
  await a.invite(false, true);
  assert.deepEqual(s.calls.map((c) => `${c.method} ${c.url}`), [
    'GET /admin/v1/transports', 'POST /admin/v1/transports/wg', 'PATCH /admin/v1/people/bob%201', 'POST /admin/v1/invite',
  ]);
  assert.deepEqual(s.calls[1].body, { enabled: false });
  assert.deepEqual(s.calls[2].body, { anonymous: true });
  assert.deepEqual(s.calls[3].body, { join: false, anonymous: true });
});

test('a 401 calls onUnauthorized and throws', async () => {
  const s = stub({ 'GET /admin/v1/people': { status: 401, body: { error: { code: 'unauthorized', message: 'No session' } } } });
  let n = 0;
  const a = createAdmin({ fetch: s.fetch, onUnauthorized: () => n++ });
  await assert.rejects(a.people(), (e) => e instanceof AdminError && e.status === 401 && e.code === 'unauthorized');
  assert.equal(n, 1);
});

test('errors carry the API error code and message; offline is status 0', async () => {
  const s = stub({ 'POST /admin/v1/pair': { status: 400, body: { error: { code: 'invalid_link', message: 'That link expired' } } } });
  const a = createAdmin({ fetch: s.fetch });
  await assert.rejects(a.pair('x'), (e) => e.code === 'invalid_link' && e.message === 'That link expired');
  const off = createAdmin({ fetch: async () => { throw new Error('down'); } });
  await assert.rejects(off.status(), (e) => e.status === 0 && e.code === 'unavailable');
});

test('events subscribes to /events and parses each typed event', () => {
  const made = [];
  class FakeES { constructor(url, opt) { this.url = url; this.opt = opt; this.l = {}; made.push(this); } addEventListener(t, f) { this.l[t] = f; } }
  const a = createAdmin({ EventSource: FakeES });
  const seen = [];
  a.events((t, d) => seen.push([t, d]));
  assert.equal(made[0].url, '/admin/v1/events');
  made[0].l.person({ data: '{"id":"bob"}' });
  made[0].l.inbox({ data: '' });
  made[0].l.solnet_exit({ data: '"active"' });
  assert.deepEqual(seen, [['person', { id: 'bob' }], ['inbox', null], ['solnet_exit', 'active']]);
});

test('network changes rearm one event stream and terminal failure cannot revive a closed session', () => {
  const made = [], timers = [];
  let allowed = true, snapshots = 0, errors = 0;
  const admin = { events(_, handlers) {
    const src = { ...handlers, readyState:0, close() { this.readyState = 2; } };
    made.push(src);
    return src;
  } };
  const sub = followAdmin(admin, () => {}, {
    allowed: () => allowed, refresh: () => snapshots++, lost: () => errors++,
  }, fn => timers.push(fn));
  made[0].onOpen();
  made[0].onError();
  assert.equal(timers.length,0);
  made[0].onOpen();
  assert.equal(snapshots,1);
  sub.networkChanged();
  assert.equal(made[0].readyState,2);
  made[0].onError();
  assert.equal(errors,1);
  made[1].onOpen();
  assert.equal(snapshots,2);
  made[1].close();
  made[1].onError();
  timers.shift()();
  assert.equal(made.length,3);
  made[2].onOpen();
  assert.equal(snapshots,3);
  made[2].close();
  made[2].onError();
  allowed = false;
  timers.shift()();
  assert.equal(made.length,3);
  sub.close();
  allowed = true;
  sub.networkChanged();
  assert.equal(made.length,3);
});

// ---- wallpapers, accent, storage, agents ----

const ID = '0123456789abcdef';

test('dashboard wallpaper waits for the theme, not the image catalog', () => {
  assert.equal(dashboardWallpaper(null), null);
  assert.equal(dashboardWallpaper({}), null);
  assert.deepEqual(dashboardWallpaper({ settings: {} }), { name: 'dusk', id: '' });
  assert.deepEqual(dashboardWallpaper({ settings: { wallpaper: 'custom:' + ID } }), { name: 'custom', id: ID });
  assert.deepEqual(dashboardWallpaper({ settings: { wallpaper: 'ember' } }), { name: 'ember', id: '' });
});

test('only the new collection is offered, with compatibility for all original choices', () => {
  assert.deepEqual(WALLPAPERS, ['solstice', 'orbit', 'canopy', 'courtyard']);
  for (const name of [...WALLPAPERS, 'dusk', 'aurora', 'ember', 'slate']) {
    assert.deepEqual(dashboardWallpaper({settings:{wallpaper:name}}), {name,id:''});
  }
});

test('wallpaperOf: built-ins, custom images and fallbacks', () => {
  assert.deepEqual(wallpaperOf('ember'), { name: 'ember', id: '' });
  assert.deepEqual(wallpaperOf(undefined), { name: 'dusk', id: '' });
  assert.deepEqual(wallpaperOf('nope'), { name: 'dusk', id: '' });
  assert.deepEqual(wallpaperOf('custom:' + ID), { name: 'custom', id: ID });
  assert.deepEqual(wallpaperOf('custom:' + ID, [{ id: ID }]), { name: 'custom', id: ID });
  assert.deepEqual(wallpaperOf('custom:' + ID, []), { name: 'dusk', id: '' }, 'a deleted image falls back');
  assert.deepEqual(wallpaperOf('custom:../x'), { name: 'dusk', id: '' });
});

test('wallpaperFileError: type and size', () => {
  assert.equal(wallpaperFileError({ type: 'image/png', size: 1000 }), '');
  assert.equal(wallpaperFileError({ type: 'image/webp', size: 15 * 1024 * 1024 }), '');
  assert.ok(wallpaperFileError({ type: 'image/gif', size: 10 }));
  assert.ok(wallpaperFileError({ type: 'image/jpeg', size: 15 * 1024 * 1024 + 1 }));
  assert.ok(wallpaperFileError(null));
});

test('accentChoice: swatch, default and custom colours', () => {
  const sw = ['#E8A100', '#FF6B4A', '#0A84FF'];
  assert.deepEqual(accentChoice('', sw), { kind: 'swatch', value: '' });
  assert.deepEqual(accentChoice('#e8a100', sw), { kind: 'swatch', value: '' });
  assert.deepEqual(accentChoice('#0a84ff', sw), { kind: 'swatch', value: '#0A84FF' });
  assert.deepEqual(accentChoice('#123abc', sw), { kind: 'custom', value: '#123abc' });
  assert.deepEqual(accentChoice('#abc', sw), { kind: 'custom', value: '#E8A100' }, 'a short form the picker cannot show');
});

test('storageView: the Sol folder and the free room, not the disk', () => {
  assert.equal(storageView(null), null);
  assert.deepEqual(storageView({ used: 2_400_000_000, free: 49_800_000_000, total: 64_000_000_000, measured: true }), { value: '2.4 GB', sub: '50 GB free on this device' });
  assert.equal(storageView({ used: 0, free: 5000, total: 9000, measured: false }).value, '…');
  assert.equal(storageView({ used: 5, total: 9 }).sub, '', 'an older daemon says nothing about free room');
});

test('isAndroidApp: a flag or a method on window.SolAndroid', () => {
  assert.equal(isAndroidApp({}), false);
  assert.equal(isAndroidApp({ SolAndroid: { isApp: true } }), true);
  assert.equal(isAndroidApp({ SolAndroid: { isApp: () => true } }), true);
  assert.equal(isAndroidApp({ SolAndroid: { isApp: () => false } }), false);
  assert.equal(isAndroidApp({ SolAndroid: { isApp() { throw new Error('x'); } } }), false);
});

test('agentScopes: everything, whole apps, single actions', () => {
  assert.deepEqual(agentScopes({ all: true, apps: ['files'] }), ['*']);
  assert.deepEqual(agentScopes({ apps: ['notes', 'files'] }), ['files.*', 'notes.*']);
  assert.deepEqual(agentScopes({ apps: ['files'], actions: ['files.list', 'notes.read', 'notes.read'] }), ['files.*', 'notes.read']);
  assert.deepEqual(agentScopes({}), []);
  assert.ok(AGENT_NAME_RE.test('claude-laptop') && !AGENT_NAME_RE.test('Bad Name') && !AGENT_NAME_RE.test('-x'));
});

test('agentCommand quotes what needs it', () => {
  assert.deepEqual(agentCommand('bot', './bot.key'), { here: 'sol do --as-agent bot <app>.<action>', elsewhere: 'SOL_AGENT_KEY=./bot.key sol do <app>.<action>' });
  assert.equal(agentCommand('b', "/tmp/it's here.key").elsewhere, "SOL_AGENT_KEY='/tmp/it'\\''s here.key' sol do <app>.<action>");
});

test('admin: wallpaper upload is the raw file with its type; agent key and sign-in shapes', async () => {
  const calls = [];
  const fetch = async (url, init) => { calls.push({ url, ...init }); return { ok: true, status: 200, statusText: 'ok', text: async () => '{}' }; };
  const a = createAdmin({ fetch });
  const file = new Blob(['x'], { type: 'image/png' });
  await a.addWallpaper(file);
  await a.removeWallpaper(ID);
  await a.newAgent({ name: 'bot', scopes: ['files.*'], days: 30 });
  await a.signIn();
  await a.actions();
  assert.deepEqual(calls.map((c) => `${c.method} ${c.url}`), [
    'POST /admin/v1/wallpapers', `DELETE /admin/v1/wallpapers/${ID}`, 'POST /admin/v1/agents/new', 'POST /_sol/signin', 'GET /admin/v1/actions',
  ]);
  assert.equal(calls[0].body, file);
  assert.equal(calls[0].headers['Content-Type'], 'image/png');
  assert.deepEqual(JSON.parse(calls[2].body), { name: 'bot', scopes: ['files.*'], days: 30 });
  assert.equal(calls[3].body, undefined);
});

test('callText shows an approval\'s call with secret values redacted', () => {
  assert.equal(callText({ action: 'vault.unlock', args: { user: 'al', password: REDACTED } }), 'vault.unlock user: "al", password: ••••');
  assert.equal(callText({ action: 'files.delete' }), 'files.delete');
  assert.equal(callText({ action: 'vault.unlock', args: REDACTED }), 'vault.unlock ••••');
  assert.equal(callText({ action: 'a.b', args: { t: 'x'.repeat(50) } }, 20).length, 20);
  assert.equal(callText(null), '');
});

test('manual updates contact nothing until check and install only the offered record', async () => {
  const s = stub(), a = createAdmin({fetch:s.fetch});
  assert.equal(s.calls.length, 0);
  await a.checkLatest();
  assert.equal(s.calls.length, 1);
  assert.equal(s.calls[0].url, '/admin/v1/updates/check');
  await a.installLatest('sol', 'record');
  assert.equal(s.calls[1].url, '/admin/v1/updates/install');
  assert.deepEqual(s.calls[1].body, {ID:'sol', Offer:'record'});
});

import { solLogo, syncFavicon } from '../brand.js';

test('Sol marks inherit the existing tint in either scheme or with a custom accent', async () => {
  const frame = document.createElement('iframe');
  await new Promise((resolve) => {
    frame.onload = resolve;
    frame.srcdoc = '<link rel="stylesheet" href="../../kit/tokens.css">' +
      '<link rel="stylesheet" href="../home.css">' +
      '<link id="sol-favicon" rel="icon" href="../icon.svg">' +
      solLogo('brand-sun') + solLogo('locked-logo');
    document.body.append(frame);
  });
  try {
    const doc = frame.contentDocument, root = doc.documentElement;
    const fills = () => Array.from(doc.querySelectorAll('circle:last-child'), (p) => frame.contentWindow.getComputedStyle(p).fill);
    const check = (color) => {
      syncFavicon(doc);
      assert.equal(doc.querySelectorAll('link[rel=icon]').length, 1);
      const url = doc.getElementById('sol-favicon').href;
      assert.ok(url.startsWith('data:image/svg+xml,'));
      const svg = new DOMParser().parseFromString(decodeURIComponent(url.split(',')[1]), 'image/svg+xml').documentElement;
      assert.equal(svg.getAttribute('viewBox'), '0 0 256 256');
      assert.equal(svg.getAttribute('width'), '256');
      assert.equal(svg.getAttribute('height'), '256');
      assert.equal(svg.children.length, 2);
      const [ring, dot] = svg.children;
      for (const c of [ring, dot]) {
        assert.equal(c.localName, 'circle');
        assert.equal(c.getAttribute('cx'), '128');
        assert.equal(c.getAttribute('cy'), '128');
      }
      assert.equal(ring.getAttribute('stroke'), color);
      assert.equal(ring.getAttribute('fill'), 'none');
      assert.equal(ring.getAttribute('stroke-width'), '12');
      assert.equal(ring.getAttribute('r'), '82');
      assert.equal(dot.getAttribute('fill'), color);
      assert.equal(dot.getAttribute('r'), '16');
    };
    root.dataset.theme = 'light'; check('#E8A100');
    assert.deepEqual(fills(), ['rgb(232, 161, 0)', 'rgb(232, 161, 0)']);
    root.dataset.theme = 'dark'; check('#FFB524');
    assert.deepEqual(fills(), ['rgb(255, 181, 36)', 'rgb(255, 181, 36)']);
    root.style.setProperty('--tint', '#DC143C'); check('#DC143C');
    assert.deepEqual(fills(), ['rgb(220, 20, 60)', 'rgb(220, 20, 60)']);
    root.dataset.theme = 'light';
    assert.deepEqual(fills(), ['rgb(220, 20, 60)', 'rgb(220, 20, 60)']);
    check('#DC143C');
    for (const c of ['#abc', '#abcd', '#12345678']) {
      root.style.setProperty('--tint', c); check(c.toUpperCase());
    }
    for (const c of ['#12345', '#1234567', 'url(https://invalid.example/)', 'initial']) {
      root.style.setProperty('--tint', c); check('#E8AF43');
    }
    root.style.removeProperty('--tint'); check('#E8A100');
  } finally { frame.remove(); }
});

import { websiteLinks, servicePanel } from '../solnet.js';
import { render } from '/sol.js';

test('Devices → Services opens only verified HTTP addresses on routed desktop and phone', () => {
  const peer = { id: 'd', name: 'Homelab', host: 'homelab-0123456789abcdef.sol', online: true, reachable: true };
  const net = { enabled: true, devices: [peer], routing: 'system' };
  const svc = { name: 'studio', port: 3690, http: true, url: 'https://untrusted.invalid/' };
  const box = document.createElement('div');
  const paint = (state = 'ready', services = [svc]) => render(box, servicePanel(peer, net, { state, services }));
  for (const [width, resolver] of [[390, 'vpn'], [1280, 'systemd-resolved']]) {
    box.style.width = width + 'px';
    net.resolver = resolver;
    paint();
    assert.equal(box.querySelector('a').href, 'http://' + peer.host + ':3690/');
    assert.equal(box.querySelector('button').dataset.copySolnet, peer.host + ':3690');
  }
  for (const state of ['off', 'unsupported', 'loading', 'unavailable']) {
    paint(state);
    assert.equal(box.querySelector('a'), null);
    assert.ok(box.textContent.trim());
  }
  paint('ready', []);
  assert.ok(box.textContent.includes('No services'));
  peer.online = false;
  paint();
  assert.ok(box.textContent.includes('offline'));
  peer.online = true;
  for (const patch of [{ http: false }, { port: 0 }, { port: '80/evil' }]) {
    paint('ready', [{ ...svc, ...patch }]);
    assert.equal(box.querySelector('a'), null);
  }
  peer.reachable = false;
  paint();
  assert.equal(box.querySelector('a'), null);
  peer.reachable = true;
  net.resolver = 'not set';
  paint();
  assert.equal(box.querySelector('a'), null);
  peer.address = 'fd12:3456:789a:0:123:4567:89ab:cdef';
  net.prefix = 'fd12:3456:789a::/48';
  paint();
  assert.equal(box.querySelector('.row-title a').href, 'http://[' + peer.address + ']:3690/');
  peer.address = 'fd12:3456:789a:0:123:4567:89ab:abcd';
  paint();
  assert.equal(box.querySelector('a'), null);
  net.routing = 'user';
  net.resolver = 'vpn';
  paint();
  assert.equal(box.querySelector('a'), null);
  assert.ok(box.querySelector('[data-route-setup]'));
  peer.host = 'evil.invalid/#';
  paint();
  assert.equal(box.querySelector('[data-copy-solnet]'), null);
});

test('service directory failure offers a retry without implying a .sol DNS failure', () => {
  const peer = { id: 'dev', name: 'Homelab', online: true, reachable: false };
  const net = { enabled: true, devices: [peer], routing: 'user' };
  const box = document.createElement('div');
  render(box, servicePanel(peer, net, { state: 'unavailable' }));
  assert.equal(box.querySelector('[data-retry-services]').dataset.retryServices, 'dev');
  assert.ok(box.textContent.includes('does not use .sol DNS'));
  assert.equal(box.querySelector('[data-route-setup]'), null);
  assert.equal(box.querySelector('a'), null);
  render(box, servicePanel(peer, net, { state: 'timeout' }));
  assert.ok(box.textContent.includes('Service list timed out'));
  assert.equal(box.querySelector('[data-retry-services]').dataset.retryServices, 'dev');
  peer.online = false;
  render(box, servicePanel(peer, net, { state: 'unavailable' }));
  assert.equal(box.querySelector('[data-retry-services]'), null);
  assert.ok(box.textContent.includes('Device offline'));
});

test('Services uses a signed short alias, a private default and a guarded remove button', () => {
  const peer = { id: 'dev', name: 'Homelab', host: 'homelab-0123456789abcdef.sol', alias: 'homelab.sol', online: true, reachable: true };
  const net = { enabled: true, devices: [peer], routing: 'system', resolver: 'vpn' };
  const svc = { name: 'git', port: 3690, http: true };
  const box = document.createElement('div');
  const paint = () => render(box, servicePanel(peer, net, { state: 'ready', manage: true, services: [svc] }));
  paint();
  assert.equal(box.querySelector('a').href, 'http://homelab.sol:3690/');
  assert.equal(box.querySelector('[data-act="add-service"]').dataset.device, 'dev');
  assert.equal(box.querySelector('[data-act="rm-service"]').dataset.device, 'dev');
  assert.ok(box.textContent.includes('My devices'));
  net.resolver = 'systemd-resolved';
  svc.local_site = 'a'.repeat(56);
  svc.site = 'https://git.homelab.sol';
  paint();
  assert.equal(box.querySelector('a').href, 'https://git.homelab.sol/');
  const dirs = new Map([['dev',{services:[svc]}]]);
  assert.equal(websiteLinks(net,dirs)[0].url,'https://git.homelab.sol/');
  assert.ok(box.querySelector('a[href="http://homelab.sol:3690/"]'));
  svc.site = 'http://git.homelab.sol';
  assert.ok(websiteLinks(net,dirs)[0].url.includes('.solnet.localhost:'));
  svc.site = 'https://false.example';
  assert.ok(websiteLinks(net,dirs)[0].url.includes('.solnet.localhost:'));
  svc.site = 'https://git.homelab.sol';
  assert.equal(websiteLinks(net,dirs)[0].url,'https://git.homelab.sol/');
  assert.equal(websiteLinks({...net,enabled:false},dirs).length,0);
  const fallback = () => [...box.querySelectorAll('a')].find(a => a.textContent === 'Open without DNS');
  assert.equal(fallback().href, 'http://web.' + svc.local_site + '.solnet.localhost:' + location.port + '/');
  for (const invalid of ['x.invalid', '', 'a'.repeat(57)]) {
    svc.local_site = invalid;
    paint();
    assert.ok(!fallback());
  }
  svc.local_site = 'a'.repeat(56);
  peer.reachable = false;
  paint();
  assert.ok(!fallback());
  peer.reachable = true;
  net.resolver = 'vpn';
  svc.contacts = true;
  peer.alias = 'wrong.sol';
  paint();
  assert.equal(box.querySelector('a').href, 'http://' + peer.host + ':3690/');
  assert.equal(box.querySelector('[data-act="rm-service"]'), null);
  net.routing = 'user';
  net.system = true;
  net.system_error = 'Split DNS unavailable';
  paint();
  const local = 'http://web.' + svc.local_site + '.solnet.localhost:' + location.port + '/';
  assert.equal(fallback().href, local);
  assert.equal(websiteLinks(net,dirs)[0].url, local);
  assert.equal(box.querySelector('[data-copy-solnet]').dataset.copySolnet, local);
  assert.equal(box.querySelector('[data-route-setup]'), null);
  svc.local_site = 'x.invalid';
  paint();
  assert.equal(box.querySelector('a'), null);
});


test('app directory reads signed offers and submits the reviewed publisher and sequence', async () => {
  const s = stub(), a = createAdmin({fetch:s.fetch});
  await a.availableApps();
  await a.installReviewedApp('git', 'issuer', 19);
  assert.equal(s.calls[0].url, '/admin/v1/channels/apps');
  assert.equal(s.calls[1].url, '/admin/v1/channels/apps/git/install');
  assert.deepEqual(s.calls[1].body, {channel: 'issuer', seq: 19});
  await a.followAppChannel('sol://channel?fixture=1');
  assert.equal(s.calls[2].url, '/admin/v1/channels');
  assert.deepEqual(s.calls[2].body, {link:'sol://channel?fixture=1'});
});

test('review on the chosen host requires an exact signed offer', async () => {
  const offer = { id: 'demo', version: '1', channel: 'issuer', seq: 7 };
  const body = { ...offer, scopes: ['people'] };
  const s = stub({'POST /admin/v1/devices/laptop/channel-apps': {status: 200, body}});
  const admin = createAdmin({fetch: s.fetch});
  assert.deepEqual(await admin.previewApp('laptop', offer), body);
  assert.deepEqual(s.calls[0].body, {app: 'demo', channel: 'issuer', seq: 7, update: false, preview: true});
  for (const change of [{seq: 8}, {channel: 'other'}, {version: '2'}, {id: 'bad'}]) {
    let refused = false;
    try { await admin.previewApp('laptop', {...offer, ...change}); } catch { refused = true; }
    assert.ok(refused);
  }
});

test('host status binds channel counts to the selected device', async () => {
  const h = {device:'lab',version:'1.2.3',channels:0};
  const s = stub({'GET /admin/v1/devices/lab/channel-apps/status': {status:200,body:h},
    'GET /admin/v1/devices/other/channel-apps/status': {status:200,body:h}});
  const admin = createAdmin({fetch:s.fetch});
  assert.deepEqual(await admin.hostStatus('lab'), h);
  let rejected = false;
  try { await admin.hostStatus('other'); } catch { rejected = true; }
  assert.ok(rejected);
});

import { routingControls, requestRouting } from '../solnet.js';

test('Linux offers a fixed command and a read-only route and lookup check', async () => {
  const box = document.createElement('div');
  const pending = {enabled:true, system:true, routing:'user', authorization:'sudo'};
  render(box, routingControls(pending));
  assert.equal(box.querySelector('[data-copy-solnet]').dataset.copySolnet, 'sol network-setup --sudo');
  assert.equal(box.querySelector('[data-routing]'), null);
  const route = {enabled:true,system:true,routing:'system',interface:'sol0',dns_action:'sudo',resolver:'systemd-resolved'};
  render(box, routingControls(route));
  assert.ok(box.textContent.includes('Solana Name Service'));
  const s = stub({'POST /admin/v1/solnet/check-route':{status:200,body:route}});
  assert.deepEqual(await requestRouting(createAdmin({fetch:s.fetch}),box.querySelector('[data-routing]').dataset.routing),route);
  assert.equal(s.calls.length,1);
  assert.equal(s.calls[0].url,'/admin/v1/solnet/check-route');
  render(box, routingControls({...route,system:false}));
  assert.equal(box.querySelector('button'),null);
});

test('NetworkManager offers diagnostics without a privileged command', async () => {
  const box = document.createElement('div');
  render(box, routingControls({enabled:true,system:true,routing:'system',interface:'sol0',dns_action:'networkmanager'}));
  assert.ok(box.textContent.includes('NetworkManager'));
  assert.equal(box.querySelector('[data-copy-solnet]'),null);
  assert.equal(box.querySelector('[data-routing]').dataset.routing,'check');
  const route = {routing:'system',interface:'sol0',resolver:'dnsmasq',dns_action:'networkmanager'};
  const s = stub({'POST /admin/v1/solnet/check-route':{status:200,body:route}});
  assert.deepEqual(await requestRouting(createAdmin({fetch:s.fetch}), 'check'),route);
  render(box, routingControls({enabled:true,system:true,routing:'user',system_error:'Split DNS unavailable'}));
  assert.equal(box.querySelector('[data-copy-solnet]'),null);
});

test('A missing interface, failed lookup or rejected check never reports success', async () => {
  for (const response of [{status:403,body:{error:{message:'denied'}}},{status:200,body:{}},{status:200,body:{routing:'system',interface:'sol0'}}]) {
    const s = stub({'POST /admin/v1/solnet/check-route':response});
    let rejected = false;
    try { await requestRouting(createAdmin({fetch:s.fetch}), 'check'); } catch { rejected = true; }
    assert.ok(rejected);
    assert.equal(s.calls.length,1);
  }
});

import { exitControls } from '../solnet.js';

test('Exit uses one choice for offered subnets and keeps Anchor administration out of the browser', async () => {
  const box = document.createElement('div');
  const devices = [{this:true,admin:true,anchor:true}, {name:'Lab',id:'a',online:true,anchor:true}, {name:'Phone',id:'b',online:true}];
  const drawExit = st => render(box,exitControls({exit:st},devices,false));
  drawExit({available:false,mode:'off',serve:{available:false}});
  assert.equal(box.querySelector('button'),null);
  drawExit({available:true,mode:'off',state:'off',serve:{available:false}});
  assert.equal(box.querySelectorAll('[data-exit="on"]').length,1);
  assert.equal(box.querySelector('[data-exit="off"]'),null);
  const route = box.querySelector('[data-exit="on"]');
  assert.equal(route.dataset.peer,'a');
  const s = stub({'POST /admin/v1/actions/call':{status:200,body:{mode:'anchor',state:'active'}}});
  await createAdmin({fetch:s.fetch}).exit(route.dataset.exit,route.dataset.peer);
  assert.deepEqual(s.calls[0].body,{action:'sol.solnet.exit',args:{operation:'on',device:'a'}});
  assert.equal(box.querySelector('input'),null);
  drawExit({available:true,mode:'anchor',anchor:'a',state:'active',home_lan:{requested:true,routes:[]}});
  assert.ok(box.textContent.includes('Internet only'));
  drawExit({available:true,mode:'anchor',anchor:'a',state:'active',home_lan:{requested:true,routes:['10.77.0.0/24']}});
  assert.ok(box.textContent.includes('Internet and home LAN · 10.77.0.0/24'));
  drawExit({available:true,mode:'anchor',anchor:'a',state:'blocked',reason:'the connection to the Anchor was lost',serve:{available:false}});
  assert.ok(box.querySelector('[data-exit="off"]'));
  assert.equal(box.querySelector('[data-exit="on"]'),null);
  assert.ok(box.textContent.includes('blocked Lab'));
  drawExit({available:false,mode:'off',serve:{anchor:true,available:true,offer:true,clients:[{device:'b'}]}});
  assert.equal(box.querySelector('[data-exit]'),null);
  assert.ok(box.textContent.includes('sol anchor status'));
});

test('Devices follows live exit changes after a status check without a second click', () => {
  const box = document.createElement('div');
  const net = {exit:{available:true,mode:'anchor',anchor:'a',state:'active',home_lan:{routes:['10.77.0.0/24']}}};
  const redraw = () => render(box,exitControls(net,[{name:'Lab',id:'a'}],false));
  redraw();
  assert.ok(box.textContent.includes('active Lab'));
  net.exit = {...net.exit, state:'blocked'};
  redraw();
  assert.ok(box.textContent.includes('blocked Lab'));
  assert.ok(!box.textContent.includes('10.77.'));
  assert.ok(box.querySelector('[data-exit="off"]'));
  net.exit = {...net.exit, state:'active'};
  redraw();
  assert.ok(box.textContent.includes('active Lab'));
  assert.ok(box.textContent.includes('10.77.'));
});

test('computer join requires a Files choice and submits the selected value', async () => {
  const root = document.createElement('main');
  root.id = 'setup';
  document.body.append(root);
  const saved = window.fetch;
  const choices = [];
  window.fetch = async (url, options) => {
    if (url === '/setup/v1/state') return Response.json({ chooseFiles: true, device: 'Laptop' });
    if (url === '/setup/v1/join') choices.push(JSON.parse(options.body).filesMode);
    return Response.json({ message: 'Try again' }, { status: 400 });
  };
  try {
    sessionStorage.setItem('sol-setup-token', 'test');
    await import('../setup.js');
    await new Promise((resolve) => setTimeout(resolve, 0));
    root.querySelector('[data-go="join"]').click();
    root.querySelector('[name="link"]').value = 'sol://join/test';
    assert.ok(!root.querySelector('form').checkValidity());
    assert.ok(root.textContent.includes('Without an Anchor'));
    for (const mode of ['open', 'keep']) {
      root.querySelector('input[value="' + mode + '"]').click();
      root.querySelector('form').requestSubmit();
      for (let i = 0; i < 50 && !root.querySelector('form'); i++) await new Promise((resolve) => setTimeout(resolve, 10));
      assert.equal(root.querySelector('input:checked').value, mode);
    }
    assert.equal(choices.join(','), 'open,keep');
  } finally {
    window.fetch = saved;
    sessionStorage.removeItem('sol-setup-token');
    root.remove();
  }
});
