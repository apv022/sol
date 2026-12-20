# Runs only after a local CLI preview and explicit consent. No shell, PATH
# lookup, startup changes, file capabilities or peer-controlled parameters.
import os, signal, stat, subprocess, sys

flags = ("/proc/sys/net/ipv4/ip_forward", "/proc/sys/net/ipv6/conf/all/forwarding")

def read(path):
    with open(path, encoding="ascii") as f:
        return f.read().strip()

def write(path, value):
    with open(path, "w", encoding="ascii") as f:
        f.write(value + "\n")
    if read(path) != value:
        raise RuntimeError("forwarding change did not take effect")

def supervise(expected, run):
    if any(v not in ("0", "1") for v in expected) or [read(p) for p in flags] != expected:
        raise RuntimeError("forwarding changed since preview")
    changed = []
    try:
        for path, value in zip(flags, expected):
            if value == "0":
                changed.append(path)
                write(path, "1")
        return run()
    finally:
        errors = []
        for path in reversed(changed):
            try:
                if read(path) == "1":
                    write(path, "0")
            except Exception:
                errors.append(path)
        if errors:
            raise RuntimeError("check forwarding restoration for " + ", ".join(errors))

def main():
    uid, gid = int(os.environ["SUDO_UID"]), int(os.environ["SUDO_GID"])
    if uid <= 0 or os.geteuid() != 0:
        raise SystemExit("Run sol anchor setup as the Sol user")
    exe, dev, ino, directory, v4, v6 = sys.argv[1:]
    fd = os.open(exe, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    st = os.fstat(fd)
    if (not stat.S_ISREG(st.st_mode) or st.st_mode & 0o6022 or st.st_uid not in (0, uid)
            or (st.st_dev, st.st_ino) != (int(dev), int(ino))):
        raise SystemExit("Sol executable changed or is unsafe")
    if v6 == "0":
        routes = subprocess.check_output(["/usr/sbin/ip", "-6", "route", "show", "table", "all", "proto", "ra"])
        if routes.strip():
            raise SystemExit("IPv6 router advertisements are in use. Review host forwarding with the network administrator first.")
    def run():
        command = ["/usr/bin/setpriv", "--reuid", str(uid), "--regid", str(gid),
                   "--init-groups", "--reset-env", "--no-new-privs",
                   "--bounding-set=-all,+net_admin", "--inh-caps=-all,+net_admin",
                   "--ambient-caps=-all,+net_admin", "--", "/proc/self/fd/" + str(fd),
                   "anchor-worker", directory]
        proc = subprocess.Popen(command, pass_fds=(fd,), cwd="/", env={"PATH":"/usr/sbin:/usr/bin:/sbin:/bin"})
        def stop(*_):
            proc.terminate()
        for sig in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP):
            signal.signal(sig, stop)
        return proc.wait()
    return supervise([v4, v6], run)

if __name__ == "__main__":
    sys.exit(main())
