"""python3 test/console/cli.py ./bin/sol. Synthetic, offline router clients only."""
import contextlib
import http.client
import http.server
import json
import os
from pathlib import Path
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import time

SOL = str(Path(sys.argv[1]).resolve())
ONION = 'aaaqeayeaudaocajbifqydiob4ibceqtcqkrmfyydenbwha5dyp3kead.onion'
I2P = 'aaaqeayeaudaocajbifqydiob4ibceqtcqkrmfyydenbwha5dypq.b32.i2p'
if not __debug__:
    raise SystemExit("Run with assertions enabled")


class Web(http.server.BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_GET(self):
        body = (self.server.name + ':' + self.headers['Host']).encode()
        if self.headers.get('X-Sol-Access') or self.headers.get('X-Forwarded-For'):
            self.send_error(403)
            return
        self.send_response(200)
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)


def request(route, host, key='', path='/site'):
    c = http.client.HTTPConnection(host, timeout=4)
    c.sock = socket.socket(socket.AF_UNIX)
    c.sock.settimeout(4)
    c.sock.connect(route['socket'])
    h = {'X-Forwarded-For': '192.0.2.1'}
    if key:
        h['X-Sol-Access'] = key
    c.request('GET', path, headers=h)
    r = c.getresponse()
    result = (r.status, r.read().decode())
    c.close()
    return result


