// Tests for the Apps grid: web apps and connected Android apps (grid.js), rendered for real.
import { test, assert } from '../../kit/testing.js';
import { html, render } from '/sol.js';
import { gridApps, appOpenKind, appTile, sideApp } from '../grid.js';

const files = { id: 'files', name: 'Files', url: 'http://files.localhost:7777/', running: true };
const raypass = { id: 'raypass', name: 'Ray<b>pass</b>', external: true, package: 'app.raypass', icon: '/app-icons/raypass?v=1' };
const headless = { id: 'tool', name: 'Tool', external: true }; // external, not an APK: nothing to show
const hidden = { id: 'worker', name: 'Worker' }; // no UI
const bridge = (open) => ({ SolAndroid: { isApp: () => true, openApp: open } });

test('gridApps: web apps and connected Android apps, nothing else', () => {
  assert.deepEqual(gridApps([files, raypass, headless, hidden, null]).map((a) => a.id), ['files', 'raypass']);
  assert.deepEqual(gridApps(null), []);
});

test('appOpenKind: web, native through the bridge, none in a browser', () => {
  assert.equal(appOpenKind(files, {}), 'web');
  assert.equal(appOpenKind(raypass, {}), 'none');
  assert.equal(appOpenKind(raypass, bridge(() => true)), 'native');
  assert.equal(appOpenKind(raypass, { SolAndroid: { isApp: () => false, openApp: () => true } }), 'none'); // not a Sol page
  assert.equal(appOpenKind(raypass, { SolAndroid: { isApp: true } }), 'none'); // an older shell
});

function grid(win) {
  const el = document.createElement('div');
  render(el, html`${gridApps([files, raypass, hidden]).map((a, i) => appTile(a, i, win))}`);
  document.body.append(el);
  return el;
}

test('the grid in the Android app: the connected app is a tile with its icon that opens natively', () => {
  const el = grid(bridge(() => true));
  const tiles = el.querySelectorAll('.app');
  assert.equal(tiles.length, 2);
  assert.equal(tiles[0].getAttribute('href'), files.url);
  const t = tiles[1];
  assert.equal(t.dataset.act, 'open-native');
  assert.equal(t.dataset.id, 'raypass');
  assert.equal(t.querySelector('img').getAttribute('src'), '/app-icons/raypass?v=1');
  assert.equal(t.textContent.trim(), 'Ray<b>pass</b>'); // escaped, not markup
  assert.equal(t.querySelector('b'), null);
  el.remove();
});

test('the grid in a browser: the Android app shows, is labelled and is not a link', () => {
  const el = grid({});
  const t = el.querySelectorAll('.app')[1];
  assert.equal(t.tagName, 'DIV');
  assert.equal(t.getAttribute('aria-disabled'), 'true');
  assert.equal(t.dataset.act, undefined);
  assert.ok(t.textContent.includes('Android app'));
  el.remove();
});

test('an Android app without an icon gets the kit glyph', () => {
  const el = document.createElement('div');
  render(el, appTile({ ...raypass, icon: '' }, 0, bridge(() => true)));
  assert.ok(el.querySelector('sol-app-icon'));
  assert.equal(el.querySelector('img'), null);
});

test('the sidebar lists the Android app too', () => {
  const el = document.createElement('div');
  render(el, html`${[files, raypass].map((a) => sideApp(a, bridge(() => true)))}`);
  const items = el.querySelectorAll('.side-app');
  assert.equal(items.length, 2);
  assert.equal(items[1].dataset.act, 'open-native');
  render(el, sideApp(raypass, {}));
  assert.equal(el.querySelector('[data-act]'), null);
});

import { instances, instanceControls } from '../grid.js';
import { servicePanel } from '../solnet.js';

