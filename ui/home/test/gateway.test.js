import { test, assert } from '../../kit/testing.js';
import { render } from '/sol.js';
import { createAdmin } from '../admin.js';
import { createGateway } from '../gateway.js';

const peer = { person: 'peer', device: 'remote', name: '<img src=x> Host' };
const domain = 'demo.example.org';
const origin = { domain, role: 'origin', service: 'site', mode: 'read', prefix: '/docs', port: 8040, person: peer.person, device: peer.device, enabled: false };
const node = () => ({ person: 'owner', device: 'local', linux: true, cert_dir: '/test/certs', routes: [],
  peers: [peer, { person: 'owner', device: 'other', name: 'My laptop' }],
  services: [{ name: 'site', port: 8040, http: true }, { name: 'ssh', port: 22, http: false },
    { name: 'direct', port: 8010, http: true, people: [peer.person] }] });

function fixture(snapshot = node()) {
  const page = document.createElement('main'), sheet = document.createElement('section');
  const calls = [], issues = [], copied = [];
  let run;
  const admin = createAdmin({fetch: async (path, init) => {
    assert.equal(path, '/admin/v1/actions/call');
    assert.equal(init.method, 'POST');
    assert.equal(init.credentials, 'same-origin');
    const call = JSON.parse(init.body);
    calls.push(call);
    const result = call.action === 'sol.gateway.status' ? snapshot : call.action === 'sol.gateway.check' ?
      { ...snapshot.routes[0], state: 'verified', detail: 'Grant matched' } : {};
    return new Response(JSON.stringify(result));
  }});
  const gateway = createGateway({ admin, copy: text => copied.push(text), pageHead: () => 'standalone gateway heading', draw: () => render(page, gateway.view()),
    toast() {}, fail: err => issues.push(err.message),
    dialog(title, content, setup) {
      render(sheet, content);
      const close = () => sheet.replaceChildren();
      setup(sheet, close);
      return { close };
    },
    confirmDialog(opts) { run = opts.run; },
  });
  const click = op => gateway.click({ gateway: op, domain: ['edge', 'origin'].includes(op) ? undefined : domain });
  return { gateway, page, sheet, calls, copied, click, confirm: () => run(), issues };
}

test('Gateway grants bind a contact device and an HTTP registration without a raw share', async () => {
  const f = fixture();
  await f.gateway.refresh();
  f.click('origin');
  const form = f.sheet.querySelector('form'), fields = form.elements;
  assert.equal(fields.contact.options.length, 2);
  assert.equal(fields.service.options.length, 3);
  assert.equal(fields.mode.value, 'read');
  fields.contact.value = '0';
  fields.contact.dispatchEvent(new Event('input', { bubbles: true }));
  assert.ok(fields.service.options[2].disabled);
  assert.ok(!f.sheet.querySelector('img'));
  fields.service.value = 'site';
  fields.domain.value = domain.toUpperCase();
  fields.prefix.value = '/docs';
  await form.onsubmit({preventDefault() {}});
  assert.deepEqual(f.calls[2], { action: 'sol.gateway.set', args: { role: 'origin', domain, peer: 'peer', device: 'remote',
    service: 'site', prefix: '/docs', mode: 'read', confirm: domain } });
  assert.equal(f.calls.length, 4); // No implicit activation.
});

test('Gateway listener setup identifies the certificate directory and allows a loopback test', async () => {
  const f = fixture();
  await f.gateway.refresh();
  f.click('edge');
  const form = f.sheet.querySelector('form'), fields = form.elements;
  fields.contact.value = '0';
  fields.domain.value = domain;
  fields.domain.dispatchEvent(new Event('input', { bubbles: true }));
  assert.equal(form.querySelector('[data-cert]').textContent, '/test/certs/' + domain);
  fields.service.value = 'docs';
  fields.listen.value = '127.0.0.1:8443';
  fields.mode.value = 'full';
  await form.onsubmit({preventDefault() {}});
  assert.deepEqual(f.calls[2].args, { role: 'edge', domain, peer: 'peer', device: 'remote', service: 'docs',
    prefix: '/', mode: 'full', listen: '127.0.0.1:8443', confirm: domain });
});