def test(home, stack):
    env = dict(HOME=home, SOL_NOTIFY='off', SOL_NO_BROWSER='1', PATH=os.environ['PATH'])
    profile = Path(home, 'lab')

    def cli(*args, fail=False):
        p = subprocess.run([SOL, *args, '--dir', profile], capture_output=True,
                           timeout=15, env=env)
        if bool(p.returncode) != fail:
            raise RuntimeError(f'{args[:2]} {p.returncode}: {p.stderr[:180]}')
        return p.stdout

    def console(op, id=None, *args, fail=False):
        params = [] if id is None else ['--id', id]
        if id and op not in ('check', 'pause'):
            params += ['--confirm', id]
        out = cli('console', op, *params, *args, '--json', fail=fail)
        if not fail:
            return json.loads(out)

    def stage(id, addr, service='site', *extra, fail=False):
        return console('set', id, '--network', 'i2p' if addr == I2P else 'onion',
                       '--address', addr, '--service', service, '--prefix', '/site',
                       '--mode', 'read', '--access', 'public' if id == 'open' else 'private',
                       *extra, fail=fail)

    def start():
        p = subprocess.Popen([SOL, 'run', '--dir', profile], stdout=log, stderr=log, env=env)

        def stop():
            if p.poll() is None:
                p.send_signal(signal.SIGINT)
                assert p.wait(10) == 0
        stack.callback(stop)
        for _ in range(140):
            if subprocess.run([SOL, 'status', '--dir', profile], capture_output=True,
                              env=env, timeout=5).returncode == 0:
                return stop
            assert p.poll() is None
            time.sleep(.1)
        raise TimeoutError('daemon start')

    log = stack.enter_context(open(Path(home, 'sol.log'), 'wb'))
    cli('init', '--name', 'Test', '--device', 'Host', '--transport', 'clearnet',
        '--listen', '127.0.0.1:0', '--ui', '127.0.0.1:0', '--files', str(Path(home, 'files')))
    stop = start()
    for _ in range(50):
        if console("status")["supported"]:
            break
        time.sleep(.1)
    else:
        raise RuntimeError(console("status")["issue"])
    fixture = Path(home, 'fixture')
    shutil.copytree(Path(__file__).with_name('node'), fixture)
    manifest = fixture / 'app.json'
    meta = json.loads(manifest.read_text())
    with socket.socket() as sock:
        sock.bind(('127.0.0.1', 0))
        node_port = sock.getsockname()[1]
    meta['operator']['node']['port'] = node_port
    manifest.write_text(json.dumps(meta))

    def node(operation, fail=False):
        return console('node', None, '--app', 'gallery', '--confirm', 'gallery',
                       '--operation', operation, fail=fail)

    def ready():
        for _ in range(40):
            try:
                return node('status')
            except RuntimeError:
                time.sleep(.15)
        return node('status')

    cli('app', 'install', fixture)
    assert not ready()['running']
    assert console('status')['hints'][0]['node']['port'] == node_port
    cli('do', 'gallery.start', fail=True)
    cli('do', 'gallery.browse', '--json')
    assert not node('status')['running']
    assert node('start')['healthy']
    assert not console('status')['routes'] and not console('status')['services']
    cli('service', 'add', 'albums', str(node_port), '--http')
    node('stop', fail=True)
    assert not console('status')['routes']
    cli('service', 'remove', 'albums')
    meta['version'] = '1.0.1'
    manifest.write_text(json.dumps(meta))
    cli('app', 'install', fixture)
    assert ready()['running'] and node('health')['healthy']
    assert not node('stop')['running']
    print('PASS optional SDK node install, direct action denied, owner start, no implicit grant, app upgrade, health, stop')
    for name in ('other', 'site'):
        web = stack.enter_context(http.server.ThreadingHTTPServer(('127.0.0.1', 0), Web))
        web.name = name
        threading.Thread(target=web.serve_forever, daemon=True).start()
        stack.callback(web.shutdown)
        port = str(web.server_port)
        cli('service', 'add', name, port, '--http')
    cli('service', 'add', 'raw', port, fail=False)
    stage('alpha', ONION, 'raw', fail=True)
    stage('alpha', 'elsewhere.example', fail=True)
    stage('alpha', ONION, 'site', '--limit', '0', fail=True)
    stage('alpha', ONION, 'site', '--dry-run')
    assert not console('status')['routes'] and not (profile / 'console.json').exists()
    setup = stage('alpha', '')
    assert setup['state'] == 'setup'
    console('resume', 'alpha', fail=True)
    a = stage('alpha', ONION)
    stage('other', ONION, 'other', fail=True)
    stage('alpha', ONION, 'other', fail=True)
    b = stage('open', I2P)
    assert a['state'] == b['state'] == 'paused'
    assert a['socket'] == setup['socket'] and a['socket'] != b['socket']
    assert not Path(a['socket']).exists()
    keyfile = Path(a['token_file'])
    key = keyfile.read_text()
    assert keyfile.stat().st_mode & 0o777 == 0o600
    assert key not in json.dumps(console('status')) + (profile / 'console.json').read_text()
    assert 'connected' in console('check', 'alpha')['detail']
    print('PASS registrations, dry run, offline setup, duplicate and changed identity rejected')
    for id in ['alpha', 'open']:
        assert console('resume', id)['state'] == 'listening'
    stage('alpha', ONION, fail=True)
    console('rotate', 'alpha', fail=True)
    assert request(a, ONION)[0] == 403
    assert request(a, I2P, key)[0] == 421
    assert request(a, ONION, key, '/other')[0] == 400
    assert request(a, ONION, key) == (200, 'site:' + ONION)
    assert request(b, I2P) == (200, 'site:' + I2P)
    assert request(b, ONION)[0] == 421
    stats = console('check', 'alpha')
    assert stats['events'] and stats['requests'] == 4 and stats['bytes_out'] > 0 and stats['since']
    stop()
    stop = start()
    for _ in range(50):
        if console("status")["supported"]:
            break
        time.sleep(.1)
    else:
        raise RuntimeError(console("status")["issue"])
    assert request(a, ONION, key)[0] == 200
    assert request(b, I2P)[0] == 200
    print('PASS two routes on one service, authentication, path, Host, secret stripping, restart')
    keyfile.chmod(0o644)
    assert request(a, ONION, key)[0] == 503
    console('pause', 'alpha')
    keyfile.unlink()
    console('resume', 'alpha', fail=True)
    console('rotate', 'alpha')
    new = keyfile.read_text()
    assert new != key
    console('resume', 'alpha')
    assert request(a, ONION, key)[0] == 403
    assert request(a, ONION, new)[0] == 200
    console('remove', 'open')
    assert not Path(b['socket']).exists()
    b = stage('open', I2P, 'other', '--rate', '1')
    console('resume', 'open')
    assert request(b, I2P) == (200, 'other:' + I2P)
    assert request(b, I2P)[0] == 429
    web.shutdown()
    web.server_close()
    assert 'unreachable' in console('check', 'alpha')['detail']
    cli('service', 'remove', 'site')
    cli('service', 'add', 'site', port, '--http')
    console('resume', 'alpha', fail=True)
    stage('alpha', ONION, fail=True)
    assert not Path(a['socket']).exists() and Path(b['socket']).exists()
    console('remove', 'alpha')
    assert not keyfile.exists()
    console('remove', 'open')
    stop()
    assert key.encode() not in Path(home, 'sol.log').read_bytes()
    print('PASS permission drift, rotation, isolation, throttling, offline, revoke and re-add denied')


with tempfile.TemporaryDirectory() as home, contextlib.ExitStack() as stack:
    test(home, stack)
