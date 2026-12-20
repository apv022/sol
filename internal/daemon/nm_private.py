"""Unprivileged Linux desktop adapter. Its bus connection owns one volatile TUN."""
import array
import fcntl
import os
import pwd
import re
import select
import socket
import stat
import struct
import sys
import time

from gi.repository import Gio, GLib

V = GLib.Variant
NM = "org.freedesktop.NetworkManager"
ROOT = "/org/freedesktop/NetworkManager"
RES = "org.freedesktop.resolve1"
RES_ROOT = "/org/freedesktop/resolve1"


def call(bus, service, path, interface, member, args=None):
    return bus.call_sync(service, path, interface, member, args, None,
                         Gio.DBusCallFlags.NO_AUTO_START, 4000, None).unpack()


def prop(bus, service, path, interface, key):
    return call(bus, service, path, "org.freedesktop.DBus.Properties", "Get",
                V("(ss)", (interface, key)))[0]


def profile(addr, dns):
    uid = os.geteuid()
    if uid == 0:
        raise ValueError("desktop user required")
    user = pwd.getpwuid(uid).pw_name
    return {
        "connection": {"id": V("s", "Sol private network"), "type": V("s", "tun"),
                       "interface-name": V("s", "sol0"), "autoconnect": V("b", False),
                       "permissions": V("as", ["user:" + user + ":"]),
                       "llmnr": V("i", 0), "mdns": V("i", 0)},
        "tun": {"mode": V("u", 1), "owner": V("s", str(uid)), "pi": V("b", False)},
        "802-3-ethernet": {"mtu": V("u", 1280)},
        "ipv4": {"method": V("s", "disabled"), "never-default": V("b", True)},
        "ipv6": {"method": V("s", "manual"), "never-default": V("b", True),
                 "ignore-auto-dns": V("b", True), "ignore-auto-routes": V("b", True),
                 "address-data": V("aa{sv}", [{"address": V("s", addr), "prefix": V("u", 48)}]),
                 "dns": V("aay", [socket.inet_pton(socket.AF_INET6, dns)]),
                 "dns-search": V("as", ["~sol"])}
    }


def dns_property(bus, key):
    return prop(bus, NM, ROOT + "/DnsManager", NM + ".DnsManager", key)


def sole_server(text, server):
    # A fallback nameserver or search suffix can send a negative answer
    # outside the private zone. Do not try to fix an ambiguous configuration.
    rows = [line.split("#")[0].split(";")[0].split() for line in text.splitlines()]
    return ([r for r in rows if r and r[0] != "options"] == [["nameserver", server]]
            and all(len(r) == 1 or r[0] != "options" or
                    set(r[1:]) <= {"edns0", "trust-ad", "rotate", "single-request"}
                    for r in rows if r))


def protected(path):
    st = os.lstat(path)
    if not stat.S_ISREG(st.st_mode) or st.st_uid != 0 or st.st_mode & 0o022 or st.st_size > 65536:
        raise RuntimeError("resolver")
    return st


def existing_backend(bus):
    mode = dns_property(bus, "Mode")
    path = "/etc/resolv.conf"
    if mode == "systemd-resolved" and os.path.realpath(path) in (
            "/run/systemd/resolve/stub-resolv.conf", "/usr/lib/systemd/resolv.conf"):
        return mode
    if mode != "dnsmasq":
        raise RuntimeError("plain" if mode == "default" else "resolver")
    # NM may write public servers into its generated resolv.conf when
    # dnsmasq stops. Only use an administrator-pinned loopback file.
    if dns_property(bus, "RcManager") != "unmanaged":
        raise RuntimeError("guard")
    protected(path)
    with open(path) as f:
        if not sole_server(f.read(), "127.0.0.1"):
            raise RuntimeError("guard")
    protected("/etc/nsswitch.conf")
    with open("/etc/nsswitch.conf") as f:
        hosts = [line.split("#")[0].split() for line in f if line.lstrip().startswith("hosts:")]
        if hosts != [["hosts:", "files", "dns"]]:
            raise RuntimeError("guard")
    # NM's D-Bus configuration alone does not prove its plugin is alive.
    # Require the stock plugin and an operator-provided local zone loaded
    # before this instance started. It absorbs requests during teardown.
    directory = "/etc/NetworkManager/dnsmasq.d"
    folder = os.lstat(directory)
    if not stat.S_ISDIR(folder.st_mode) or folder.st_uid != 0 or folder.st_mode & 0o022:
        raise RuntimeError("guard")
    files = os.listdir(directory)
    if len(files) != 1 or not re.fullmatch(r"[A-Za-z0-9_-]+[.]conf", files[0]):
        raise RuntimeError("guard")
    guard = os.path.join(directory, files[0])
    pidfile = "/run/NetworkManager/dnsmasq.pid"
    if max(folder.st_ctime_ns, protected(guard).st_ctime_ns) >= protected(pidfile).st_mtime_ns:
        raise RuntimeError("guard")
    with open(guard) as f:
        if [s.strip() for s in f if s.strip() and not s.lstrip().startswith("#")] != ["local=/sol/"]:
            raise RuntimeError("guard")
    pid, = call(bus, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus",
                "GetConnectionUnixProcessID", V("(s)", (NM + ".dnsmasq",)))
    with open(pidfile) as f:
        if f.read().strip() != str(pid):
            raise RuntimeError("guard")
    with open("/proc/%d/cmdline" % pid, "rb") as f:
        args = f.read().split(b"\0")
        if not {b"--listen-address=127.0.0.1", b"--conf-dir=/etc/NetworkManager/dnsmasq.d",
                b"--no-resolv", b"--conf-file=/dev/null"}.issubset(args):
            raise RuntimeError("guard")
    return mode