test('one native Gitbox card, remembered location, separate Shared Services and app update', () => {
  const host = {id:'abc', name:'Homelab', online:true, reachable:true, host:'homelab-0123456789abcdef.sol'};
  const remote = {id:'git', name:'Gitbox', running:true, url:'http://git.0123456789abcdef.paired-app.localhost:7777/', version:'0.3.0',
    offer:{from:'0.3.0',to:'0.3.1',seq:2,channel:'publisher'}};
  const local = {id:'git', name:'Gitbox', url:'http://git.localhost:7777/'};
  const hosts = new Map([[host.id,{rows:[remote]}]]);
  const group = (here, saved) => instances(here,[host],hosts,() => saved);
  const el = document.createElement('div');
  const apps = group([],null);
  render(el,html`${apps.map(a => sideApp(a))}${apps.map(instanceControls)}`);
  assert.equal(el.querySelectorAll('.side-app').length,1);
  assert.equal(el.querySelector('.side-app').textContent.trim(),'Gitbox · Homelab');
  assert.equal(el.querySelector('.side-app').href,remote.url);
  assert.equal(el.querySelector('[data-act="update-instance"]').textContent,'Update on Homelab');
  assert.ok(!el.textContent.includes('Sol update'));
  assert.equal(group([local],null).length,1);
  assert.equal(group([local],null)[0].url,'#/apps');
  assert.equal(group([local],'local')[0].url,local.url);
  assert.equal(group([local],host.id)[0].url,remote.url);
  host.online=false;
  assert.equal(group([local],host.id)[0].url,'');
  assert.equal(group([local],host.id)[0].status,'Offline');
  hosts.clear();
  assert.equal(group([local],host.id)[0].url,'#/apps');
  host.online=true;
  render(el, servicePanel(host,{enabled:true,devices:[host],routing:'system',resolver:'systemd-resolved'},
    {state:'ready',services:[{name:'editor',port:3690,http:true}]}));
  assert.equal(el.querySelector('a').href,'http://' + host.host + ':3690/');
  assert.equal(el.querySelector('.side-app'),null);
});

test('native selection is keyed by app and device across both arrival orders', () => {
  const a = {id:'oak',name:'Oak',online:true};
  const b = {id:'birch',name:'Birch',online:true};
  const local = {id:'reader',name:'Reader',url:'http://reader.localhost:7777/'};
  const remote = {...local,running:true,version:'1.0.0',url:'http://reader.0123456789abcdef.paired-app.localhost:7777/library',
    offer:{app:'reader',from:'1.0.0',to:'1.1.0',channel:'author',seq:12}};
  const hosts = new Map([[a.id,{rows:[remote]}],[b.id,{rows:[{...remote,offer:null,url:'http://reader.123456789abcdef0.paired-app.localhost:7777/library'}]}]]);
  const box = document.createElement('div');
  for (const devices of [[a,b],[b,a]]) {
    const renderChoice = (here, saved) => instances(here,devices,hosts,id => id === 'reader' && saved)[0];
    assert.equal(renderChoice([],null).url,'#/apps');
    assert.equal(renderChoice([],'local').url,'#/apps');
    assert.equal(renderChoice([local],'local').url,local.url);
    const selected = renderChoice([local],a.id);
    assert.equal(selected.choices.length,3);
    assert.equal(selected.url,remote.url);
    render(box,html`${sideApp(selected)}${instanceControls(selected)}`);
    assert.equal(box.querySelector('.side-app').textContent.trim(),'Reader · Oak');
    const update = box.querySelector('[data-act="update-instance"]');
    assert.equal(update.dataset.app,'reader');
    assert.equal(update.dataset.id,'oak');
    assert.equal(update.textContent,'Update on Oak');
    render(box,instanceControls(renderChoice([local],b.id)));
    assert.equal(box.querySelector('[data-act="update-instance"]'),null);
  }
  hosts.delete(a.id);
  assert.equal(instances([local],[b],hosts,() => 'oak')[0].url,'#/apps');
  const onlyServices = [{...a,services:[{name:'editor',port:3000,http:true},{name:'metrics',port:5000,http:true}]}];
  assert.equal(instances([],onlyServices,new Map(),() => null).length,0);
});

import { pinActions, readPins, registrationRow, resolvePins, shortcutHost } from '../grid.js';

