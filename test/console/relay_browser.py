"""Run python3 test/console/relay_browser.py ./bin/sol on Linux.
Requires Python 3.10+, Python Playwright, Chromium, openssl and websockets 16.
Use a disposable runner with free loopback ports 38371–38372, 38471–38472,
38377, 38379. Set SOL_TEST_SCREENS for a screenshot parent directory.
Tor and I2P clients are simulated at their local Unix socket boundaries.
"""
import http.client
from pathlib import Path
import os, subprocess as sp, time, threading, json, sys, shutil
from playwright.sync_api import sync_playwright
import tempfile
profile = tempfile.TemporaryDirectory(prefix='hs-', dir='/tmp')
root = Path(profile.name)
if not __debug__:
    raise SystemExit('Run with assertions enabled')
sol = str(Path(sys.argv[1]).resolve())
output = Path(tempfile.mkdtemp(prefix='relay_browser-', dir=os.getenv('SOL_TEST_SCREENS')))
print('Screenshots', output)
os.chdir(output)
os.umask(0o077)
addr = {'origin': 38371, 'edge': 38372}

def cmd(role, *args):
    env = dict(PATH=os.environ['PATH'], SOL_NO_BROWSER='1', SOL_NOTIFY='off')
    env.update(HOME=str(root / role), SOL_DIR=str(root / role / 'data'))
    return sp.check_output([sol, *args], env=env, text=True, stderr=sp.PIPE, timeout=30).strip()

def status(role):
    return json.loads(cmd(role, 'gateway', 'status', '--json'))

def start(role):
    env = dict(PATH=os.environ['PATH'], SOL_NO_BROWSER='1', SOL_NOTIFY='off')
    env.update(HOME=str(root / role), SOL_DIR=str(root / role / 'data'))
    proc = sp.Popen([sol, 'run'], env=env, stdout=sp.DEVNULL, stderr=open(root / (role + '.log'), 'a'))
    procs[role] = proc
    for i in range(80):
        try:
            status(role)
            return
        except sp.CalledProcessError:
            time.sleep(0.15)
    raise Exception(role + ' did not start')

def stop(role):
    proc = procs.pop(role)
    proc.terminate()
    proc.wait(8)

