"""Unprivileged Linux desktop adapter. Its bus connection owns one volatile TUN."""
import array
import fcntl
import os
import pwd
import select
import socket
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


def activate(bus, ctl, addr, dns):
    def manager(key):
        return prop(bus, NM, ROOT + "/DnsManager", NM + ".DnsManager", key)

    if manager("Mode") != "systemd-resolved" or os.path.realpath("/etc/resolv.conf") not in (
            "/run/systemd/resolve/stub-resolv.conf", "/usr/lib/systemd/resolv.conf"):
        raise RuntimeError("resolver")
    configuration = manager("Configuration")
    for cfg in configuration:
        if any(d.lstrip("~").rstrip(".").lower() == "sol" for d in cfg.get("domains", [])):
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
            ctl.sendmsg([b"1"], [(socket.SOL_SOCKET, socket.SCM_RIGHTS, array.array("i", [tun.fileno()]))])
        # Uplink changes and resolver restarts can invalidate the scope.
        # Drop only this volatile connection if its DNS ownership changes.
        while not select.select([ctl], [], [], 2)[0]:
            if not scoped():
                return
    finally:
        call(bus, NM, ROOT, NM, "DeactivateConnection", V("(o)", (active,)))


if __name__ == "__main__":
    with socket.socket(fileno=3) as control:
        try:
            activate(Gio.bus_get_sync(Gio.BusType.SYSTEM, None), control, *sys.argv[1:])
        except RuntimeError as err:
            control.send(str(err).encode())