test('Gateway does not enable a changed grant from a stale confirmation', async () => {
  const s = node(), f = fixture(s);
  s.routes = [origin];
  await f.gateway.refresh();
  f.click('edit');
  assert.equal(f.sheet.querySelector('[name=service]').value, 'site');
  assert.ok(f.sheet.querySelector('[name=domain]').readOnly);
  f.click('resume');
  s.routes = [{...origin, mode: 'full'}];
  await f.confirm();
  assert.ok(f.issues[0].includes('changed'));
  assert.ok(f.calls.every(call => call.action === 'sol.gateway.status'));
});

test('Gateway controls show verified checks, require activation and removal consent, and cut access locally', async () => {
  const s = node(), f = fixture(s);
  s.routes = [origin];
  await f.gateway.refresh();
  f.click('resume');
  assert.equal(f.calls.length, 1);
  await f.confirm();
  s.routes = [{...origin, enabled: true, state: 'ready'}];
  await f.gateway.refresh();
  assert.ok(!f.page.querySelector('[data-gateway=edit],img'));
  await f.click('check');
  assert.ok(f.page.textContent.includes('Grant matched'));
  await f.click('pause');
  f.click('remove');
  assert.ok(!f.calls.some(call => call.action.endsWith('remove')));
  await f.confirm();
  assert.deepEqual(f.calls.filter(c => c.action !== 'sol.gateway.status'), ['resume', 'check', 'pause', 'remove'].map(op => ({ action:'sol.gateway.' + op, args: {domain} })));
});

test('Gateway guides setup when an eligible device is missing, and clears stale identity data', async () => {
  const s = node(), f = fixture(s);
  s.linux = false;
  s.peers = [];
  await f.gateway.refresh();
  assert.ok(!f.page.querySelector('[data-gateway=edge]'));
  f.click('origin');
  assert.ok(f.sheet.querySelector('a[href="#/people"]'));
  const pending = f.gateway.refresh();
  f.gateway.clear();
  await pending;
  render(f.page, f.gateway.view());
  assert.ok(!f.page.textContent.includes('/test/certs'));
  assert.ok(!f.sheet.textContent);
});

test('A slow gateway check cannot delay pause or restore stale verification', async () => {
  const s = node(), f = fixture(s);
  s.routes = [{ ...origin, enabled: true, state: 'ready' }];
  await f.gateway.refresh();
  const probe = f.click('check');
  assert.ok(f.page.querySelector('[data-gateway=check]').disabled);
  assert.ok(!f.page.querySelector('[data-gateway=pause]').disabled);
  assert.ok(!f.page.querySelector('[data-gateway=remove]').disabled);
  const pause = f.click('pause');
  assert.equal(f.calls[2].action, 'sol.gateway.pause');
  s.routes = [origin];
  await Promise.all([pause, probe]);
  assert.ok(!f.page.textContent.includes('verified'));
  assert.ok(f.page.querySelector('[data-gateway=edit]'));
});

test('Private relay digests bind both roles without sending the clipboard credential', async () => {
  const { copyNewToken } = await import('../relay.js');
  let token;
  const digest = await copyNewToken(value => { token = value; });
  assert.ok(/^[0-9a-f]{64}$/.test(token));
  const bytes = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(token));
  assert.equal(digest, 'sha256:' + [...new Uint8Array(bytes)].map(b => b.toString(16).padStart(2,'0')).join(''));
  await assert.rejects(copyNewToken(() => { throw new Error('denied'); }));
  for (const role of ['origin','edge']) {
    const f = fixture();
    await f.gateway.refresh();
    f.click(role);
    const form = f.sheet.querySelector('form'), fields = form.elements;
    assert.equal(fields.mode.value, 'read');
    fields.contact.value = '0';
    fields.domain.value = domain;
    fields.service.value = 'site';
    fields.mode.value = 'nostr-private';
    fields.prefix.value = '/relay';
    fields.mode.dispatchEvent(new Event('input', {bubbles:true}));
    assert.ok(form.textContent.includes('X-Sol-Access') && fields.digest.required);
    assert.equal(!!form.querySelector('[data-token]'), role === 'origin');
    fields.digest.value = token;
    await form.onsubmit({preventDefault() {}});
    assert.equal(f.calls.length,1);
    fields.digest.value = digest;
    await form.onsubmit({preventDefault() {}});
    assert.equal(f.calls[2].args.access_hash,digest.slice(7));
    assert.equal(f.calls[2].args.mode,'nostr-private');
    assert.equal(f.calls[2].args.prefix,'/relay');
    assert.ok(!JSON.stringify(f.calls).includes(token));
  }
});

