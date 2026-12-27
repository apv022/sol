import { test, assert } from '../../kit/testing.js';
import { render } from '/sol.js';
import { createAdmin } from '../admin.js';
import { parseRoute } from '../util.js';
import { consolePage, overview } from '../console.js';
import { createHosting } from '../hosting.js';

function fixture(tab = 'routes') {
  const page = document.createElement('main'), sheet = document.createElement('section');
  const calls = [], issues = [];
  const state = { supported:true, routes:[], hints:[{app:'post', service:'hidden', description:'<img src=x>'}],
    services:[{name:'site', port:8642, http:true}, {name:'other', port:8242, http:false}] };
  const gateway = {routes:[{role:'origin', service:'site', port:8642, domain:'docs.example.org', prefix:'/', mode:'read'},
    {role:'edge', service:'remote', listen:':443', domain:'edge.example.org', prefix:'/a', mode:'full'}]};
  let confirm;
  const admin = createAdmin({fetch: async (url, init) => {
    const { action, args } = JSON.parse(init.body);
    assert.equal(url, '/admin/v1/actions/call');
    assert.equal(init.credentials, 'same-origin');
    if (action === 'sol.console.overview') return Response.json({hosting:state, gateway});
    if (action === 'sol.console.status') return Response.json(state);
    calls.push({action,args});
    if (action === 'sol.console.node') {
      if (args.operation === 'start' || args.operation === 'stop') state.running = args.operation === 'start';
      return Response.json({running:!!state.running,healthy:!!state.running});
    }
    const r = state.routes.find(x => x.id === args.id);
    if (action === 'sol.console.set') {
      const route = { ...args, port:8642, enabled:false, state:args.address ? 'paused' : 'setup',
        socket:'/test/socket', instructions:'router <img src=x>', token_file:'/test/key', events:[{time:'2026-12-20', code:403}] };
      if (r) Object.assign(r, route); else state.routes.push(route);
    }
    if (action === 'sol.console.check') return Response.json({...r, detail:'TCP ready'});
    if (action === 'sol.console.remove') state.routes.splice(state.routes.indexOf(r), 1);
    if (action === 'sol.console.resume') r.enabled = true;
    if (action === 'sol.console.pause') r.enabled = false;
    return Response.json({});
  }});
  const ui = createHosting({admin, section: () => tab, draw: () => render(page,ui.view()),
    toast() {}, fail: e => issues.push(e.message),
    dialog(title, body, build) {
      render(sheet, body);
      const close = () => sheet.replaceChildren();
      build(sheet,close);
      return {close};
    },
    confirmDialog(opts) { if (typeof opts.text !== "string") render(sheet, opts.text); confirm = opts.run; },
  });
  function click(hosting, id) {
    return ui.click({hosting,id});
  }
  function form(network, id, address = '') {
    click(network);
    const f = sheet.querySelector('form');
    assert.equal(f.elements.service.options.length,2);
    f.elements.service.value = 'site';
    f.elements.id.value = id;
    f.elements.address.value = address;
    return f;
  }
  return {page, sheet, state, calls, issues, click, form, ui, navigate(id) { tab = id; ui.clear(); return ui.refresh(); }, confirm: () => confirm()};
}
const submit = f => f.onsubmit({preventDefault() {}});

test('Hosting lists gateway scopes and two independent routes without authorizing app hints or TCP', async () => {
  const f = fixture(null);
  await f.ui.refresh();
  assert.ok(f.page.textContent.includes('Grant to gateway') && f.page.textContent.includes('HTTPS to origin'));
  assert.ok(!f.page.querySelector('img'));
  for (const label of ['Private Share', 'Host', 'Publish', 'Unavailable here', 'Nostr']) assert.ok(f.page.textContent.includes(label));
  await f.navigate('routes');
  await submit(f.form('onion','one'));
  assert.deepEqual(f.calls, [{action:'sol.console.set',args:{id:'one',confirm:'one',address:'',service:'site',
    mode:'read',access:'private',network:'onion',prefix:'/',limit:8,rate:60}}]);
  assert.ok(!f.page.querySelector('[data-hosting=resume],img'));
  f.click('edit','one');
  const edit = f.sheet.querySelector('form');
  assert.ok(edit.elements.id.readOnly);
  edit.elements.address.value = 'demo.onion';
  await submit(edit);
  const second = f.form('i2p','two','demo.b32.i2p');
  second.elements.access.value = 'public';
  await submit(second);
  await f.navigate(null);
  assert.ok(f.page.textContent.includes('3 routes'));
  assert.ok(!f.page.textContent.includes('/test/key'));
  await f.navigate('routes');
  assert.equal(f.page.querySelectorAll('[data-hosting=rotate]').length,1);
  f.click('rotate','one');
  await f.confirm();
  assert.deepEqual(f.calls.at(-1), {action:'sol.console.rotate',args:{id:'one',confirm:'one'}});
  f.click('resume','two');
  assert.ok(f.sheet.textContent.includes('Anyone'));
  await f.confirm();
  Object.assign(f.state.routes[1], {since:'2026-12-25T04:03:01Z', requests:4, bytes_out:160});
  await f.click('check','two');
  assert.ok(f.page.textContent.includes('4 completed · 160 response bytes'));
  assert.ok(f.page.textContent.includes('TCP ready'));
  await f.click('pause','two');
  f.click('remove','two');
  await f.confirm();
  assert.deepEqual(f.state.routes.map(r => r.id),['one']);
  assert.deepEqual(f.issues,[]);
});

