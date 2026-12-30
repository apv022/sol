# Public Gateway

Use a separate Linux machine as the public HTTPS endpoint for one HTTP service running at home. No inbound port at home, vendor relay, FRP, Solnet exit, DNS integration or Tor hidden service is necessary. This is optional and starts with **no listeners or grants**. Install the same current Sol build on both machines following [Install](../README.md#install). Updating an existing installation does not opt it in.

## Plan the boundary

- Use a dedicated, unprivileged account and **new Sol person** on the VM. Pair as a contact only. Never use a device-join invite, copy your Sol directory, grant file access or share a raw port with the VM. Like any contact it learns normal contact metadata. It must be isolated from your private LAN and admin surfaces.
- The browser sees the VM address. The VM sees requests, credentials, responses, client IP and potentially your home NAT address. A compromised VM can impersonate the site, read or change traffic and exercise the granted HTTP operations. Sol authenticates the peer, not public visitors. The application must authenticate every privileged action and must **never** trust localhost, proxy identity headers or GET as proof of user identity.
- Use an ordinary public-facing HTTP listener bound to 127.0.0.1 at home. Set its canonical URL to the public HTTPS URL. Audit HTML, absolute links, authentication challenges, error pages, CSP, cookies, redirects and assets for private data and addresses. Sol cannot sanitize arbitrary content or guarantee anonymity. Use a dedicated domain without sensitive sibling cookies. Never select a private app UI, tunnel, admin service or general proxy. Do not reuse the loopback port for another process while granted.
- Example for Gitbox builds with an independent public listener: configure that listener on 127.0.0.1:8080 with canonical URL https://git.example.com. Keep private repository and push authorization enabled. Do not publish the paired Sol UI. Start with a single public repository path if the rest of the site must stay private. No app is published by installing or connecting it.

## VM and DNS

A small Debian VM (for example GCE e2-micro or Azure B1s) with a reserved public IPv4 address is sufficient for an initial low-volume test. Check current CPU, disk, public IP and outbound bandwidth charges and set budget alerts first. No provisioning runs here. Manually restrict management access. For direct transport permit TCP 7744 from the home address where feasible, and TCP 443 for visitors. Keep 7777 private. No VM forwarding, UDP, port 80 or change to the home firewall is required. Point only the intended DNS A record to the VM, and add AAAA only after testing the IPv6 listener and firewall. Do not publish the home address.

For a fresh VM with provider NAT replace 203.0.113.50 with the reserved public address. The advertised direct address is independent of the local bind. Run Sol as a supervised user process with a private home directory and umask 077. For 443 grant only CAP_NET_BIND_SERVICE to the service (systemd AmbientCapabilities and CapabilityBoundingSet), or test on 8443. Do not run Sol as root.

```sh
# VM, once
sol init --name Gateway --device Edge --transport direct --listen 0.0.0.0:7744 --advertise-direct 203.0.113.50:7744 --ui 127.0.0.1:7777
sol run                       # keep running, e.g. systemd ExecStart=/usr/local/bin/sol run
# second terminal on VM
sol invite
```

At home use a running Sol installation with a compatible transport. For a fresh direct-only test use `sol init --name Owner --device Home --transport direct --listen 127.0.0.1:7744` followed by `sol run`. Home initiates the connection. Existing authenticated Sol sessions work without enabling a network route. Transfer the **contact** invitation privately, verify identities out of band and pair on a trusted machine. Avoid logging invitations (including shell tracing or other users observing process arguments).

```sh
# home, Bash
read -rs invite
sol pair "$invite"
unset invite
sol service add forge 8080 --http
# both machines, independently
sol gateway status --json
```

## Approve on both ends

In **Console → Gateway** on each machine, check the contact and device. At home choose **Grant a service** (register HTTP under Console → Services first). On the VM choose **Add HTTPS route**. Use the same domain, service name, path and mode. Save both routes paused. After installing the certificate, choose Enable at home and on the VM and review each confirmation. **Check** verifies the current route. The page also shows active requests and supports pause, edit and removal. Keep the VM UI loopback-only. The equivalent CLI uses the opposite contact's person and device IDs from status. Run `sol gateway set --help` for schema or add `--dry-run` for a preview.

```sh
# home
sol gateway set --role origin --peer "$EDGE_PERSON" --device "$EDGE_DEVICE" --domain git.example.com --confirm git.example.com --service forge --prefix / --mode read
sol gateway resume --domain git.example.com
# VM
sol gateway set --role edge --peer "$HOME_PERSON" --device "$HOME_DEVICE" --domain git.example.com --confirm git.example.com --service forge --prefix / --mode read --listen :443
```

Install a PEM certificate and matching key under the VM's **cert_dir** from status, in `git.example.com/fullchain.pem` and `git.example.com/privkey.pem`. Use a private 0700 directory and 0600 files readable by the Sol user. Use an external renewal service, for example ACME DNS-01 with delegated validation. Do not store broad DNS credentials on the VM. Stage and verify the new pair before an atomic directory symlink swap under the private directory. New handshakes reload the files, reject mismatched or expired pairs and require the exact SNI. Monitor expiry and verify the public chain separately. For disposable tests only, replace :443 with 127.0.0.1:8443 and generate a private test certificate in that directory:

```sh
umask 077
openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj /CN=git.example.com -addext subjectAltName=DNS:git.example.com -keyout privkey.pem -out fullchain.pem
```

```sh
# VM
sol gateway resume --domain git.example.com
sol gateway check --domain git.example.com --json
# independent client, public chain
curl --resolve git.example.com:443:203.0.113.50 https://git.example.com/
# local test alternative
curl --resolve git.example.com:8443:127.0.0.1 --cacert fullchain.pem https://git.example.com:8443/
```

## Enforcement and maintenance

The VM and origin independently enforce one exact domain and normalized subtree (e.g. /team includes /team/a, excludes /team2). No path rewriting. The encrypted contact session carries a dedicated HTTP stream bound to the policy digest, person and device. Public requests cannot select a destination. The origin checks its manager role, current contact membership and the service registration generation and port. Re-adding a service requires review. Pausing or removing the origin grant terminates live streams. A raw share, including an alias to the same port, is a separate unrestricted capability and conflicts with this grant.

**read** allows GET, HEAD and Git smart HTTP upload-pack (fetch). It blocks receive-pack. **full** adds POST, PUT, PATCH, DELETE and OPTIONS, for login/forms and authenticated push. Pause and edit both ends to change mode. Read mode cannot prevent writes by an application that mutates on GET or interprets query parameters as commands. The proxy preserves application Authorization and non-Sol cookies, filters headers and sets forwarded HTTPS scheme and host. No trusted client IP is sent. HTTP/1.1 over TLS 1.2+, no WebSocket upgrades or worker registration for these HTTP modes. See [dedicated Nostr routes](CONSOLE_RELAYS.md) for the opt-in relay protocol. Limits include 32 KiB headers, 2 GiB requests, 15 minutes per stream, 48 streams per route, 96 sockets per listener, 24 per source (IPv6 /64), burst-limited handshakes and requests. Access records omit path, query, credentials and bodies. Limit traffic and costs separately at the provider.

Check both machines with `sol gateway status --json`. Check tests the local service socket on the origin or the certificate and authenticated peer grant/service reachability on the edge. It does not verify public DNS, chain trust, application health or repository access. Check the service directly, the contact session, domain/policy match, listener and PEM permissions when unavailable. Connections fail closed while the peer is offline. Fix the cause and retry Check or Resume. Enabled grants persist across restart.

```sh
# revoke at home first, then repeat on VM, even if the other end is offline
sol gateway pause --domain git.example.com
sol gateway remove --domain git.example.com
```

Remove unused DNS, ingress rules and VM resources separately. If compromised, revoke the contact, rotate app secrets and TLS key, and pair a fresh identity. Before upgrading pause both ends, back up the private state securely, use the normal signed Sol update on each host and recheck before resume. Before downgrade remove grants on both ends so a later upgrade cannot reactivate old settings. Restore only a known-good compatible version and review grants again. Never run two copies of one identity.

## Rehearse a hostname change before Google Cloud cutover

1. In Console → Gateway, keep the current route intact. A domain identifies a grant and cannot be renamed. Create a second origin grant and matching edge route for the new name. For a new GCE VM, pair its fresh identity first and verify both IDs. On the same VM, reuse the exact listen address. Install the new name’s own PEM pair.
2. Test with harmless content and read access first. Enable the new origin grant and edge route, run Check and use the curl example above with the new hostname and candidate IP before changing DNS. Verify the expected page, a denied out-of-scope path, application login, redirects and peer reconnection after restart. A successful Check alone does not verify these.
3. Keep both names active only if both are authorized. After an approved DNS change, verify from an independent network. Pause the old origin first, then its edge. Retain the old configuration and valid certificate through the rollback window.
4. To roll back, restore the old grant and edge and verify the old URL. Restore any changed DNS and application canonical URL. Pause the new grant and edge and confirm the candidate no longer serves content. For unintended exposure revoke the affected origin immediately, before any recovery steps.

Run `python3 test/gateway/rotation.py ./bin/sol` for a local rehearsal with disposable certificates, two hostnames on one listener, a rejected key permission change and rollback. Use the loopback prerequisites below.

## Repeatable isolated checks

Run `make check`, `make browser-test`, `make ui-e2e` and `make build`. Run `python3 test/gateway/cli.py ./bin/sol` for loopback or `bash test/gateway/netns.sh ./bin/sol` for the Linux home/VM/visitor drill with user namespaces, iproute2, util-linux, Python 3.10+, Git 2.42+, curl and OpenSSL. The latter creates disposable virtual links, never changes host routes or DNS, and uses synthetic Git data and a private certificate. It does not validate a cloud provider, public CA or live deployment.

To repeat the Gitbox regression with a trusted Linux ritbox binary, run
`python3 test/gateway/cli.py ./bin/sol /path/to/ritbox`. It creates a disposable public and private repository under a temporary home. It never uses your existing forge.
