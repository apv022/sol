"""python3 -B test/console/parity.py ./bin/sol. Two disposable loopback identities, no external routers."""
import contextlib
import hashlib
import http.client
import http.server
import json
import os
from pathlib import Path
import sys
import tempfile
import threading

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "gateway"))
from cli import Node, eventually, isolated, run, SOL


class Marker(http.server.BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_GET(self):
        self.send_response(200)
        self.end_headers()
        self.wfile.write(self.server.marker)


def drill(stack):
    if os.getenv("GATEWAY_TEST_EDGE") or os.getenv("GATEWAY_TEST_CLIENT"):
        raise RuntimeError("Use the loopback environment")
    # Offline generation must succeed before either profile exists.
    receipt = json.loads(run(SOL, "gateway", "credential", "--output", "private", "--json"))
    path = Path(receipt["token_file"])
    assert path == Path.cwd() / "private" / "access"
    assert path.stat().st_mode & 0o777 == 0o600
    assert path.parent.stat().st_mode & 0o777 == 0o700
    digest = hashlib.sha256(path.read_bytes()).hexdigest()
    assert receipt == {"token_file": str(path), "access_hash": digest}
    run(SOL, "gateway", "credential", "--output", "private", fail=True)
    assert hashlib.sha256(path.read_bytes()).hexdigest() == digest

    home, client = Node("home"), Node("client")
    for node in (home, client):
        stack.callback(node.stop)
        node.start()

    def read(node, *args):
        return json.loads(node.cli(*args, "--json"))

    def services():
        return read(home, "service", "list")

    def site(marker):
        server = stack.enter_context(http.server.ThreadingHTTPServer(("127.0.0.1", 0), Marker))
        server.marker = marker
        threading.Thread(target=server.serve_forever, daemon=True).start()
        stack.callback(server.shutdown)
        return server.server_port

    for group in ("service", "tunnel", "onion", "console", "gateway"):
        assert group in run(SOL, group, "--help")
    for group, action in (("console", "node"), ("gateway", "set"), ("console", "set"), ("onion", "host")):
        assert "--dry-run" in home.cli(group, action, "--help")
    assert read(home, "console", "overview")["hosting"]["routes"] == []
    home.cli("console", "overview", "--person", "remote", fail=True)
    home.cli("console", "node", "--app", "absent", "--operation", "start", "--confirm", "absent", fail=True)
    onion = ("onion", "host", "--name", "demo", "--port", "8080", "--onion-port", "80")
    assert read(home, *onion, "--dry-run")["would_host"]["onion_port"] == 80
    home.cli("onion", "list", "--person", "remote", fail=True)
    home.cli(*onion, fail=True)  # Tor disabled
    assert read(home, "onion", "remove", "--name", "demo", "--dry-run")["would_remove"] == "demo"
    assert not read(home, "onion", "list")
    print("PASS command help, local overview, denied node, raw onion dry runs and Tor-off refusal")

    home.cli("pair", client.cli("invite"))
    for node in (home, client):
        eventually("contact", lambda: read(node, "gateway", "status")["peers"])
    peer = read(home, "people")[0]
    owner = read(client, "people")[0]["id"]
    first, second = site(b"first"), site(b"second")
    s = read(home, "service", "add", "demo", str(first), "--http")
    assert s["port"] == first and s["http"] and not s["people"]
    target = home.gateway("status")["peers"][0]
    route = ("--domain", "private.example.test", "--confirm", "private.example.test",
             "--role", "origin", "--service", "demo", "--prefix", "/", "--mode", "nostr-private",
             "--peer", target["person"], "--device", target["device"], "--dry-run")
    home.gateway("set", *route, fail=True)
    preview = home.gateway("set", *route, "--access-hash", digest)
    assert preview["access_hash"] == digest and preview["mode"] == "nostr-private"
    assert not home.gateway("status")["routes"]
    print("PASS offline private credential, no overwrite, digest accepted in grant preview only")
    for bad in ((), ("--with", "missing"), ("--port", "0"), ("--with", peer["id"], "--clear-people"),
                ("--port", str(second), "--unrecognized")):
        home.cli("service", "edit", "demo", *bad, fail=True)
        assert services() == [s]
    for key in ("SOL_AGENT_KEY", "SOL_APP_TOKEN"):
        os.environ[key] = "not-a-key"
        try:
            home.cli("service", "edit", "demo", "--port", str(second), fail=True)
            home.cli("onion", "list", fail=True)
            home.cli("console", "overview", fail=True)
        finally:
            del os.environ[key]
        assert services() == [s]
    s = read(home, "service", "edit", "demo", "--with", peer["petname"])
    assert s["people"] == [peer["id"]] and s["http"] and s["port"] == first
    snap = read(home, "console", "overview")
    assert snap["gateway"]["services"] == snap["hosting"]["services"] == [s]
    print("PASS service CRUD validation, contact visibility, owner context and overview")
    eventually("shared", lambda: read(client, "people")[0]["shares_with_me"])
    t = read(client, "tunnel", "open", owner, "demo")
    assert read(client, "console", "overview")["tunnels"][0]["id"] == t["id"]

    def fetch():
        conn = http.client.HTTPConnection("127.0.0.1", t["port"], timeout=3)
        try:
            conn.request("GET", "/")
            resp = conn.getresponse()
            return resp.status, resp.read()
        except (OSError, http.client.HTTPException):
            return None
        finally:
            conn.close()

    eventually("first target", lambda: fetch() == (200, b"first"))
    s = read(home, "service", "edit", "--http=false", "demo", "--port", str(second))
    assert s["port"] == second and not s["http"] and s["people"] == [peer["id"]]
    eventually("second target", lambda: fetch() == (200, b"second"))
    home.stop()
    home.start()
    assert services() == [s]
    eventually("after restart", lambda: fetch() == (200, b"second"))
    s = read(home, "service", "edit", "demo", "--clear-people")
    assert not s["people"] and s["port"] == second and not s["http"]
    eventually("revoked", lambda: not read(client, "people")[0]["shares_with_me"])
    denied = fetch()
    assert denied is None or (denied[0] == 502 and b"second" not in denied[1])
    assert read(client, "tunnel", "list")[0]["state"] == "not_shared"
    assert read(client, "tunnel", "close", t["id"]) == {"closed": t["id"]}
    assert not read(client, "tunnel", "list")
    assert read(home, "service", "remove", "demo") == {"removed": "demo"}
    assert not services()
    print("PASS tunnel real bytes, retarget and protocol change, restart, revoke, close and remove")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as tmp, contextlib.ExitStack() as stack:
        isolated(drill, stack, tmp)