def run():
    for role in addr:
        h = root / role
        h.mkdir(exist_ok=True)
        if not (h / 'data').exists():
            cmd(role, 'init', '--name', 'Garden' if role == 'origin' else 'Harbor', '--device', role, '--listen', '127.0.0.1:' + str(addr[role] + 100), '--transport', 'clearnet', '--ui', '127.0.0.1:' + str(addr[role]), '--files', str(h / 'files'))
        start(role)
    if not status('origin')['peers']:
        link = cmd('origin', 'invite')
        cmd('edge', 'pair', link)
    time.sleep(1.5)
    for role in addr:
        s = status(role)
        print(role, 'contacts', len(s['peers']), 'services', len(s['services'] or []), 'routes', len(s['routes']))
        assert not s['routes']

    target = Path(status('edge')['cert_dir']) / 'docs.example.org'
    target.mkdir(exist_ok=True, parents=True)
    sp.run(['openssl', 'req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '30', '-subj', '/CN=docs.example.org', '-addext', 'subjectAltName=DNS:docs.example.org', '-out', str(target / 'fullchain.pem'), '-keyout', str(target / 'privkey.pem')], stderr=sp.DEVNULL, check=True)
    import socket, ssl, hashlib
    from websockets.sync.server import serve
    from websockets.sync.client import connect, unix_connect
    def relay(ws):
        assert ws.request.path == '/feed'
        assert 'X-Sol-Access' not in ws.request.headers
        for message in ws:
            assert message == '["REQ","synthetic",{}]'
            ws.send('["EOSE","synthetic"]')

    tls = ssl.create_default_context(cafile=str(target/'fullchain.pem'))

    def exchange(token='', path='/feed', unix='', address='', deny=False):
        options = dict(proxy=None, compression=None, open_timeout=8, close_timeout=2)
        if unix:
            assert Path(unix).resolve().is_relative_to(root)
            sock = socket.socket(socket.AF_UNIX)
            sock.settimeout(6)
            sock.connect(unix)
            uri = 'ws://' + address + path
        else:
            sock = socket.create_connection(('127.0.0.1',38377),timeout=6)
            uri = 'wss://docs.example.org:38377' + path
            options['ssl'] = tls
        if token:
            options['additional_headers'] = {'X-Sol-Access': token}
        if deny:
            if not unix:
                sock = tls.wrap_socket(sock, server_hostname='docs.example.org')
            conn = http.client.HTTPConnection(address or 'docs.example.org:38377')
            conn.sock = sock
            headers = dict(options.get('additional_headers', {}))
            headers.update({'Connection':'Upgrade', 'Upgrade':'websocket',
                            'Sec-WebSocket-Version':'13','Sec-WebSocket-Key':'dGhlIHNhbXBsZSBub25jZQ=='})
            try:
                conn.request('GET', path, headers=headers)
                assert conn.getresponse().status == 403
            finally:
                conn.close()
            return
        client = unix_connect if unix else connect
        with client(uri=uri, sock=sock, **options) as ws:
            ws.send('["REQ","synthetic",{}]')
            assert ws.recv(timeout=8) == '["EOSE","synthetic"]'

    with serve(relay, '127.0.0.1', 38379, compression=None) as server, sync_playwright() as pw:
        threading.Thread(target=server.serve_forever,daemon=True).start()
        b=pw.chromium.launch(executable_path=shutil.which('chromium'),headless=True,
                             args=['--disable-background-networking','--no-proxy-server'])
        windows={}
        errors=[]
        for role in addr:
            p=b.new_page(viewport={'width':1100,'height':950} if role=='origin' else {'width':380,'height':860},
                         color_scheme='light' if role=='origin' else 'dark', permissions=['clipboard-read','clipboard-write'])
            p.on('pageerror',lambda e:errors.append(e))
            p.set_default_timeout(15000)
            windows[role]=p
            p.goto('http://localhost:'+str(addr[role])+'/?local=1#/settings')
            p.locator('#side a[href="#/console"]:visible, #tabs a[href="#/console"]:visible').click()
            p.locator('.console-overview').wait_for()
            if role=='origin':
                p.locator('[data-act=add-service]').first.click()
                sh=p.locator('[data-share-form]')
                sh.locator('[name=name]').fill('archive')
                sh.locator('[name=port]').fill('38379')
                sh.locator('[type=submit]').click()
                sh.wait_for(state='hidden')
            p.locator('.console-nav a[href="#/console/gateway"]').click()
            p.locator('[data-gateway='+role+']').click()
            form=p.locator('form.gw-form')
            form.locator('[name=domain]').fill('docs.example.org')
            form.locator('select[name=contact]').select_option('0')
            if role=='origin':
                form.locator('[name=service]').select_option('archive')
            else:
                form.locator('[name=service]').fill('archive')
                form.locator('[name=listen]').fill('127.0.0.1:38377')
            form.locator('[name=mode]').select_option('nostr-private')
            form.locator('[name=prefix]').fill('/feed')
            p.get_by_text('Exact WebSocket path',exact=True).wait_for()
            p.wait_for_timeout(300)
            p.screenshot(path=role+'-private.png')
            if role=='origin':
                form.locator('[data-token]').click()
                p.get_by_text('Client token copied once',exact=False).wait_for()
                token=p.evaluate('navigator.clipboard.readText()')
                digest='sha256:'+hashlib.sha256(token.encode()).hexdigest()
                assert len(token)==64 and form.locator('[name=digest]').input_value()==digest
                assert token not in p.content()
                p.evaluate("navigator.clipboard.writeText('')")
            else:
                form.locator('[name=digest]').fill(digest)
            form.locator('[type=submit]').click()
            p.locator('[data-gateway=resume]').wait_for()
            assert status(role)['routes'][0]['access_hash']==digest[7:]
            if role=='origin':
                p.locator('.gw-route summary').click()
                p.locator('[data-gateway=digest]').click()
                assert p.evaluate('navigator.clipboard.readText()')==digest
            p.locator('[data-gateway=resume]').click()
            p.locator('[data-yes]').click()
            p.locator('[data-gateway=pause]').wait_for()
            p.reload()
            p.locator('[data-gateway=pause]').wait_for()
            p.wait_for_timeout(300)
            p.screenshot(path=role+'-route.png')
        exchange(deny=True)
        exchange(token,'/feed/sub',deny=True)
        exchange(token)
        print('PASS generated private WSS paired grant and edge, no plaintext in UI, exact path and header enforced')
        for p in windows.values():
            p.locator('[data-gateway=pause]').click()
            p.locator('[data-gateway=edit]').click()
            p.locator('[name=mode]').select_option('nostr-public')
            p.locator('form.gw-form [type=submit]').click()
            p.locator('[data-gateway=resume]').click()
            p.locator('sol-dialog').get_by_text('reads and writes',exact=False).wait_for()
            p.locator('[data-yes]').click()
            p.locator('[data-gateway=pause]').wait_for()
        exchange()
        print('PASS edited public WSS supports native subscription')
        p=windows['origin']
        p.locator('.console-nav a[href="#/console/routes"]').click()
        for net,host in [('onion','aaaqeayeaudaocajbifqydiob4ibceqtcqkrmfyydenbwha5dyp3kead.onion'),
                         ('i2p','aaaqeayeaudaocajbifqydiob4ibceqtcqkrmfyydenbwha5dypq.b32.i2p')]:
            p.locator('[data-hosting='+net+']').click()
            form=p.locator('form.host-form')
            form.locator('[name=id]').fill(net)
            form.locator('[name=service]').select_option('archive')
            form.locator('[name=address]').fill(host)
            form.locator('[name=mode]').select_option('nostr')
            if net=='i2p':
                form.locator('[name=access]').select_option('public')
            form.locator('[name=prefix]').fill('/feed')
            p.wait_for_timeout(300)
            p.screenshot(path=net+'-form.png')
            form.locator('[type=submit]').click()
            row=p.locator('section[aria-label='+net+']')
            row.locator('[data-hosting=resume]').click()
            p.locator('[data-yes]').click()
            row.locator('[data-hosting=pause]').wait_for()
            row.locator('[data-category=router-'+net+'] summary').click()
            sock=row.locator('details code').first.text_content()
            if net=='onion':
                key_path=Path(row.locator('details code').nth(1).text_content())
                assert key_path.resolve().is_relative_to(root)
                exchange(unix=sock,address=host,deny=True)
                exchange(key_path.read_text(),unix=sock,address=host)
            else:
                exchange(unix=sock,address=host)
            row.scroll_into_view_if_needed()
            p.wait_for_timeout(250)
            p.screenshot(path=net+'-route.png')
            print('PASS',net,'relay subscription using local router socket')
        assert not errors
        b.close()
        server.shutdown()
procs={}
try:
    run()
except sp.CalledProcessError:
    raise RuntimeError('CLI operation failed') from None
finally:
    for role in list(procs):
        stop(role)