test('Changed relay digest invalidates approval and switching to public never retains a credential', async () => {
  const s = node(), f = fixture(s);
  s.routes = [{...origin, mode:'nostr-private', access_hash:'a'.repeat(64)}];
  await f.gateway.refresh();
  f.click('resume');
  s.routes[0].access_hash = 'b'.repeat(64);
  await f.confirm();
  assert.ok(f.calls.every(c => c.action === 'sol.gateway.status'));
  f.click('edit');
  const form = f.sheet.querySelector('form'), fields = form.elements;
  assert.equal(fields.digest.value,'sha256:' + 'b'.repeat(64));
  fields.mode.value = 'nostr-public';
  fields.mode.dispatchEvent(new Event('input',{bubbles:true}));
  assert.ok(fields.digest.disabled && form.textContent.includes('reads and writes'));
  await form.onsubmit({preventDefault() {}});
  const set = f.calls.find(c => c.action === 'sol.gateway.set');
  assert.equal(set.args.mode, 'nostr-public');
  assert.ok(!('access_hash' in set.args));
});

test('Edge relay copies the configured port and exact path separately from the digest', async () => {
  const s = node(), f = fixture(s);
  s.routes = [{...origin, role:'edge', listen:'127.0.0.1:8443', mode:'nostr-private', access_hash:'f'.repeat(64)}];
  await f.gateway.refresh();
  f.click('url');
  f.click('digest');
  assert.deepEqual(f.copied,['wss://' + domain + ':8443/docs','sha256:' + 'f'.repeat(64)]);
});

test('Embedded gateway summarizes local states and splits origin grants from public edge routes', async () => {
  const s = node(), f = fixture(s);
  s.routes = [
    {...origin, enabled:true, state:'ready', active:3},
    {...origin, domain:'peer.example.org', enabled:true, state:'offline', detail:'Peer offline'},
    {...origin, domain:'blocked.example.org', role:'edge', listen:':443', enabled:true, state:'blocked', detail:'Check certificate'},
    {...origin, domain:'news.example.org', role:'edge', listen:':8443', mode:'nostr-public', state:'paused'},
  ];
  await f.gateway.refresh();
  assert.ok(f.page.textContent.includes('standalone gateway heading'));
  render(f.page, f.gateway.view({embedded:true}));
  assert.ok(!f.page.textContent.includes('standalone gateway heading'));
  assert.deepEqual([...f.page.querySelectorAll('.gw-stat strong')].map(el => el.textContent), ['1','2','1','3']);
  const grants = f.page.querySelector('.gw-group[data-role=origin]');
  const edges = f.page.querySelector('.gw-group[data-role=edge]');
  assert.equal(grants.querySelectorAll('.gw-route').length,2);
  assert.equal(edges.querySelectorAll('.gw-route').length,2);
  assert.ok(grants.textContent.includes('Peer offline') && !grants.textContent.includes('wss://'));
  assert.ok(edges.textContent.includes('Check certificate') && edges.textContent.includes('https://blocked.example.org/docs'));
  assert.ok(edges.textContent.includes('wss://news.example.org:8443/docs'));
  f.gateway.click({gateway:'url',domain:'blocked.example.org'});
  assert.deepEqual(f.copied,['https://blocked.example.org/docs']);
  assert.ok(f.page.querySelector('a[href="#/console/services"]') && f.page.querySelector('a[href="#/console/routes"]'));
});

test('Gateway rejects replaced grants on removal and newly rebound service ports on edit', async () => {
  const s = node(), f = fixture(s);
  s.routes = [origin];
  await f.gateway.refresh();
  f.click('remove');
  s.routes = [{...origin, mode:'full'}];
  await f.confirm();
  assert.ok(f.issues[0].includes('changed'));
  f.click('edit');
  s.services[0].port++;
  await f.sheet.querySelector('form').onsubmit({preventDefault() {}});
  assert.ok(f.sheet.querySelector('[role=alert]').textContent.includes('Service changed'));
  assert.ok(f.calls.every(c => c.action === 'sol.gateway.status'));
  f.click('remove');
  f.gateway.clear();
  await f.confirm();
  assert.ok(f.calls.every(c => c.action === 'sol.gateway.status'));
});
