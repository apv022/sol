"""Linux CLI drill. From the Sol checkout, run python3 test/gateway/cli.py ./bin/sol.

Uses disposable identities, a test certificate and a synthetic Git repository.
By default all traffic stays on loopback. netns.sh uses isolated test networks.
Requires Git 2.42+, Python 3.10+, curl and OpenSSL.
No login codes, invites, credentials or body data are printed.
"""
import contextlib
import http.server
import json
import os
from pathlib import Path
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import time
import urllib.parse

SOL = str(Path(sys.argv[1]).resolve())
GITBOX = str(Path(sys.argv[2]).resolve()) if len(sys.argv) == 3 else None
DOMAIN = "gateway.example.test"
BIND = "127.0.0.1"
AUTH = "Bearer disposable-integration-marker"
if not __debug__:
    raise SystemExit("Run with Python assertions enabled")


def network(var):
    pid = os.environ.get(var)
    if pid is None:
        return []
    if not pid.isdecimal() or int(pid) <= 1:
        raise ValueError(f"{var} must name the PID of a test network namespace")
    return ["nsenter", "-t", pid, "-n"]


EDGE = network("GATEWAY_TEST_EDGE")
CLIENT = network("GATEWAY_TEST_CLIENT")
if bool(EDGE) != bool(CLIENT):
    raise ValueError("supply both test namespaces or neither")


def port():
    with socket.socket() as sock:
        sock.bind((BIND, 0))
        return sock.getsockname()[1]


def eventually(label, fn):
    deadline = time.monotonic() + 35
    while time.monotonic() < deadline:
        if fn():
            return
        time.sleep(0.2)
    raise RuntimeError("Timed out waiting for " + label)


def run(*args, fail=False):
    p = subprocess.run(args, capture_output=True, timeout=45)
    if bool(p.returncode) != fail:
        # Never echo full argv, in particular the disposable pairing link.
        cmd = args[4:] if args[0] == "nsenter" else args
        detail = p.stderr.decode(errors="replace") if cmd[0] == SOL and cmd[1] != "pair" else ""
        raise RuntimeError(f"{Path(cmd[0]).name} {cmd[1]} exit {p.returncode} {detail}")
    return p.stdout.decode().strip()


class Node:
    def __init__(self, role):
        self.role = role
        self.proc = None
        self.binary = [*(EDGE if role == "edge" else []), SOL]
        advertise = ["--advertise-direct", "10.88.0.2:7744"] if EDGE and role == "edge" else []
        listen = "0.0.0.0:7744" if advertise else f"{BIND}:{port()}"
        self.cli("init", "--name", role, "--device", role,
                 "--transport", "direct" if EDGE else "clearnet", "--listen", listen, *advertise,
                 "--ui", f"{BIND}:0", "--files", str(Path.cwd() / (role+"-files")))

    def cli(self, command, *args, **kw):
        return run(*self.binary, command, *args, "--dir", self.role, **kw)

    def gateway(self, op, *args, fail=False):
        text = self.cli("gateway", op, *args, "--json", fail=fail)
        return None if fail else json.loads(text)

    def start(self):
        with open(self.role + ".log", "ab") as f:
            self.proc = subprocess.Popen([*self.binary, "run", "--dir", self.role], stdout=f, stderr=f)
        def ready():
            if self.proc.poll() is not None:
                raise RuntimeError(self.role + " daemon exited")
            return subprocess.run([*self.binary, "status", "--dir", self.role], capture_output=True, timeout=5).returncode == 0
        eventually(self.role, ready)

    def stop(self):
        if self.proc and self.proc.poll() is None:
            self.proc.send_signal(signal.SIGINT)
            try:
                self.proc.wait(10)
            except subprocess.TimeoutExpired:
                self.proc.kill()
                self.proc.wait()
                raise RuntimeError(self.role + " shutdown timeout")


