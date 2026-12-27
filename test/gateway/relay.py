"""Invoked by test/console/relay.sh. Only loopback and disposable data."""
import contextlib
import hashlib
from pathlib import Path
import secrets
import selectors
import subprocess
import sys
import tempfile

from cli import BIND, DOMAIN, EDGE, Node, eventually, isolated, port, run

PROBE = Path(sys.argv[2]).resolve()
NIP11 = sys.argv[3] == "yes"
DOMAIN_ARGS = ["--domain", DOMAIN]


def start(stack, *args, data=b""):
    child = stack.enter_context(subprocess.Popen(
        args, stdin=subprocess.PIPE, stdout=subprocess.PIPE))
    stack.callback(child.terminate)
    child.stdin.write(data)
    child.stdin.close()
    with selectors.DefaultSelector() as selector:
        selector.register(child.stdout, selectors.EVENT_READ)
        assert selector.select(10), "probe startup timeout"
    return child, child.stdout.readline().strip()


def drill(stack):
    assert not EDGE, "relay probe uses loopback only"
    https = str(port())
    _, upstream = start(stack, PROBE, "serve", https)
    assert upstream.isdigit()
    origin, edge = Node("origin"), Node("edge")
    peers = (origin, edge)
    for node in peers:
        stack.callback(node.stop)
        node.start()
    origin.cli("service", "add", "relay", upstream.decode(), "--http")
    origin.cli("pair", edge.cli("invite"))
    for node in peers:
        eventually("pair", lambda: node.gateway("status")["peers"])
    assert origin.gateway("status")["person"] != edge.gateway("status")["person"]
    cert_dir = Path(edge.gateway("status")["cert_dir"]).resolve() / DOMAIN
    cert_dir.mkdir(mode=0o700, parents=True)
    ca = cert_dir / "fullchain.pem"
    run("openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes",
        "-keyout", cert_dir / "privkey.pem", "-out", ca, "-days", "1",
        "-subj", "/CN=" + DOMAIN, "-addext", "subjectAltName=DNS:" + DOMAIN)

    def probe(op, token=b""):
        subprocess.run([PROBE, op, https, ca, PROBE.parent / "signer/event.json"],
                       input=token, timeout=25, check=True)

    def ready():
        eventually("matching grants", lambda: edge.gateway("check", *DOMAIN_ARGS)["state"] == "verified")

    def configure(mode, credential=b""):
        for node in peers:
            other = node.gateway("status")["peers"][0]
            extra = ["--listen", BIND + ":" + https] if node is edge else []
            if credential:
                extra += ["--access-hash", hashlib.sha256(credential).hexdigest()]
            result = node.gateway("set", *DOMAIN_ARGS, "--confirm", DOMAIN,
                                  "--role", node.role, "--service", "relay",
                                  "--peer", other["person"], "--device", other["device"],
                                  "--prefix", "/", "--mode", mode, *extra)
            assert not result["enabled"]
            node.gateway("resume", *DOMAIN_ARGS)
        ready()

    def interrupt(op, token=b""):
        with contextlib.ExitStack() as active:
            ws, response = start(active, PROBE, "hold", https, ca, data=token)
            assert response == b"connected"
            origin.gateway(op, *DOMAIN_ARGS)
            assert ws.wait(8) == 0, "active WSS session not revoked"
        probe("offline", token)

    for mode in ("read", "full"):
        configure(mode)
        probe("deny")
        for node in peers:
            node.gateway("pause", *DOMAIN_ARGS)
    print("PASS existing HTTP modes refused upgrades", flush=True)
    configure("nostr-public")
    probe("deny-path")
    if NIP11:
        probe("info")
    probe("publish")
    if (PROBE.parent / "signer/event.json").is_file():
        probe("solcrypt")
        probe("read")
        print("PASS disposable SolCrypt-signed public note stored and read back", flush=True)
    interrupt("pause")
    edge.gateway("pause", *DOMAIN_ARGS)
    print("PASS public signed NIP-01, NIP-42 challenge and active pause", flush=True)
    secret = secrets.token_hex(32).encode()
    configure("nostr-private", secret)
    probe("deny-path", secret)
    probe("deny")
    probe("deny", secrets.token_hex(32).encode())
    if NIP11:
        probe("denied-info")
        probe("info", secret)
        print("PASS public and gated NIP-11 metadata", flush=True)
    probe("publish", secret)
    for node in peers:
        node.stop()
    for node in peers:
        node.start()
    ready()
    probe("deny")
    if (PROBE.parent / "signer/event.json").is_file():
        probe("read", secret)
    probe("publish", secret)
    interrupt("remove", secret)
    edge.gateway("remove", *DOMAIN_ARGS)
    for node in peers:
        assert not node.gateway("status")["routes"]
        node.stop()
        assert secret not in Path(node.role + ".log").read_bytes()
    print("PASS private denial, signed event, restart, active revocation, no token in Sol logs")


with tempfile.TemporaryDirectory() as tmp, contextlib.ExitStack() as stack:
    isolated(drill, stack, tmp)