test('Hosting rejects stale activation and port changes and drops sensitive state on navigation', async () => {
  const f = fixture();
  await f.ui.refresh();
  await submit(f.form('i2p','demo','example.b32.i2p'));
  f.click('resume','demo');
  f.state.routes[0].access = 'public';
  await f.confirm();
  assert.equal(f.issues.length,1);
  f.click('edit','demo');
  const form = f.sheet.querySelector('form');
  assert.ok(form.elements.address.readOnly && form.elements.service.readOnly);
  f.state.services[0].port++;
  await submit(form);
  assert.ok(f.sheet.querySelector('[role=alert]').textContent.includes('Website changed'));
  assert.equal(f.calls.length,1);
  const pending = f.ui.refresh();
  f.ui.clear();
  await pending;
  render(f.page, f.ui.view());
  assert.ok(!f.page.textContent.includes('/test/key') && !f.sheet.textContent);
});

test('App node control requires explicit confirmation, checks version, and never registers a website', async () => {
  const f = fixture('nodes');
  const hint = {app:'relay',version:'2.1.0',service:'inbox',description:'Local test',
    node:{port:8084,capacity:25,storage_bytes:10000,bandwidth_bytes_per_second:512,identity_volume:'keys',data_volume:'data'}};
  const click = op => f.ui.click({hosting:'node', app:'relay', op});
  f.state.hints.push(hint);
  await f.ui.refresh();
  assert.ok(f.page.textContent.includes('127.0.0.1:8084'));
  assert.ok(!f.page.querySelector('[data-op=start]'));
  await click('status');
  click('start');
  assert.equal(f.calls.length,1);
  hint.version = '2.1.1';
  await f.confirm();
  assert.equal(f.issues.length,1);
  assert.equal(f.calls.length,1);
  await click('status');
  click('start');
  await f.confirm();
  await click('health');
  assert.ok(f.page.textContent.includes('Running · Healthy'));
  click('stop');
  await f.confirm();
  assert.deepEqual(f.calls, ['status','status','start','health','stop'].map(operation =>
    ({action:'sol.console.node', args:{app:'relay',operation,confirm:'relay'}})));
  assert.ok(f.page.textContent.includes('Stopped'));
});

test('Overlay Nostr mode preserves private default and explicitly warns about public read/write relay access', async () => {
  const f = fixture();
  await f.ui.refresh();
  for (const [network, access] of [['onion','private'],['i2p','public']]) {
    const form = f.form(network, network, 'example.' + network);
    const fields = form.elements;
    assert.equal(fields.mode.value,'read');
    assert.equal(fields.access.value,'private');
    fields.mode.value = 'nostr';
    fields.access.value = access;
    fields.mode.dispatchEvent(new Event('input',{bubbles:true}));
    assert.equal(form.querySelector('[data-path]').textContent,'Exact WebSocket path');
    fields.prefix.value = '/news';
    await submit(form);
    assert.equal(f.calls.at(-1).args.mode,'nostr');
    assert.equal(f.calls.at(-1).args.access,access);
    assert.ok(f.page.textContent.includes('ws://example.' + network + '/news'));
    f.click('resume',network);
    assert.ok(f.sheet.textContent.includes(access === 'private' ? 'X-Sol-Access' : 'reads and writes'));
    assert.ok(f.sheet.textContent.includes('NIP-42'));
    await f.confirm();
  }
});


test('Console navigation keeps existing bookmarks and cannot open controls from hash parameters', () => {
  const main = document.createElement('main');
  for (const [hash,id] of [['sharing','services'],['services','services'],['settings/services','services'],
    ['settings/hosting',null],['settings/gateway','gateway'],['console/nodes','nodes'],['console/routes','routes'],
    ['console/resume/relay',null],['console',null]]) {
    const route = parseRoute('#/' + hash);
    assert.deepEqual(route, {name:'console',id});
    render(main,consolePage(id,'<img>', ''));
    assert.equal(main.querySelectorAll('[aria-current=page]').length,1);
    assert.equal(main.querySelector('[aria-current=page]').getAttribute('href'), '#/console' + (id ? '/' + id : ''));
    assert.ok(!main.querySelector('img'));
  }
});

test('Overview reports partial status, never renders access files, and separates direct publication', () => {
  const main = document.createElement('main');
  render(main,overview({hosting:{supported:false,issue:'Host required',routes:[{id:'example',network:'i2p',access:'private',mode:'nostr',enabled:true,
    state:'blocked',active:3,token_file:'sensitive',instructions:'secret'}]},
    gateway_error:'<img>',onions:[{name:'raw'}]}));
  assert.ok(main.textContent.includes('Host required'));
  assert.ok(main.textContent.includes('Gateway unavailable') && main.textContent.includes('direct public Tor'));
  assert.ok(main.textContent.includes('Token required') && main.textContent.includes('3 active connections'));
  assert.ok(!main.querySelector('img') && !/sensitive|secret/.test(main.textContent));
  assert.ok(!main.querySelector('[data-hosting=resume],[data-gateway=resume]'));
});
