"""Run python3 test/gateway/rotation.py ./bin/sol on Linux with curl and OpenSSL."""
import contextlib
import http.server
from pathlib import Path
import subprocess
import tempfile
import threading

from cli import BIND, EDGE, Node, eventually, isolated, port, run

OLD = "first.example.test"
NEW = "second.example.test"
PAGE = b"<title>Heron journal</title><p>Two herons at sunrise.</p>"


class Site(http.server.BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_GET(self):
        if self.path != "/journal":
            return self.send_error(404)
        self.send_response(200)
        self.send_header("Content-Type", "text/html")
        self.end_headers()
        self.wfile.write(PAGE)


def drill(stack):
    if EDGE:
        raise ValueError("This drill requires loopback only")
    server = stack.enter_context(http.server.ThreadingHTTPServer((BIND, 0), Site))
    threading.Thread(target=server.serve_forever, daemon=True).start()
    stack.callback(server.shutdown)
    origin, edge = Node("origin"), Node("edge")
    for node in origin, edge:
        stack.callback(node.stop)
        node.start()
    origin.cli("pair", edge.cli("invite"))
    origin.cli("service", "add", "journal", str(server.server_port), "--http")
    for node in origin, edge:
        eventually(node.role + " peer", lambda: node.gateway("status")["peers"])
    https = port()
    root = Path(edge.gateway("status")["cert_dir"])

    def visit(host, refused=False):
        authority = f"{host}:{https}"
        result = subprocess.run(["curl", "-q", "--noproxy", "*", "--resolve", authority + ":" + BIND,
                                 "--cacert", root / host / "fullchain.pem", "-fs", "--max-time", "5",
                                 "https://" + authority + "/journal"], capture_output=True, timeout=10)
        if refused:
            # A missing listener or untrusted chain must not count as an SNI refusal.
            assert result.returncode == 35 and not result.stdout, (host, result.returncode)
        else:
            assert result.returncode == 0 and result.stdout == PAGE, (host, result.returncode)

    def action(host, op):
        for node in origin, edge:
            node.gateway(op, "--domain", host)

    for host in OLD, NEW:
        directory = root / host
        directory.mkdir(mode=0o700, parents=True)
        run("openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-keyout", directory / "privkey.pem",
            "-out", directory / "fullchain.pem", "-days", "1", "-subj", "/CN=" + host,
            "-addext", "subjectAltName=DNS:" + host)
        for node in origin, edge:
            peer = node.gateway("status")["peers"][0]
            listen = ["--listen", f"{BIND}:{https}"] if node == edge else []
            node.gateway("set", "--domain", host, "--confirm", host, "--role", node.role, "--service", "journal",
                         "--prefix", "/journal", "--mode", "read", "--peer", peer["person"],
                         "--device", peer["device"], *listen)
        action(host, "resume")
        eventually(host, lambda: edge.gateway("check", "--domain", host)["state"] == "verified")
    visit(OLD)
    visit(NEW)
    action(OLD, "pause")
    visit(OLD, refused=True)
    visit(NEW)
    key = root / NEW / "privkey.pem"
    key.chmod(0o640)
    try:
        visit(NEW, refused=True)
        action(OLD, "resume")
        visit(OLD)
    finally:
        key.chmod(0o600)
    visit(NEW)
    action(NEW, "remove")
    visit(NEW, refused=True)
    visit(OLD)
    print("PASS shared listener, cutover, unsafe key refused, rollback, live reload and removal")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as tmp, contextlib.ExitStack() as stack:
        isolated(drill, stack, tmp)
