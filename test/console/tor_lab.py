"""Run only under tor_lab.sh. Tor's hs-v3-min test network has no exits."""
import contextlib
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import time

from websockets.sync.client import connect
from websockets.sync.server import serve
from websockets.exceptions import ConnectionClosed, InvalidStatus

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'gateway'))
from cli import Node, isolated, run

source = Path(sys.argv[2]).resolve()


def socks(host):
    # SOCKS5 domain form. No host resolution outside the isolated Tor client.
    s = socket.create_connection(('127.0.0.1', 9007), timeout=10)
    try:
        s.sendall(b'\x05\x01\x00')
        assert s.recv(2, socket.MSG_WAITALL) == b'\x05\x00'
        s.sendall(b'\x05\x01\x00\x03' + bytes([len(host)]) + host.encode() + b'\x00\x50')
        reply = s.recv(10, socket.MSG_WAITALL)
        if len(reply) != 10 or reply[:2] != b'\x05\x00':
            raise OSError('not connected')
        return s
    except BaseException:
        s.close()
        raise


def lab(stack):
    def stub(connection):
        assert not connection.request.headers.get('X-Sol-Access')
        try:
            for msg in connection:
                assert msg == '["REQ","probe",{}]'
                connection.send('["EOSE","probe"]')
        except ConnectionClosed:
            pass

    relay = stack.enter_context(serve(stub, '127.0.0.1', 0))
    threading.Thread(target=relay.serve_forever, daemon=True).start()
    stack.callback(relay.shutdown)
    home = Node('home')
    home.start()
    stack.callback(home.stop)
    home.cli('service', 'add', 'lab', str(relay.socket.getsockname()[1]), '--http')

    def action(op, *args):
        return json.loads(home.cli('console', op, '--id', 'tor', '--json', *args))

    def stage(address):
        return action('set', '--service', 'lab', '--prefix', '/', '--network', 'onion',
                      '--mode', 'nostr', '--access', 'private', '--confirm', 'tor',
                      '--address', address)

    # Real isolated i2pd ingress bridge. Emulate just the local i2pd side.
    name = 'a' * 52 + '.b32.i2p'
    def eepsite(op, *args):
        return json.loads(home.cli('console', op, '--id', 'eep', '--json', *args))

    row = eepsite('set', '--service', 'lab', '--network', 'i2p', '--mode', 'nostr',
                  '--access', 'private', '--prefix', '/', '--confirm', 'eep', '--address', name)
    plan = row['instructions'].splitlines()
    bridge = next(line.split() for line in plan if line.startswith('socat '))
    target = next(line[7:] for line in plan if line.startswith('host = '))
    port = int(next(line[7:] for line in plan if line.startswith('port = ')))
    assert target.startswith('127.') and bridge[-1] == 'UNIX-CONNECT:' + row['socket']
    eepsite('resume', '--confirm', 'eep')
    with subprocess.Popen(bridge) as adapter:
        try:
            for _ in range(60):
                assert adapter.poll() is None
                try:
                    c = socket.create_connection((target, port), timeout=2)
                    break
                except ConnectionRefusedError:
                    time.sleep(.05)
            else:
                raise RuntimeError('bridge not ready')
            headers = {'X-Sol-Access': Path(row['token_file']).read_text()}
            with connect('ws://' + name + '/', sock=c, proxy=None,
                         close_timeout=2, additional_headers=headers) as client:
                client.send('["REQ","probe",{}]')
                assert client.recv(timeout=5) == '["EOSE","probe"]'
                eepsite('remove', '--confirm', 'eep')
                try:
                    client.recv(timeout=5)
                    raise AssertionError('bridge survived revocation')
                except ConnectionClosed:
                    print('PASS isolated i2pd TCP bridge through private Sol relay and revoke (router simulated)')
        finally:
            adapter.terminate()

    setup = stage('')
    root = Path.cwd() / 'chutney'
    shutil.copytree(source, root, ignore=shutil.ignore_patterns('net', '.git', '__pycache__'))
    # Chutney normally points the test service at its own TCP verifier.
    # Change only that target in the isolated copy to Sol's Unix socket.
    template = root / 'lib/chutney/tor/torrc.py'
    text = template.read_text()
    begin = text.index('        res += (\n            "HiddenServicePort"')
    end = text.index('        # v3', begin)
    template.write_text(text[:begin] + '        res += "HiddenServicePort 80 unix:' +
                        setup['socket'] + '\\n"\n' + text[end:])

    def chutney(*args):
        subprocess.run(['./chutney', *args], cwd=root, check=True, timeout=180)

    chutney('init', '--net', 'hs-v3-min')
    stack.callback(chutney, 'stop')
    chutney('bootstrap')
    hosts = list((root / 'net').rglob('hostname'))
    assert len(hosts) == 1, hosts
    host = hosts[0].read_text().strip()
    assert setup['socket'] == stage(host)['socket']
    row = action('resume', '--confirm', 'tor')
    token = Path(row['token_file']).read_text()

    def dial(key):
        s = socks(host)
        try:
            return connect('ws://' + host + '/', sock=s, proxy=None, open_timeout=10,
                           close_timeout=2, additional_headers={'X-Sol-Access': key})
        except BaseException:
            s.close()
            raise

    deadline = time.monotonic() + 120
    while True:
        try:
            client = dial(token)
            break
        except OSError:
            if time.monotonic() > deadline:
                raise
            time.sleep(2)
    with client:
        client.send('["REQ","probe",{}]')
        assert client.recv(timeout=10) == '["EOSE","probe"]'
        print('PASS Tor v3 private lab SOCKS to exact Unix socket and WebSocket round trip')
        try:
            dial('wrong')
            raise AssertionError('bad credential accepted')
        except InvalidStatus as exc:
            assert exc.response.status_code == 403
        action('pause')
        try:
            client.recv(timeout=10)
            raise AssertionError('connection survived pause')
        except ConnectionClosed:
            print('PASS denied invalid token and cut active circuit stream')


if not __debug__ or os.getpid() != 1 or socket.if_nameindex() != [(1, 'lo')]:
    raise SystemExit('requires an isolated PID/network namespace with only loopback')
# Reap Chutney's daemonized grandchildren so status checks see exited routers.
child = os.fork()
if child:
    while True:
        pid, status = os.wait()
        if pid == child:
            sys.exit(os.waitstatus_to_exitcode(status))
with tempfile.TemporaryDirectory(dir='/tmp') as tmp, contextlib.ExitStack() as stack:
    isolated(lab, stack, tmp)
