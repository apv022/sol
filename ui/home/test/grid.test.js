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