class Upstream(http.server.BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_GET(self):
        if (self.headers.get("Host") != authority or self.headers.get("X-Forwarded-Proto") != "https"
                or self.headers.get("Sol-Self") or self.headers.get("X-Forwarded-For")):
            return self.send_error(400)
        u = urllib.parse.urlsplit(self.path)
        writing = u.query == "service=git-receive-pack" or u.path.endswith("/git-receive-pack")
        if writing and self.headers.get("Authorization") != AUTH:
            self.server.denied += 1
            return self.send_error(401)
        if writing:
            self.server.writes += 1
        body = self.rfile.read(int(self.headers.get("Content-Length", "0")))
        env = dict(os.environ, GIT_PROJECT_ROOT=os.getcwd(), GIT_HTTP_EXPORT_ALL="1",
                   REQUEST_METHOD=self.command, PATH_INFO=u.path, QUERY_STRING=u.query,
                   CONTENT_TYPE=self.headers.get("Content-Type", ""), CONTENT_LENGTH=str(len(body)),
                   HTTP_GIT_PROTOCOL=self.headers.get("Git-Protocol", ""))
        if writing:
            env["REMOTE_USER"] = "tester"
        res = subprocess.run(["git", "http-backend"], input=body, env=env, capture_output=True, timeout=20, check=True)
        headers, data = res.stdout.split(b"\r\n\r\n", 1)
        fields = dict(h.split(": ", 1) for h in headers.decode().split("\r\n"))
        self.send_response(int(fields.pop("Status", "200").split()[0]))
        for name, value in fields.items():
            self.send_header(name, value)
        self.end_headers()
        self.wfile.write(data)

    do_POST = do_GET


def drill(stack):
    global authority
    run("git", "init", "-q", "-b", "main", "src")
    (Path("src") / "payload").write_bytes(os.urandom(5 << 20))
    run("git", "-C", "src", "add", "payload")
    run("git", "-C", "src", "commit", "-qm", "synthetic")
    run("git", "clone", "--quiet", "--bare", "src", "demo.git")
    https = 8443 if EDGE else port()
    if GITBOX:
        local_port = port()
        for name, flags in [("demo", ["-public"]), ("hidden", [])]:
            run(GITBOX, "admin", "-data", "forge", "create", "-name", name, *flags)
        run("git", "-C", "src", "push", "-q", str(Path("forge/repos/demo.git").resolve()), "main")
        child = stack.enter_context(subprocess.Popen(
            [GITBOX, "serve", "-data", "forge", "-http", f"{BIND}:{local_port}", "-url", f"https://{DOMAIN}:{https}"],
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL))
        stack.callback(child.terminate)
    else:
        server = stack.enter_context(http.server.ThreadingHTTPServer((BIND, 0), Upstream))
        server.writes = server.denied = 0
        threading.Thread(target=server.serve_forever, daemon=True).start()
        local_port = server.server_port
    origin, edge = Node("origin"), Node("edge")
    for node in origin, edge:
        stack.callback(node.stop)
        node.start()
    origin.cli("service", "add", "demo", str(local_port), "--http")
    origin.cli("pair", edge.cli("invite"))
    assert json.loads(origin.cli("do", "sol.gateway.status", "--json"))["device"] == origin.gateway("status")["device"]
    for node in origin, edge:
        eventually(node.role + " peer", lambda: node.gateway("status")["peers"])
    print("PASS separate Sol identities paired as contacts")
    # A private grant is independent of both public and overlay exposure.
    contact = origin.gateway("status")["peers"][0]["person"]
    origin.cli("service", "add", "personal", str(port()), "--http", "--with", contact)
    personal = json.loads(origin.cli("console", "status", "--json"))
    assert not personal["routes"] and not origin.gateway("status")["routes"]
    assert any(s["name"] == "personal" and s["people"] == [contact] for s in personal["services"])
    origin.cli("service", "remove", "personal")
    print("PASS private peer grant created no hosting routes")
    public_ip = "10.89.0.1" if EDGE else BIND
    authority = f"{DOMAIN}:{https}"
    address = f"{public_ip}:{https}"
    resolve = authority + ":" + public_ip
    domain = ["--domain", DOMAIN]
    url = "https://" + authority + "/demo.git"
    cert_dir = Path(edge.gateway("status")["cert_dir"]).resolve() / DOMAIN
    cert_dir.mkdir(mode=0o700, parents=True)
    ca = str(cert_dir / "fullchain.pem")
    key = str(cert_dir / "privkey.pem")
    def issue():
        run("openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-keyout", key, "-out", ca,
            "-days", "2", "-subj", "/CN=" + DOMAIN, "-addext", "subjectAltName=DNS:" + DOMAIN)

    def set_route(node, mode, *extra, device=None, fail=False):
        peer = node.gateway("status")["peers"][0]
        listen = ["--listen", address] if node == edge else []
        return node.gateway("set", *domain, "--role", node.role, "--confirm", DOMAIN, "--service", "demo",
                            "--prefix", "/" if GITBOX else "/demo.git", "--mode", mode, "--peer", peer["person"],
                            "--device", device or peer["device"], *listen, *extra, fail=fail)

    def check():
        return edge.gateway("check", *domain)["state"] == "verified"

    def git(*args, auth=False, fail=False):
        headers = ["-c", "http.extraHeader=Authorization: " + AUTH] if auth else []
        return run(*CLIENT, "git", "-c", "http.proxy=", "-c", "credential.helper=", "-c", "http.curloptResolve=" + resolve,
                   "-c", "http.sslCAInfo=" + ca, *headers, *args, fail=fail)

    def request(path, *args):
        return run(*CLIENT, "curl", "-q", "--noproxy", "*", "--path-as-is", "--max-time", "10", "-sS", "-w", "%{http_code}",
                   "-o", os.devnull, "--cacert", ca, "--resolve", resolve, *args, "https://" + authority + path)

    for node in origin, edge:
        # A real contact person paired with our own device must be refused.
        set_route(node, "read", device=node.gateway("status")["device"], fail=True)
        set_route(node, "read", "--dry-run")
        assert not node.gateway("status")["routes"]
        assert not set_route(node, "read")["enabled"]
    edge.gateway("resume", *domain, fail=True)
    issue()
    edge.gateway("resume", *domain)
    assert not check()
    origin.gateway("resume", *domain)
    eventually("both grants", check)
    print("PASS dry run, paused creation, missing certificate denied, two-sided grant")
    refs = "/demo.git/info/refs?service=git-upload-pack"
    assert request(refs, "-H", "Sol-Self: 1", "-H", "X-Forwarded-For: 192.0.2.3") == "200"
    assert request(refs, "-H", "Host: attacker.example.test") == "421"
    if GITBOX:
        assert request("/hidden.git/info/refs?service=git-upload-pack") in ("401", "403", "404")
        git("clone", "--quiet", "--branch", "main", url, "clone")
        assert Path("clone/payload").read_bytes() == Path("src/payload").read_bytes()
        assert request("/demo.git/info/refs?service=git-receive-pack") == "403"
        for node in origin, edge:
            node.gateway("pause", *domain)
            set_route(node, "full")
            node.gateway("resume", *domain)
        assert request("/demo.git/info/refs?service=git-receive-pack") in ("401", "403", "404")
        assert request(refs) == "200"
        origin.gateway("remove", *domain)
        assert request(refs) in ("502", "503")
        print("PASS Gitbox public 5 MiB clone, private denial, unauthenticated write denial and origin removal")
        return
    for path in ("/admin/v1/status", "/demo.git-other", "/demo.git/%2e%2e/admin"):
        assert request(path) in ("400", "403")
    git("clone", "--quiet", url, "clone")
    assert Path("clone/payload").read_bytes() == Path("src/payload").read_bytes()
    run("git", "-C", "clone", "commit", "--allow-empty", "-qm", "update")
    push = ["-C", "clone", "push", "origin", "main"]
    assert request("/demo.git/info/refs?service=git-receive-pack") == "403"
    git(*push, auth=True, fail=True)
    assert server.writes == server.denied == 0
    print("PASS Host, path and header checks, exact 5 MiB Git clone, read policy blocked push")
    for node in origin, edge:
        set_route(node, "full", fail=True)
        node.gateway("pause", *domain)
        set_route(node, "full")
        node.gateway("resume", *domain)
        if node == origin:
            assert not check()
    eventually("updated policy", check)
    git(*push, fail=True)
    assert server.denied > 0 and server.writes == 0
    git(*push, auth=True)
    assert run("git", "-C", "demo.git", "rev-parse", "main") == run("git", "-C", "clone", "rev-parse", "main")
    issue()
    assert request(refs) == "200"
    print("PASS paused edits, mismatched grants denied, upstream login enforced, push confirmed, certificate reloaded")
    origin.stop()
    assert request(refs) in ("502", "503")
    edge.stop()
    origin.start()
    edge.start()
    eventually("restored routes after restart", check)
    assert request(refs) == "200"
    origin.cli("service", "remove", "demo")
    assert request(refs) in ("502", "503")
    origin.cli("service", "add", "demo", str(local_port), "--http")
    assert not check()
    for node in origin, edge:
        node.gateway("remove", *domain)
        assert not node.gateway("status")["routes"]
        node.stop()
        assert AUTH.encode() not in Path(node.role + ".log").read_bytes()
    print("PASS offline, restart, removed service stays revoked after re-add, both routes removed, log marker absent")


def isolated(scenario, stack, tmp):
    stack.callback(os.chdir, os.getcwd())
    os.chdir(tmp)
    os.environ.update(HOME=tmp, SOL_NOTIFY="off", SOL_NO_BROWSER="1", GIT_TERMINAL_PROMPT="0",
                      GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_NOSYSTEM="1", GIT_AUTHOR_NAME="Test", GIT_COMMITTER_NAME="Test",
                      GIT_AUTHOR_EMAIL="test@example.test", GIT_COMMITTER_EMAIL="test@example.test")
    for name in ("SOL_AGENT_KEY","SOL_DIR","SOL_API","SOL_APP_TOKEN","GIT_DIR","GIT_WORK_TREE"):
        os.environ.pop(name, None)
    scenario(stack)


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as tmp, contextlib.ExitStack() as stack:
        isolated(drill, stack, tmp)
