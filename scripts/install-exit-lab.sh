#!/bin/sh
# Build the Anchor exit lab into a new, private directory: the normal sol build (no build tag:
# the lab exercises exactly what ships), exitprobe and the fixture. Run the fixture only inside
# a disposable VM with its own kernel (scripts/exit-lab-vm.sh boots one).
set -eu
[ "$(uname -s)" = Linux ] && [ "${SOL_EXIT_DISPOSABLE:-}" = 1 ] &&
    [ "$#" = 1 ] && [ -n "$1" ] || {
    echo 'Use SOL_EXIT_DISPOSABLE=1 scripts/install-exit-lab.sh /new/absolute/directory' >&2
    exit 2
}
case "$1" in /*) ;; *) exit 2 ;; esac
umask 077
mkdir "$1" "$1/bin"
cd "$(dirname "$0")/.."
export CGO_ENABLED=0 GOOS=linux
go build -o "$1/bin/sol" ./cmd/sol
go build -o "$1/bin/exitprobe" ./scripts/exitprobe
install -m 700 scripts/exit-netns-fixture.sh "$1/exit-netns-fixture.sh"
cat >"$1/run.sh" <<'RUN'
#!/bin/sh
# Runs inside the lab VM (exit-lab-vm.sh mounts this directory at /host).
export PATH=/usr/sbin:/usr/bin:/sbin:/bin HOME=/root
mkdir -p /etc/netns
[ -e /dev/fd ] || ln -s /proc/self/fd /dev/fd
[ -e /dev/stdin ] || ln -s /proc/self/fd/0 /dev/stdin
cd /tmp
if [ -d /host/base ] && [ -f /host/baseline ]; then
    SOL_EXIT_DISPOSABLE=1 PATH=/host/base:$PATH sh /host/exit-netns-fixture.sh /host/out/baseline baseline
else
    SOL_EXIT_DISPOSABLE=1 PATH=/host/bin:$PATH sh /host/exit-netns-fixture.sh /host/out/full full
fi
RUN
chmod 700 "$1/run.sh"
echo "lab in $1; boot it with: scripts/exit-lab-vm.sh image /var/tmp/sol-exit-vm && scripts/exit-lab-vm.sh run /var/tmp/sol-exit-vm $1"
