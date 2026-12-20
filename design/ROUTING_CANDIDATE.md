# Linux Anchor and Android routing review

Base [805b5aba19b6594ecef4644d8b3d29de62416222](https://github.com/apv022/sol/commit/805b5aba19b6594ecef4644d8b3d29de62416222).
The Pixel call failure and the Homelab outage have no confirmed cause. In particular, an offer is authorization to establish a path. A client handshake confirms a peer. Neither proves that a forwarded packet reached the Internet. The per-slot table is expected only while serving a client.

## Code compared

These links pin the checked-out upstream heads. This change uses design patterns only. It adds no third-party source, library, binary, or new Go module. Sol keeps its own identities, existing WireGuard transport and privileged descriptor handoff.

* Tailscale [Linux router](https://github.com/tailscale/tailscale/blob/9f221eac4410551bd6e35508e0f6f908064388bc/wgengine/router/osrouter/router_linux.go), [firewall](https://github.com/tailscale/tailscale/blob/9f221eac4410551bd6e35508e0f6f908064388bc/util/linuxfw/iptables_runner.go) and [DNS manager](https://github.com/tailscale/tailscale/blob/9f221eac4410551bd6e35508e0f6f908064388bc/net/dns/manager_linux.go) separate policy routes, parent-chain hooks and resolver ownership. Sol already reserves its own route priorities and table, checks conflicts and uses the detected resolved or NetworkManager backend. Keep those paths. Join the host forward chain only where needed, after existing host denies. Sol has no mandate to override DOCKER-USER.
* Tailscale Android [DNS preference](https://github.com/tailscale/tailscale-android/blob/e2465cc6d288e5c556feb44a556804799be7849e/android/src/main/java/com/tailscale/ipn/ui/viewModel/DNSSettingsViewModel.kt), [builder](https://github.com/tailscale/tailscale-android/blob/e2465cc6d288e5c556feb44a556804799be7849e/libtailscale/net.go) and [network selection](https://github.com/tailscale/tailscale-android/blob/e2465cc6d288e5c556feb44a556804799be7849e/android/src/main/java/com/tailscale/ipn/NetworkChangeCallback.kt) separate routes from DNS and exclude VPN networks. Sol's excluded UID already sees the system default. Use it for each public query and discard late answers after handoff. Selecting another available network or a hardcoded resolver would bypass the phone's current policy.
* Mullvad [Linux policy batches](https://github.com/mullvad/mullvadvpn-app/blob/08618b4407b05afb4e7dc5bf6361171505aef56d/talpid-core/src/firewall/linux.rs) and [Android tunnel service](https://github.com/mullvad/mullvadvpn-app/blob/08618b4407b05afb4e7dc5bf6361171505aef56d/android/lib/talpid/src/main/kotlin/net/mullvad/talpid/TalpidVpnService.kt) illustrate atomic firewall changes, explicit DNS and capturing both families. Keep Sol's persistent exit guard and retained descriptor. A general client kill switch on a forwarding Anchor would interrupt unrelated services.
* Proton [NetworkManager WireGuard](https://github.com/ProtonVPN/python-proton-vpn-network-manager/blob/3a3646d5a158ef610b8cf956b155704f6d04ec0a/proton/vpn/backend/linux/networkmanager/protocol/wireguard/wireguard.py) assigns DNS priorities, route domains and marks to a managed connection. Sol also supports networkd Anchors and existing local DNS zones, so it cannot assume ownership of an NM WireGuard profile. Proton Android [backend](https://github.com/ProtonVPN/android-app/blob/c27fe28ca9218b251dd3940a3cafaf58bc9b0ab8/app/src/main/java/com/protonvpn/android/vpn/wireguard/WireguardBackend.kt) and [allowed IPs](https://github.com/ProtonVPN/android-app/blob/c27fe28ca9218b251dd3940a3cafaf58bc9b0ab8/app/src/main/java/com/protonvpn/android/models/vpn/usecase/ComputeAllowedIPs.kt) preserve internal resolver reachability when computing split routes. Sol's resolver is already inside its only private /48. Exit requires both defaults and has no LAN bypass.

## Android boundary

[Android's VPN builder](https://developer.android.com/reference/android/net/VpnService.Builder) has no suffix-specific DNS registration. Omitting DNS is a lab control only. The production resolver still answers .sol locally, including negative answers. API 29+ sends other questions through the same-UID shell's [DnsResolver.rawQuery](https://developer.android.com/reference/android/net/DnsResolver), preserving query types, platform policy and network scope. Failure returns SERVFAIL. API 26–28 keep the existing network file path. Explicit exit is checked first and never uses the bridge. Application-managed encrypted DNS and platform policies which bypass VPN DNS cannot be controlled by Sol.

## Physical acceptance

1. Keep Android Private DNS unchanged. With exit off, compare routing off and on on the same Wi-Fi, Wi-Fi Calling enabled and disabled, then cellular only. Test incoming and outgoing ordinary SIM calls and two-way ChatGPT voice. Repeat with dual stack and IPv6-only/NAT64 where available. Record network, call state and timing without query names.
2. While routing is on, verify known and missing .sol names, public A and AAAA, and private service access. Use a controlled resolver to verify no private queries arrive. Repeat after Wi-Fi to cellular and back, then loss and reconnection.
3. With explicit exit, verify public IPv4/IPv6 source, DNS source, .sol and only the offered LAN. Correlate live Anchor slot counters with both client probes and replies before disconnect. Interrupt the peer, check for zero direct traffic, restore it and confirm recovery. Turn exit off and verify the prior DNS and routes return. Repeat with the Linux client.

## Linux boundary and reproduction

Use the existing [managed Linux installation](LINUX_NETWORK.md) for normal use. No extra startup script, forwarding change or recurring privileged command is added. During service activation Sol appends two rules per default-drop ip/ip6 filter FORWARD chain, scoped to the live tunnel name and assigned peer address. DOCKER-USER and explicit denies run first in that chain. The Sol transit chain separately drops spoofed, unoffered, unsolicited and off-uplink traffic. Both layers install and retire together. Using native nft conntrack matches in an iptables-managed chain broke iptables-nft listing during development. The conntrack check stays in Sol's table. The host rules use only expressions the iptables frontend understands.

Unrecognized default-drop base chains reject activation. Legacy xtables, explicit denies and firewall reloads after activation can still prevent delivery. Sol does not continually rewrite host policy. Look at live counters before teardown. An outbound transit count with zero masquerade suggests a later forward deny. A NAT count without replies suggests an upstream or return-path problem. Successful redirected DNS alone proves neither. A slot absent after Off is expected.

Run `make check`, `go test -race -tags sol_android_exit ./internal/daemon ./internal/solnet`, and `bash android/test/run.sh`. See [Android capture fixture](../android/exitlab/README.md) for the emulator. For Linux build the following on the host from the repository root.

```sh
export CGO_ENABLED=0 GOOS=linux GOARCH=amd64
go build -o "$image/bin/sol" ./cmd/sol
go build -o "$image/bin/exitprobe" ./scripts/exitprobe
go test -c -o "$image/bin/daemon.test" ./internal/daemon
cp scripts/exit-netns-fixture.sh "$image/fixture"
```

Use separate offline disposable guests with the [exit lab](../scripts/exitlab/README.md) kernel and utilities, bash as /bin/sh, the resolved stub path and iptables-nft installed. Run only as guest root. For the paired CLI drill run `SOL_EXIT_DISPOSABLE=1 bash /fixture /out`. Check every result including F01–F03. The drill asks the private resolver directly. It does not verify desktop resolver integration. In a second guest with no NIC, no firewall tables and both forwarding flags enabled, run `SOL_EXIT_DISPOSABLE=1 daemon.test -test.run '^TestManagedForwardGuest$' -test.v`. This calls the real service dispatcher with fresh and recovered slots. The full systemd/NetworkManager drill remains separate.
