#!/bin/sh
# The browser the browser tests use (make browser-test sets SOL_BROWSER to this script):
# headless Firefox whose profile reaches nothing but this machine. Tests never touch the network,
# and extensions a system policy force-installs (on APV's machine Dark Reader and uBlock, from
# /etc/firefox/policies) cannot arrive mid-run and inject inline styles into the pages under
# test. The Firefox is $SOL_TEST_FIREFOX, else ~/.local/opt/firefox/firefox, else firefox on PATH.
set -eu
bin=${SOL_TEST_FIREFOX:-}
if [ -z "$bin" ]; then
  if [ -x "$HOME/.local/opt/firefox/firefox" ]; then bin=$HOME/.local/opt/firefox/firefox; else bin=$(command -v firefox); fi
fi
prev=''
for a in "$@"; do
  if [ "$prev" = "--profile" ] && [ -d "$a" ]; then
    cat > "$a/user.js" <<'PREFS'
user_pref("network.proxy.type", 1);
user_pref("network.proxy.http", "127.0.0.1");
user_pref("network.proxy.http_port", 9);
user_pref("network.proxy.ssl", "127.0.0.1");
user_pref("network.proxy.ssl_port", 9);
user_pref("network.proxy.no_proxies_on", "127.0.0.1, localhost");
user_pref("app.update.enabled", false);
user_pref("extensions.update.enabled", false);
user_pref("browser.shell.checkDefaultBrowser", false);
PREFS
  fi
  prev=$a
done
exec "$bin" "$@"
