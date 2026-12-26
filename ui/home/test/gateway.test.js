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
  const calls = [], issues = [];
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
  const gateway = createGateway({ admin, pageHead: () => '', draw: () => render(page, gateway.view()),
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
  return { gateway, page, sheet, calls, click, confirm: () => run(), issues };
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
  assert.deepEqual(f.calls[1], { action: 'sol.gateway.set', args: { role: 'origin', domain, peer: 'peer', device: 'remote',
    service: 'site', prefix: '/docs', mode: 'read', confirm: domain } });
  assert.equal(f.calls.length, 3); // No implicit activation.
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
  assert.deepEqual(f.calls[1].args, { role: 'edge', domain, peer: 'peer', device: 'remote', service: 'docs',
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
