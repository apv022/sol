import { test, assert } from '../../kit/testing.js';
import { refreshPackages, connectedGrants, deviceKey, homeEntries, hostedShortcuts, resolveShortcut } from '../android.js';

const oak = { id:'a'.repeat(52), name:'Oak', online:true };
const birch = { id:'b'.repeat(51) + 'a', name:'Birch', online:true };
const port = '7777';
const app = host => ({id:'thoth', name:'Thoth', running:true,
  url:'https://thoth.example.invalid/library', fallback:'http://thoth.' + host + '.paired-app.localhost:7777/library'});

test('Android pins come from running apps, including the same manual install on two hosts without offers', async () => {
  const a = await deviceKey(oak.id), b = await deviceKey(birch.id);
  assert.equal(a, '12b8dd72a4c865cf');
  const hosts = new Map([[oak.id, {key:a,rows:[app(a)]}], [birch.id,{key:b,rows:[app(b)]}]]);
  assert.deepEqual(hostedShortcuts([oak,birch], hosts, port).map(r => r.host), [a,b]);
  assert.deepEqual(hostedShortcuts([{...oak,online:false},birch], hosts, port).map(r => r.host), [b]);
  hosts.get(birch.id).error = 'Not authorized';
  assert.deepEqual(hostedShortcuts([birch],hosts,port), []);
  const admin = {devices: async () => [birch,oak], hostedApps: async id => hosts.get(id).rows};
  assert.deepEqual(await resolveShortcut(a + ':thoth', admin, port), {url:app(a).fallback});
  assert.deepEqual(await resolveShortcut(b + ':thoth', admin, port), {url:app(b).fallback});
});

test('Android pins fail closed on host loss, revoked access, stale identities and mismatched origins', async () => {
  const a = await deviceKey(oak.id), b = await deviceKey(birch.id);
  for (const [devices, rows] of [
    [[birch],[app(b)]], [[{...oak,online:false}],[app(a)]], [[oak],[]], [[oak],null],
    [[oak],[app(b)]], [[oak],[{...app(a),running:false}]], [[oak],[{...app(a),fallback:'https://example.invalid/'}]],
  ]) {
    let rejected = false;
    try {
      await resolveShortcut(a + ':thoth', {devices:async () => devices, hostedApps:async () => {
        if (!rows) throw new Error('Not authorized');
        return rows;
      }, apps:async () => [{id:'thoth',url:'http://thoth.localhost:7777/'}]},port);
    } catch { rejected = true; }
    assert.ok(rejected);
  }
});

test('local and connected Android shortcuts re-read the registry', async () => {
  const url = 'http://files.localhost:7777/';
  const admin = {apps:async () => [{id:'files',url},{id:'reader',external:true,package:'org.example.reader'}]};
  assert.deepEqual(await resolveShortcut('local:files',admin,port),{url});
  assert.deepEqual(await resolveShortcut('native:reader',admin,port),{native:'reader'});
});

test('same package with distinct grants remains independently revocable', () => {
  const base = {id:'reader', external:true, name:'Reader', package:'org.example.reader', scopes:['people']};
  const rows = connectedGrants([base, base, {...base,scopes:['dial']}, {...base,id:'reader-work'}, {id:'local'}]);
  assert.deepEqual(rows.map(a => [a.id,a.scopes]), [['reader',['people','dial']],['reader-work',['people']]]);
});

test('Sol Home pins retain order and exact location independently of the default location', () => {
  const row = {id:'thoth',name:'Thoth',device:'oak',location:'Oak',url:'http://example.invalid/'};
  const groups = [{choices:[row,{...row,device:'birch',location:'Birch',url:'',status:'Offline'}]}];
  const saved = ['birch:thoth','oak:thoth','oak:thoth','missing:thoth'];
  assert.deepEqual(homeEntries(saved,groups).map(a=>[a.name,a.url]),[['Thoth · Birch · Offline',''],['Thoth · Oak',row.url]]);
  assert.deepEqual(homeEntries(saved,[{choices:[{...row,name:'Reader'}]}]).map(a=>a.name),['Reader · Oak']);
  assert.deepEqual(homeEntries(saved,[]),[]);
});

import {packageRows, shortcutPNG} from '../android.js';

test('only verified local package rows group, preserving both grants and a previous pin', () => {
  const base = {id:'ares', external:true, package:'io.solarae.ares', cert:'a'.repeat(64), scopes:['people']};
  const rows = packageRows([base, {...base,id:'ares-mobile',scopes:['inbox']}, {...base,device:'oak'},
    {...base,device:'birch'}, {...base,id:'other',cert:'b'.repeat(64)}, {...base,id:'unbound',package:''}],
    [['ares-mobile','local']]);
  assert.equal(rows.length,5);
  assert.equal(rows[0].app.id,'ares-mobile');
  assert.deepEqual(rows[0].grants.map(a => [a.id,a.scopes]),[['ares',['people']],['ares-mobile',['inbox']]]);
});

test('hosted artwork accepts only the current authenticated app, host and version', async () => {
  const prior = window.fetch;
  let calls = 0;
  window.fetch = async (url, opts) => {
    calls++;
    assert.equal(url.origin, location.origin);
    assert.equal(opts.redirect, 'error');
    return new Response('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><circle cx="5" cy="5" r="5"/></svg>',
      {headers:{'Content-Type':'image/svg+xml'}});
  };
  try {
    const path = '/app-icons/thoth?v=2&device=oak';
    for (const icon of ['https://example.invalid/icon.svg','//other/icon',path+'&device=birch',path.replace('thoth','other'),
      path.replace('oak','birch'),path.replace('2','1')])
      assert.equal(await shortcutPNG({id:'thoth',version:'2',icon},'oak'),'');
    assert.equal(calls,0);
    const png = await shortcutPNG({id:'thoth',version:'2',icon:path},'oak');
    assert.ok(png.startsWith('iVBORw0KGgo'));
    assert.equal(calls,1);
  } finally { window.fetch = prior; }
});

test('unlisted Android app refreshes its icon and loses launch access without losing grants', () => {
  const native = {id:'measure', external:true, package:'net.test.rule', cert:'12'.repeat(32)};
  const rows = [native, {...native, id:'rule'}, {id:'notes'}];
  let version = 'first', present = true, checks = 0;
  const bridge = {
    isInstalledApp(pkg,cert) { checks++; return present && pkg === native.package && cert === native.cert; },
    packageIcon() { return version; },
  };
  refreshPackages(rows,bridge);
  assert.equal(checks,1);
  assert.equal(rows[1].icon,'data:image/png;base64,first');
  version = 'next';
  refreshPackages(rows,bridge);
  assert.equal(rows[0].icon,'data:image/png;base64,next');
  present = false;
  refreshPackages(rows,bridge);
  assert.deepEqual(rows.filter(a => !a.unavailable), [{id:'notes'}]);
  assert.equal(connectedGrants(rows).length,2);
  assert.ok(!rows[1].icon);
});

test('launcher snapshot carries the current hosted version and icon removal', async () => {
  const key = await deviceKey(oak.id);
  const row = {...app(key), version:'1.0.0', icon:'/app-icons/thoth'};
  const hosts = new Map([[oak.id,{key,rows:[row]}]]);
  const snapshot = () => hostedShortcuts([oak],hosts,port)[0];
  assert.equal(snapshot().hasIcon,true);
  delete row.icon;
  row.version = '2.0.0';
  assert.equal(snapshot().version,'2.0.0');
  assert.equal(snapshot().hasIcon,false);
});
