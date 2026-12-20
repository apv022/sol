#!/bin/sh
# A disposable VM for the Anchor exit lab, for machines whose own kernel cannot run it (no IPv6,
# or no permission for TUN/nftables in network namespaces). QEMU with TCG needs no KVM.
#
#   scripts/exit-lab-vm.sh image DIR        build DIR/root.img and DIR/vmlinuz: an Ubuntu 24.04
#                                           userland (Docker Hub ubuntu:24.04 plus iproute2, nftables,
#                                           tcpdump, dnsmasq, busybox) and Ubuntu's 6.8 kernel + modules
#   scripts/exit-lab-vm.sh run DIR LABDIR   boot it with LABDIR (from install-exit-lab.sh) at /host;
#                                           LABDIR/run.sh runs, results land in LABDIR/out
#
# Needs: docker, qemu-system-x86_64, apt-get download (Ubuntu archive), mkfs.ext4.
set -eu
kver=6.8.0-155-generic
case "${1:-}" in
image)
    dir=$2
    mkdir -p "$dir/deb"
    (cd "$dir/deb" && apt-get download "linux-image-unsigned-$kver" "linux-modules-$kver" "linux-modules-extra-$kver")
    rm -rf "$dir/kroot" "$dir/rootfs" && mkdir -p "$dir/kroot" "$dir/rootfs"
    for d in "$dir"/deb/*.deb; do dpkg -x "$d" "$dir/kroot"; done
    cp "$dir/kroot/boot/vmlinuz-$kver" "$dir/vmlinuz"
    cat >"$dir/Dockerfile" <<DOCKER
FROM ubuntu:24.04
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    iproute2 nftables tcpdump dnsmasq-base busybox kmod procps util-linux coreutils diffutils iputils-ping ca-certificates \
    && rm -rf /var/lib/apt/lists/*
COPY kroot/lib/modules /lib/modules
RUN depmod -a $kver
DOCKER
    docker build -q -t sol-exit-vm:1 "$dir"
    docker run --rm -v "$dir/rootfs:/out" sol-exit-vm:1 sh -c 'for d in bin boot etc home lib lib64 opt root sbin srv usr var; do [ -e /$d ] && cp -a /$d /out/; done; mkdir -p /out/proc /out/sys /out/dev /out/run /out/tmp /out/host /out/lab'
    cat >"$dir/rootfs/lab/init" <<'INIT'
#!/bin/sh
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
mount -t proc proc /proc; mount -t sysfs sys /sys; mount -t devtmpfs dev /dev
mkdir -p /dev/pts; mount -t devpts devpts /dev/pts; mount -t tmpfs tmpfs /run; mount -t tmpfs tmpfs /tmp
for m in 9pnet_virtio 9p veth tun bridge nf_tables nft_masq nft_nat nft_fib_inet nft_fib_ipv4 nft_fib_ipv6 nft_ct nft_chain_nat nft_redir nft_reject_inet nf_conntrack; do modprobe $m 2>/dev/null; done
mount -t 9p -o trans=virtio,version=9p2000.L,msize=262144 host /host
ip link set lo up
mkdir -p /host/out
[ -x /host/run.sh ] && { /host/run.sh >/host/out/console.log 2>&1; echo "RUN_EXIT=$?" >>/host/out/console.log; }
sync; echo o >/proc/sysrq-trigger; sleep 5
INIT
    chmod 755 "$dir/rootfs/lab/init"
    rm -f "$dir/root.img" && mkfs.ext4 -q -d "$dir/rootfs" "$dir/root.img" 2500M
    echo "image ready in $dir"
    ;;
run)
    dir=$2 lab=$3
    mkdir -p "$lab/out"
    cp "$dir/root.img" "$lab/out/.disk.img"
    rm -f "$lab/out/console.log"
    rc=0
    timeout "${VM_TIMEOUT:-1800}" qemu-system-x86_64 -machine q35,accel=tcg -cpu max -smp "${VM_CPUS:-4}" -m 3072 \
        -kernel "$dir/vmlinuz" -append "console=ttyS0 root=/dev/vda rw init=/lab/init quiet panic=-1 net.ifnames=0" \
        -drive file="$lab/out/.disk.img",format=raw,if=virtio \
        -virtfs local,path="$lab",mount_tag=host,security_model=none,id=host \
        -nic none -nographic -no-reboot >"$lab/out/serial.log" 2>&1 || rc=$?
    rm -f "$lab/out/.disk.img"
    cat "$lab/out/console.log"
    test "$rc" = 0 && grep -qx "RUN_EXIT=0" "$lab/out/console.log" || exit 1
    ;;
*)
    sed -n '2,12p' "$0" >&2
    exit 2
    ;;
esac
