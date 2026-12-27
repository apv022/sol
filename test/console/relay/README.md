# Offline Nostr gateway interoperability

Run on Linux with a current Sol binary, Python 3.10+, Git, OpenSSL and
Go matching this test module. The nested module keeps
[Khatru and the Nostr client](https://pkg.go.dev/fiatjaf.com/nostr)
out of Sol builds. Prepare the pinned dependencies before going offline.

```sh
(cd test/console/relay && GOWORK=off go mod download)
GOPROXY=off test/console/relay.sh ./bin/sol /path/to/solcrypt
```

The optional second argument must contain SolCrypt commit
`11c6f8ebb6c01fd7ceea92ce411165b166f2813e` and its Go dependencies must
already be cached. The script tests a temporary archive of that revision,
including the real browser v2 request and approval handlers with simulated
user decisions. A new memsol identity signs one synthetic text event.
Omit the path to run just the independent Nostr client. SolCrypt is the
signer in this drill. The Go client handles WebSockets and NIP-42.

The drill reuses the gateway CLI fixture, pairing two disposable Sol
people as contacts, registering one HTTP service and configuring both
grants. The relay uses Khatru's in-memory event store. An independent
client dials loopback only, verifying the TLS certificate against a
disposable trust root for `gateway.example.test`. No proxy, external
DNS, real profiles, cloud services or relay accounts are used.

* Existing read and full HTTP grants must refuse upgrades. Both relay
  modes must reject a different path.
* A public route admits signed notes without enrollment. A NIP-70
  protected event must first fail, then succeed after the real relay
  verifies a NIP-42 challenge. Query the saved event by ID and check
  its signature. With SolCrypt, also read the signed text over a second
  connection.
* Pausing at the origin interrupts an active session and blocks reconnect.
  Resume with matching private grants. Missing and wrong credentials must
  fail. The client sends the token only to the gateway in X-Sol-Access.
  The upstream rejects connections if that credential leaks through.
* Restart both Sol daemons while retaining the relay in memory. Recheck
  private access, publication and reading. Removing the origin grant
  must disconnect an active session and prevent another connection.
  Check both Sol logs for the synthetic token before cleanup.

The default drill tests WSS only. Add `--nip11` before the binary path
only when testing a gateway that also supports HTTP relay metadata.
This checks the relay name and private denial separately. No live
reachability, physical device, relay durability or browser UI is tested.
