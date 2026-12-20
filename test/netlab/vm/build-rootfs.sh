#!/bin/bash
# build-rootfs.sh CACHE_DIR: build the Arch lab VM disk (raw ext4) and kernel;
# prints the directory holding qa-arch.raw and vmlinuz (cached by input hash).
#
# Why a VM: the lab host may boot with ipv6.disable=1 (this machine does), and
# containers share the host kernel. Solnet system mode is IPv6 (sol0 holds a ULA
# /48), so the client needs its own kernel. Without KVM, QEMU uses TCG.
#
# Root filesystem: the qa-archclient image (Arch userspace from the official
# archlinux:base-devel image plus donor browsers, see client/Dockerfile) with the
# additions in vm/Dockerfile. Kernel: Ubuntu's linux-image-unsigned generic from
# the Ubuntu archive (Arch kernel packages are not reachable). Xvfb, xkbcomp and
# xwd come from the Ubuntu host with their libraries under /opt/qa-x.
# The image is never unpacked on the host: mke2fs (Arch's, >= 1.47.1) builds the
# filesystem straight from the exported tarball, so the rootfs's absolute symlinks
# never resolve against the host.
set -euo pipefail
cache=${1:?cache dir}
here=$(cd "$(dirname "$0")" && pwd)
: "${QA_IMAGE:=qa-archclient}"
: "${QA_KERNEL_PKG:=6.17.0-42-generic}"
mkdir -p "$cache"
key=$( (docker image inspect "$QA_IMAGE" --format '{{.Id}}'; echo "$QA_KERNEL_PKG"; cat "$0" "$here/Dockerfile" "$here"/guest/*) | sha256sum | cut -c1-16)
if [ -f "$cache/$key.done" ]; then
    echo "$cache/$key"
    exit 0
fi
work="$cache/$key"
rm -rf "$work"
ctx="$work/ctx"
mkdir -p "$ctx/qa-x/bin" "$ctx/qa-x/lib" "$ctx/modules" "$work/deb"
(cd "$work/deb" && apt-get download "linux-image-unsigned-$QA_KERNEL_PKG" "linux-modules-$QA_KERNEL_PKG" >/dev/null 2>&1)
for d in "$work"/deb/*.deb; do dpkg-deb -x "$d" "$work/deb/x"; done
cp "$work/deb/x/boot/vmlinuz-$QA_KERNEL_PKG" "$work/vmlinuz"
cp -a "$work/deb/x/lib/modules/$QA_KERNEL_PKG" "$ctx/modules/"
# Lab-only host tools (X server, screenshots, packet capture, JSON) with their
# non-glibc libraries. Lab scripts call them through /opt/qa-x/wrap; nothing of
# the client's own PATH, NSS or resolver comes from here.
mkdir -p "$ctx/qa-x/wrap"
for b in /usr/bin/Xvfb /usr/bin/xkbcomp /usr/bin/xwd /usr/bin/tcpdump /usr/bin/jq; do
    [ -x "$b" ] || { echo "missing host tool $b (apt-get install xvfb x11-xkb-utils x11-apps tcpdump jq)" >&2; exit 1; }
    cp "$b" "$ctx/qa-x/bin/"
    printf '#!/bin/sh\nLD_LIBRARY_PATH=/opt/qa-x/lib exec /opt/qa-x/bin/%s "$@"\n' "$(basename "$b")" >"$ctx/qa-x/wrap/$(basename "$b")"
    chmod 755 "$ctx/qa-x/wrap/$(basename "$b")"
    ldd "$b" | awk '/=> \//{print $3}' | while read -r lib; do
        case "$(basename "$lib")" in
        libc.so.*|libm.so.*|libpthread.so.*|libdl.so.*|librt.so.*|libresolv.so.*|ld-linux*) ;;
        *) cp -L "$lib" "$ctx/qa-x/lib/" ;;
        esac
    done
done
cp -rL /usr/share/X11/xkb "$ctx/xkb"
mkdir -p "$ctx/../guest"
cp "$here"/guest/* "$work/guest/"
cp "$here/Dockerfile" "$work/Dockerfile"
docker build -q -t qa-archvm --build-arg "BASE=$QA_IMAGE" --build-arg "KVER=$QA_KERNEL_PKG" "$work" >/dev/null
cid=$(docker create qa-archvm)
docker export "$cid" >"$work/rootfs.tar"
docker rm "$cid" >/dev/null
docker run --rm -v "$work:/w" archlinux:base-devel mkfs.ext4 -q -F -L qaroot -d /w/rootfs.tar /w/qa-arch.raw 12G
rm -rf "$work/rootfs.tar" "$work/deb" "$ctx"
touch "$cache/$key.done"
echo "$work"
