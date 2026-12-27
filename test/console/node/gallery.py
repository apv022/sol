#!/usr/bin/env python3
"""Disposable app. The control socket and optional HTTP service are separate."""
import http.server
import json
import os
from pathlib import Path
import socketserver
import threading

data = Path(os.environ['SOL_APP_DATA'])
enabled = data / 'enabled'
port = json.loads(Path(__file__).with_name('app.json').read_text())['operator']['node']['port']
web = None


class Albums(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b'public sample')


def start():
    global web
    web = http.server.HTTPServer(('127.0.0.1', port), Albums)
    threading.Thread(target=web.serve_forever, daemon=True).start()
    enabled.touch()


class Control(http.server.BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def do_POST(self):
        global web
        if not self.path.startswith('/_sol/actions/gallery.'):
            self.send_error(404)
            return
        if self.path.endswith('.start') and not web:
            start()
        if self.path.endswith('.stop') and web:
            enabled.unlink()
            web.shutdown()
            web.server_close()
            web = None
        self.send_response(200)
        self.end_headers()
        self.wfile.write(json.dumps({'running': bool(web), 'healthy': bool(web)}).encode())


sock = os.environ['SOL_APP_LISTEN'].removeprefix('unix://')
Path(sock).unlink(missing_ok=True)
with socketserver.UnixStreamServer(sock, Control) as server:
    if enabled.exists():
        start()
    server.serve_forever()