def private_domain(domain):
    name = domain.lstrip("~").rstrip(".").lower()
    return name == "sol" or name.endswith(".sol")


def dnsmasq_scope(bus, dns):
    if existing_backend(bus) != "dnsmasq" or prop(bus, NM, ROOT, NM, "PrimaryConnection") == "/":
        return False
    configs = dns_property(bus, "Configuration")
    ours = [c for c in configs if c.get("interface") == "sol0"]
    others = [c for c in configs if c not in ours]
    return (len(ours) == 1 and ours[0].get("nameservers") == [dns]
            and ours[0].get("domains") == ["~sol"]
            and any(c.get("interface") and c.get("nameservers") for c in others)
            and not any(c.get("priority", 0) < 0 or dns in c.get("nameservers", [])
                        or any(private_domain(d) for d in c.get("domains", [])) for c in others))


def activate(bus, ctl, addr, dns):
    backend = existing_backend(bus)
    configuration = dns_property(bus, "Configuration")
    for cfg in configuration:
        if any(private_domain(d) for d in cfg.get("domains", [])) or (
                backend == "dnsmasq" and (cfg.get("priority", 0) < 0 or dns in cfg.get("nameservers", []))):
            raise RuntimeError("conflict")
    rights, = call(bus, NM, ROOT, NM, "GetPermissions")
    # Never raise a background authentication dialog or install a rule.
    for right in ("network-control", "settings.modify.own"):
        if rights.get(NM + "." + right) != "yes":
            raise RuntimeError("permission")
    # With only unmanaged uplinks NetworkManager may promote the sole DNS
    # connection to DefaultRoute even with never-default and a routing domain.
    # Do not create a private profile until the manager owns a primary uplink.
    if prop(bus, NM, ROOT, NM, "PrimaryConnection") == "/" or not any(
            cfg.get("nameservers") and cfg.get("interface") for cfg in configuration):
        raise RuntimeError("uplink")
    options = {"persist": V("s", "volatile"), "bind-activation": V("s", "dbus-client")}
    params = V("(a{sa{sv}}ooa{sv})", (profile(addr, dns), "/", "/", options))
    # Sol can exit or cancel during Python startup or a permission check.
    # A closed control fd is readable. Never start a late activation.
    if select.select([ctl], [], [], 0)[0]:
        return
    # Get a fresh acknowledgement before mutating the profile. Loading
    # GIO and checking permissions can consume most of the startup window.
    ctl.send(b"ready")
    if ctl.recv(16) != b"activate":
        return
    _, active, _ = call(bus, NM, ROOT, NM, "AddAndActivateConnection2", params)
    # No global checkpoint. A failed activation, Off, or losing this bus
    # connection removes just our profile and its per-link route and DNS.
    try:
        until = time.monotonic() + 8
        while time.monotonic() < until:
            state = prop(bus, NM, active, NM + ".Connection.Active", "State")
            if state == 2:
                break
            if state != 1:
                raise RuntimeError("activation")
            time.sleep(.1)
        else:
            raise RuntimeError("activation")
        idx = socket.if_nametoindex("sol0")
        with open("/dev/net/tun", "r+b", buffering=0) as tun:
            # TUNSETIFF, IFF_TUN | IFF_NO_PI. Kernel enforces the owner.
            fcntl.ioctl(tun, 0x400454ca, struct.pack("16sH", b"sol0", 0x1001))
            def scoped():
                if backend == "dnsmasq":
                    return dnsmasq_scope(bus, dns)
                if existing_backend(bus) != backend:
                    return False
                link, = call(bus, RES, RES_ROOT, RES + ".Manager", "GetLink", V("(i)", (idx,)))
                info, = call(bus, RES, link, "org.freedesktop.DBus.Properties", "GetAll",
                             V("(s)", (RES + ".Link",)))
                return (info.get("DefaultRoute") is False and info.get("Domains") == [("sol", True)]
                        and [(af, bytes(a)) for af, a in info.get("DNS", [])] ==
                        [(socket.AF_INET6, socket.inet_pton(socket.AF_INET6, dns))])

            while time.monotonic() < until:
                try:
                    if scoped():
                        break
                except GLib.Error:
                    pass
                time.sleep(.1)
            else:
                raise RuntimeError("resolver")
            ctl.sendmsg([b"dnsmasq" if backend == "dnsmasq" else b"1"], [(socket.SOL_SOCKET, socket.SCM_RIGHTS, array.array("i", [tun.fileno()]))])
        # Uplink changes and resolver restarts can invalidate the scope.
        # Drop only this volatile connection if its DNS ownership changes.
        while not select.select([ctl], [], [], 2)[0]:
            if not scoped():
                return
    finally:
        call(bus, NM, ROOT, NM, "DeactivateConnection", V("(o)", (active,)))


if __name__ == "__main__":
    if sys.argv[1] == "--check-dnsmasq":
        sys.exit(0 if dnsmasq_scope(Gio.bus_get_sync(Gio.BusType.SYSTEM, None), sys.argv[2]) else 1)
    with socket.socket(fileno=3) as control:
        try:
            activate(Gio.bus_get_sync(Gio.BusType.SYSTEM, None), control, *sys.argv[1:])
        except RuntimeError as err:
            control.send(str(err).encode())
        except (OSError, GLib.Error, UnicodeError):
            control.send(b"resolver")