test('Sol Home keeps exact registrations across duplicate IDs, offline, removal and lost permission', () => {
  const a = {id:'a', name:'Homelab', online:true}, b = {id:'b', name:'Studio', online:true};
  const reader = {id:'reader', name:'Reader', running:true, url:'http://reader.0123456789abcdef.paired-app.localhost:7777/start'};
  const other = {...reader, url:'http://reader.1111111111111111.paired-app.localhost:7777/start'};
  const hosts = new Map([[a.id,{rows:[reader]}],[b.id,{rows:[other]}]]);
  const pins = readPins(JSON.stringify([['reader','a'],['reader','b']]));
  const devices = [b,a];
  const home = () => resolvePins(pins, instances([],devices,hosts,() => b.id), devices);
  assert.deepEqual(home().map(a => a.url), [reader.url, other.url]);
  const el = document.createElement('div');
  const phone = {SolAndroid:{pinHostedApp:()=>true}};
  render(el,registrationRow(home()[0], false, phone));
  assert.equal(el.querySelector('[data-act="app-actions"]').getAttribute('aria-label'),'Actions for Reader on Homelab');
  assert.equal(el.querySelector('[data-act="toggle-pin"]').getAttribute('aria-pressed'),'false');
  assert.deepEqual(pinActions(home()[0],false,phone).map(p=>p.label),['Pin to Sol Home','Add to Android home screen']);
  assert.ok(!el.textContent.includes('0123456789abcdef'));
  assert.equal(shortcutHost(home()[0]),'0123456789abcdef');
  assert.equal(shortcutHost({...home()[0],url:'https://reader.example/',fallback:reader.url}),'0123456789abcdef');
  assert.equal(shortcutHost({...home()[0],id:'different'}),'');
  assert.equal(shortcutHost({...home()[0],url:'https://reader.example/'}),'');
  const disabled = (status) => {
    const [saved, live] = home();
    assert.equal(saved.status,status);
    assert.ok(!saved.url);
    assert.equal(shortcutHost(saved),'');
    assert.equal(live.url,other.url);
    render(el,registrationRow(saved,true,phone));
    assert.equal(el.querySelector('[data-act="toggle-pin"]').getAttribute('aria-pressed'),'true');
    assert.deepEqual(pinActions(saved,true,phone).map(p=>p.act),['unpin']);
    assert.ok(!el.querySelector('a'));
  };
  a.online=false;
  disabled('Offline');
  a.online=true;
  hosts.get(a.id).error='Not authorized';
  disabled('Not authorized');
  hosts.set(a.id,{rows:[]});
  disabled('Unavailable');
  devices.pop();
  disabled('Unavailable');
  assert.deepEqual(readPins('invalid'),[]);
  assert.deepEqual(readPins('[null, ["app"], {"url":"https://invalid"}]'),[]);
});

test('browser and Android shortcuts use different actions and escape registration names', () => {
  const el = document.createElement('div');
  const local = {...files, device:'local', location:'This device', name:'<em>Files</em>'};
  render(el,registrationRow(local,false,{}));
  assert.ok(!el.querySelector('em'));
  assert.deepEqual(pinActions(local,false,{}).map(p=>p.act),['pin']);
  const phone = {SolAndroid:{addToHomeScreen:()=>true}};
  assert.deepEqual(pinActions(local,true,phone).map(p=>p.act),['unpin','phone-pin']);
  render(el,registrationRow({...local,running:false},false,{}));
  assert.ok(!el.querySelector('button,a'));
});

import { canLaunch, homeShortcut } from '../grid.js';

test('Android packages launch and pin without a web process, only on their own phone', () => {
  const phone = bridge(() => true);
  phone.SolAndroid.addToHomeScreen = () => true;
  const app = {...raypass, running:false, device:'local', location:'This device'};
  const el = document.createElement('div');
  assert.ok(canLaunch(app,phone));
  assert.ok(!canLaunch(undefined,phone));
  assert.ok(!canLaunch({...app,device:'sibling'},phone));
  assert.ok(!canLaunch(app,{}));
  assert.ok(!canLaunch({...files,running:false},phone));
  assert.deepEqual(pinActions(app,false,phone).map(a=>a.act), ['pin','phone-pin']);
  assert.deepEqual(pinActions(app,true,phone).map(a=>a.act), ['unpin','phone-pin']);
  render(el,html`${registrationRow(app,false,phone)}${appTile(homeShortcut(app,phone),0,phone)}`);
  assert.equal(el.querySelectorAll('[data-act="open-native"]').length,2);
  assert.ok(!el.textContent.includes('Stopped'));
  assert.equal(homeShortcut({...files,running:false}).url,'');
});

test('Home abbreviates a sole local shortcut and keeps the full accessible location', () => {
  const el = document.createElement('div');
  const peer = {id:'other', name:'Loft', online:true};
  function tile(device, remote) {
    const hosts = new Map([[peer.id, {rows:remote ? [files] : []}]]);
    const groups = instances([files], [peer], hosts, () => 'local');
    const [item] = resolvePins([[files.id,device]],groups,[peer]);
    render(el, appTile(homeShortcut(item), 0));
    return el.firstElementChild;
  }
  const single = tile('local',false);
  assert.equal(single.textContent,'Files');
  assert.equal(single.getAttribute('aria-label'),'Files · This device');
  assert.equal(tile('local',true).textContent,'Files · This device');
  assert.equal(tile(peer.id,true).textContent,'Files · Loft');
});
