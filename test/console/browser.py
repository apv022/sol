"""Run python3 test/console/browser.py ./bin/sol [node-fixture-dir] on Linux.
Requires Python 3.10+, Python Playwright, Chromium, openssl and curl.
Use a disposable runner with free loopback ports 37371–37372, 37471–37472,
37377, 37379 and 39293. Set SOL_TEST_SCREENS for a screenshot parent directory.
Tor and I2P clients are simulated at their local Unix socket boundaries.
"""
import http.client
from pathlib import Path
import os, subprocess as sp, time, http.server, threading, json
from playwright.sync_api import sync_playwright
import tempfile
profile = tempfile.TemporaryDirectory(prefix='hs-', dir='/tmp')
root = Path(profile.name)
import sys, shutil
if not __debug__:
    raise SystemExit('Run with assertions enabled')
sol = str(Path(sys.argv[1]).resolve())
fixture = Path(sys.argv[2]).resolve() if len(sys.argv) > 2 else Path(__file__).resolve().with_name('node')
output = Path(tempfile.mkdtemp(prefix='browser-', dir=os.getenv('SOL_TEST_SCREENS')))
print('Screenshots', output)
os.chdir(output)
os.umask(0o077)
addr = {'origin': 37371, 'edge': 37372}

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
    cmd('origin', 'app', 'install', str(fixture))
    target = Path(status('edge')['cert_dir']) / 'docs.example.org'
    target.mkdir(exist_ok=True, parents=True)
    sp.run(['openssl', 'req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '30', '-subj', '/CN=docs.example.org', '-addext', 'subjectAltName=DNS:docs.example.org', '-out', str(target / 'fullchain.pem'), '-keyout', str(target / 'privkey.pem')], stderr=sp.DEVNULL, check=True)
    (root / 'html').mkdir(exist_ok=True)
    (root / 'html' / 'index.html').write_text('synthetic manual')
    svc = http.server.ThreadingHTTPServer(('127.0.0.1', 37379), lambda *args: http.server.SimpleHTTPRequestHandler(*args, directory=str(root / 'html')))
    draft = http.server.ThreadingHTTPServer(('127.0.0.1', 0), svc.RequestHandlerClass)
    for server in (draft, svc):
        threading.Thread(target=server.serve_forever, daemon=True).start()
    with sync_playwright() as pw:
        b = pw.chromium.launch(executable_path=shutil.which('chromium'), headless=True, args=['--no-sandbox', '--disable-background-networking', '--no-proxy-server'])
        windows = {}
        for role in addr:
            p = b.new_page(viewport={'width': 1140, 'height': 810} if role == 'origin' else {'width': 392, 'height': 844}, color_scheme='light' if role == 'origin' else 'dark')
            p.set_default_timeout(20000)
            p.on('pageerror', lambda e: errors.append(e))
            windows[role] = p
            p.goto('http://localhost:' + str(addr[role]) + '/?local=1#/settings')
            p.locator('#side a[href="#/console"]:visible, #tabs a[href="#/console"]:visible').click()
            p.locator('.console-overview').wait_for()
            if role == 'origin':
                p.locator('.console-nav a[href="#/console/nodes"]').click()

                def node(op):
                    p.locator('[data-hosting=node][data-app=gallery][data-op=' + op + ']').click()
                node('status')
                p.locator('[data-category=node-gallery] summary').click()
                p.get_by_text('Stopped', exact=True).wait_for()
                p.screenshot(path='node.png')
                node('start')
                p.locator('[data-yes]').click()
                p.get_by_text('Running · Healthy', exact=True).wait_for()
                assert not status(role)['services']
                node('health')
                p.locator('[data-op=stop]:enabled').wait_for()
                assert sp.check_output(['curl', '--noproxy', '*', '-fs', '--max-time', '3', 'http://127.0.0.1:39293/']) == b'public sample'
                node('stop')
                p.locator('[data-yes]').click()
                p.get_by_text('Stopped', exact=True).wait_for()
                assert not status(role)['services']
                print('PASS app node status/start/health/HTTP/stop without sharing')
                p.locator('.console-nav a[href="#/console/services"]').click()
                p.locator('[data-act=add-service]').first.click()
                sh = p.locator('[data-share-form]')
                sh.locator('[name=name]').fill('manual')
                sh.locator('[name=port]').fill(str(draft.server_port))
                sh.locator('[type=submit]').click()
                sh.wait_for(state='hidden')
                assert status(role)['services'][0]['name'] == 'manual'
                p.locator('[data-act=rm-service][data-id=manual]').wait_for()
                assert not p.locator('[data-act=add-onion]').count()
                edit = p.locator('[data-act=edit-service]')
                for cancel in (True, False):
                    edit.click()
                    assert sh.locator('[name=name]').is_editable() is False
                    assert sh.locator('[name=port]').input_value() == str(draft.server_port)
                    sh.locator('[name=port]').fill('37379')
                    p.screenshot(path='edit-service.png')
                    sh.locator('[type=submit]').click()
                    p.locator('[data-yes]').wait_for()
                    p.locator('sol-dialog:has([data-yes]) [data-no]' if cancel else '[data-yes]').click()
                    if cancel and sh.is_visible():
                        sh.locator('[data-no]').click()
                    sh.wait_for(state='hidden')
                    if not cancel:
                        p.get_by_text('manual · Port 37379', exact=False).first.wait_for()
                    saved = status(role)['services'][0]
                    assert saved['port'] == (draft.server_port if cancel else 37379)
                    assert saved['http'] and not saved['people'] and not status(role)['routes']
                print('PASS edit service cancel and confirm, no route or contact grant')
                for protocol in ('TCP', 'HTTP'):
                    cmd(role, 'service', 'edit', 'manual', '--http=' + str(protocol == 'HTTP').lower(), '--json')
                    p.get_by_text('manual · Port 37379 · ' + protocol, exact=False).first.wait_for()
                p.screenshot(path='services.png')
                print('UI website registered')
            p.locator('.console-nav a[href="#/console/gateway"]').click()
            p.locator('[data-gateway=origin]').wait_for()
            p.wait_for_timeout(200)
            p.screenshot(path=role + '-start.png')
            p.locator('[data-gateway=' + role + ']').click()
            form = p.locator('form.gw-form')
            form.locator('[name=domain]').fill('docs.example.org')
            form.locator('select[name=contact]').select_option('0')
            if role == 'origin':
                form.locator('[name=service]').select_option('manual')
            else:
                form.locator('[name=service]').fill('manual')
                form.locator('[name=listen]').fill('127.0.0.1:37377')
            p.wait_for_timeout(400)
            p.screenshot(path=role + '-form.png')
            form.locator('[type=submit]').click()
            p.locator('[data-gateway=edit]').click()
            assert not form.locator('[name=domain]').is_editable()
            form.get_by_text('To change the domain', exact=False).wait_for()
            assert form.locator('[name=service]').input_value() == 'manual'
            form.locator('[name=prefix]').fill('/docs')
            form.locator('[type=submit]').click()
            p.locator('form.gw-form').wait_for(state='hidden')
            assert status(role)['routes'][0]['prefix'] == '/docs'
            p.locator('[data-gateway=edit]').click()
            form.locator('[name=prefix]').fill('/')
            form.locator('[type=submit]').click()
            p.locator('form.gw-form').wait_for(state='hidden')
            p.locator('[data-gateway=resume]').click()
            p.wait_for_timeout(3900)
            p.screenshot(path=role + '-confirm.png')
            p.locator('[data-yes]').click()
            p.locator('[data-gateway=pause]').wait_for()
            p.reload()
            p.locator('[data-gateway=pause]').wait_for()
            p.locator('[data-gateway=check]').click()
            p.locator('.gw-route').get_by_text('Last check', exact=False).wait_for()
            print('checked', role, p.locator('.gw-route .row-sub').nth(2).text_content())
            p.wait_for_timeout(250)
            p.screenshot(path=role + '-verified.png')
            if role == 'edge':
                p.set_viewport_size({'width': 320, 'height': 635})
                p.locator('.gw-route details summary').click()
                p.wait_for_timeout(350)
                assert p.evaluate('document.body.scrollWidth <= innerWidth')
                p.screenshot(path='small.png')

        def fetch():
            return sp.run(['curl', '--noproxy', '*', '--resolve', 'docs.example.org:37377:127.0.0.1', '--cacert', str(target / 'fullchain.pem'), '-fs', '--max-time', '8', 'https://docs.example.org:37377/'], capture_output=True, text=True).stdout
        assert fetch() == 'synthetic manual'
        p = windows['origin']
        p.locator('.console-nav a[href="#/console/routes"]').click()
        p.locator('[data-hosting=onion]').wait_for()

        def shot(name):
            p.wait_for_timeout(260)
            assert p.locator('main').evaluate('(el)=>el.scrollWidth <= el.clientWidth+1')
            p.screenshot(path=name + '.png')
        shot('hosting')

        def control(op, id):
            return p.locator('[data-hosting=' + op + '][data-id=' + id + ']')
        import base64, hashlib, socket
        data = bytes(range(32))
        onion = base64.b32encode(data + hashlib.sha3_256(b'.onion checksum' + data + b'\x03').digest()[:2] + b'\x03').decode().lower() + '.onion'
        i2p = base64.b32encode(data).decode().lower().rstrip('=') + '.b32.i2p'

        def request(id, addr):
            row = p.locator('section[aria-label=' + id + ']')
            sock = row.locator('details code').first.text_content()
            assert Path(sock).resolve().is_relative_to(root)
            con = http.client.HTTPConnection('localhost', timeout=3)
            con.sock = socket.socket(socket.AF_UNIX)
            con.sock.settimeout(3)
            con.sock.connect(sock)
            con.request('GET', '/', headers={'Host': addr})
            res = con.getresponse()
            if res.status == 200:
                assert res.read() == b'synthetic manual'
            con.close()
            return res.status

        def save(form):
            form.locator('[type=submit]').click()
            try:
                form.wait_for(state='hidden', timeout=10000)
            except Exception:
                print('editor warning', form.locator('[role=alert]').text_content())
                raise
        for net, id, host in [('onion', 'books', onion), ('i2p', 'library', i2p)]:
            p.locator('[data-hosting=' + net + ']').click()
            form = p.locator('form.host-form')
            form.locator('[name=id]').fill(id)
            form.locator('[name=service]').select_option('manual')
            if net == 'i2p':
                form.locator('[name=access]').select_option('public')
                form.locator('[name=address]').fill(host)
            shot('editor-' + net)
            save(form)
            if net == 'onion':
                control('edit', id).click()
                form.locator('[name=address]').fill(host)
                form.locator('[name=limit]').fill('4')
                save(form)
                control('rotate', id).click()
                p.locator('[data-yes]').click()
                p.wait_for_timeout(500)
            control('resume', id).click()
            shot('confirm-' + net)
            p.locator('[data-yes]').click()
            control('pause', id).wait_for()
            control('check', id).click()
            p.get_by_text('Last local check', exact=False).wait_for()
            print(net, 'local check passed')
        assert request('books', onion) == 403
        assert request('library', i2p) == 200
        assert fetch() == 'synthetic manual'
        p.reload()
        control('pause', 'books').wait_for()
        control('pause', 'library').wait_for()
        p.locator('[data-act=add-onion]').wait_for()
        p.locator('.console-nav a[href="#/console"]').click()
        p.locator('.console-overview').wait_for()
        overview = json.loads(cmd('origin', 'console', 'overview', '--json'))
        assert [r['domain'] for r in overview['gateway']['routes']] == ['docs.example.org']
        assert {r['id'] for r in overview['hosting']['routes'] if r['enabled']} == {'books', 'library'}
        assert [s['name'] for s in overview['hosting']['services']] == ['manual']
        assert any(h['app'] == 'gallery' and h.get('node') for h in overview['hosting']['hints'])
        assert not overview['onions'] and not overview['tunnels']
        for size, width, height in [('desktop', 1280, 956), ('phone', 380, 840)]:
            p.set_viewport_size({'width': width, 'height': height})
            for scheme in ('light', 'dark'):
                p.goto(f'http://localhost:{addr["origin"]}/?local=1&theme={scheme}#/console')
                p.locator('.console-overview').wait_for()
                p.locator('[data-hosting=refresh]').click()
                p.wait_for_function("scheme => document.documentElement.dataset.theme === scheme", arg=scheme)
                panel = p.locator('.console-overview')
                panel.get_by_text('3 enabled', exact=False).wait_for()
                assert panel.locator('.console-stat strong').all_text_contents() == ['1', '1', '1', '2']
                for label in ('books', 'library', 'docs.example.org/', 'manual'):
                    panel.get_by_text(label, exact=True).first.wait_for()
                p.evaluate('document.querySelector("main").scrollTop = 0')
                p.evaluate('window.scrollTo(0,0)')
                shot(f'overview-{size}-{scheme}')
                assert p.locator('.console-nav [aria-current=page]').get_attribute('href') == '#/console'
                if size == 'phone':
                    assert p.locator('.console-nav a, .console-stat').evaluate_all('''links => links.every(a => {
                        const rect = a.getBoundingClientRect();
                        return rect.height >= 44 && rect.left >= 0 && rect.right <= innerWidth &&
                            a.scrollWidth <= a.clientWidth + 1;
                    })''')
        panel.get_by_text('library', exact=True).click()
        p.locator('[data-console-item=library]:focus').wait_for()
        assert p.evaluate('location.hash') == '#/console/routes'
        p.go_back()
        p.locator('.console-overview').wait_for()
        for path, selector in [('settings/hosting','.console-overview'),
                               ('settings/gateway','[data-gateway=pause]'),
                               ('sharing','[data-act=rm-service][data-id=manual]')]:
            p.goto(f'http://localhost:{addr["origin"]}/?local=1&theme=light#/{path}')
            p.reload()
            p.locator(selector).wait_for()
            p.locator('.console-nav').wait_for()
        print('PASS legacy links and Console navigation')
        p.locator('.console-nav a[href="#/console/routes"]').click()
        control('pause', 'books').wait_for()
        p.set_viewport_size({'width': 1180, 'height': 980})
        shot('three')
        p.locator('[data-category=events-books] summary').click()
        p.locator('[data-category=events-books]').get_by_text('403').wait_for()
        p.locator('[aria-label=books]').scroll_into_view_if_needed()
        shot('requests')
        p.set_viewport_size({'width': 360, 'height': 800})
        p.locator('[data-category=router-library] summary').click()
        p.locator('[data-category=router-library]').scroll_into_view_if_needed()
        shot('setup-phone')
        def overlay(id):
            routes = json.loads(cmd('origin', 'console', 'status', '--json'))['routes']
            return next(route for route in routes if route['id'] == id)
        assert overlay('books')['enabled'] and overlay('books')['limit'] == 4
        assert overlay('library')['access'] == 'public'
        cmd('origin', 'console', 'pause', '--id', 'books', '--json')
        control('edit', 'books').wait_for()
        assert not overlay('books')['enabled']
        assert request('library', i2p) == 200
        cmd('origin', 'console', 'resume', '--id', 'books', '--confirm', 'books', '--json')
        control('pause', 'books').wait_for()
        assert request('books', onion) == 403
        print('PASS browser edits visible to CLI and CLI pause/resume reflected in UI without reload')
        control('pause', 'books').click()
        control('edit', 'books').click()
        assert p.locator('.host-form [name=service]').get_attribute('readonly') is not None
        p.locator('.host-form [data-no]').click()
        assert request('library', i2p) == 200
        for id in ('books', 'library'):
            control('remove', id).click()
            p.locator('[data-yes]').click()
            control('remove', id).wait_for(state='hidden')
        assert fetch() == 'synthetic manual'
        print('PASS three independent routes, socket 403/200, HTTPS, refresh, events, mobile, pause and removal')
        p.locator('.console-nav a[href="#/console/gateway"]').click()
        p = windows['origin']
        p.locator('[data-gateway=pause]').click()
        p.locator('[data-gateway=edit]').wait_for()
        assert not fetch()
        p.locator('[data-gateway=resume]').click()
        p.locator('[data-yes]').click()
        p.locator('[data-gateway=pause]').wait_for()
        assert fetch() == 'synthetic manual'
        stop('edge')
        time.sleep(1)
        print('offline peer count', len(status('origin')['peers']))
        assert len(status('origin')['peers']) == 1
        assert status('origin')['routes'][0]['state'] == 'offline'
        p.reload()
        p.locator('[data-gateway=pause]').wait_for()
        p.screenshot(path='offline.png')
        start('edge')
        for i in range(50):
            if status('origin')['routes'][0]['state'] == 'ready':
                break
            time.sleep(0.4)
        assert fetch() == 'synthetic manual'
        for role in addr:
            p = windows[role]
            p.reload()
            p.locator('[data-gateway=remove]').click()
            p.locator('[data-yes]').click()
            p.locator('[data-gateway=remove]').wait_for(state='hidden')
            assert not status(role)['routes']
            assert not fetch()
        p = windows['origin']
        p.locator('.console-nav a[href="#/console/services"]').click()
        remove = p.locator('[data-act=rm-service][data-id=manual]')
        remove.click()
        p.locator('[data-yes]').click()
        remove.wait_for(state='hidden')
        assert not status('origin')['services']
        assert not errors
        print('PASS paired local UI lifecycle')
procs = {}
errors = []
try:
    run()
except sp.CalledProcessError as e:
    raise RuntimeError('CLI') from None
finally:
    for role in list(procs):
        stop(role)
