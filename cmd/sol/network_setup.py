# Embedded in the trusted Sol CLI. Runs once under sudo with Python -I -S.
# The daemon supplies only a private address and whether it has a live TUN.
import array, fcntl, ipaddress, json, os, socket, struct, subprocess, sys

uid = int(os.environ["SUDO_UID"])
if uid <= 0 or os.geteuid() != 0:
    sys.exit("Run the setup command as your desktop user.")
os.chdir("/")
os.environ.clear()
os.environ.update(PATH="/usr/sbin:/usr/bin:/sbin:/bin", LC_ALL="C")
sock = socket.socket(socket.AF_UNIX)
sock.settimeout(25)
sock.connect(sys.argv[1])
pid, owner, _ = struct.unpack("3i", sock.getsockopt(socket.SOL_SOCKET, socket.SO_PEERCRED, 12))
image = os.stat("/proc/%d/exe" % pid)
if image.st_uid not in (0, uid) or image.st_mode & 0o022 or owner != uid or (image.st_dev, image.st_ino) != tuple(map(int, sys.argv[2:])):
    sys.exit("Use the same trusted Sol installation as the running node.")
stream = sock.makefile("rb")
plan = stream.readline(128).decode().split()
if len(plan) != 2 or plan[0] not in ("create", "repair"):
    sys.exit("No legacy setup request. Use Services → Open without DNS or check the active resolver in Devices.")
addr = ipaddress.IPv6Address(plan[1])
prefix = ipaddress.IPv6Network((addr, 48), strict=False)
dns = str(prefix.network_address + 0x53)
if addr.packed[0] != 0xfd or addr.packed[6:8] != bytes(2) or addr.scope_id or str(addr) == dns:
    sys.exit("Unexpected Sol address.")

def run(tool, *args):
    path = next((d + "/" + tool for d in ("/usr/bin", "/usr/sbin", "/bin", "/sbin")
                 if os.path.isfile(d + "/" + tool)), None)
    if not path:
        sys.exit("Missing system tool: " + tool)
    return subprocess.check_output([path, *args], timeout=15, text=True).strip()

new = plan[0] == "create"
for route in json.loads(run("ip", "-j", "-6", "route", "show", "table", "all")):
    dst = route.get("dst", "default")
    if dst != "default" and ipaddress.IPv6Network(dst, strict=False).subnet_of(prefix):
        if new or route.get("dev") not in ("sol0", "lo"):
            sys.exit("Private route conflict. No changes made.")
if new:
    fd = os.open("/dev/net/tun", os.O_RDWR | os.O_CLOEXEC)
    # TUNSETIFF: IFF_TUN | IFF_NO_PI | IFF_TUN_EXCL. Never attach an existing device.
    fcntl.ioctl(fd, 0x400454ca, struct.pack("16sH22x", b"sol0", 0x9001))
    run("ip", "link", "set", "dev", "sol0", "mtu", "1280", "up")
    run("ip", "-6", "addr", "add", str(addr) + "/48", "dev", "sol0", "nodad")
link = json.loads(run("ip", "-j", "-d", "-6", "addr", "show", "dev", "sol0"))[0]
if not any(a["local"] == str(addr) and a["prefixlen"] == 48 for a in link["addr_info"]):
    sys.exit("Sol interface changed.")
index = str(link["ifindex"])
if os.path.isdir("/run/systemd/system") or not os.path.exists("/run/systemd/resolve/io.systemd.Resolve"):
    # systemctl start is idempotent, including after an unclean resolver exit.
    run("systemctl", "start", "systemd-resolved.service")
try:
    run("resolvectl", "default-route", index, "no")
    run("resolvectl", "domain", index, "~sol")
    run("resolvectl", "dns", index, dns)
    for field, value in (("default-route", "no"), ("domain", "~sol"), ("dns", dns)):
        if run("resolvectl", field, index).partition(": ")[2] != value:
            sys.exit("Unexpected DNS settings on sol0.")
except BaseException:
    run("resolvectl", "revert", index)
    raise
# sol0 has no multicast neighbours: keep LLMNR and mDNS lookups for local names off it.
# Optional (link settings go with the link); older resolvers may lack a switch.
for field in ("llmnr", "mdns"):
    try:
        run("resolvectl", field, index, "no")
    except (subprocess.SubprocessError, OSError):
        pass
if new:
    sock.sendmsg([b"C"], [(socket.SOL_SOCKET, socket.SCM_RIGHTS, array.array("i", [fd]))])
    os.close(fd)
else:
    sock.sendall(b"R")
if stream.readline(128) != b"verified\n":
    sys.exit("System lookup or route check failed. Check Devices for details.")
print("Verified sol0, the private /48, DNS route ~sol, DefaultRoute=no and home.sol via resolved and system lookup.")
