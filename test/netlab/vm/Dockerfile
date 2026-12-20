# Lab VM root filesystem: the Arch client image plus a kernel's modules, X tools
# and the guest agent. Built by build-rootfs.sh; never pushed anywhere.
ARG BASE=qa-archclient
FROM ${BASE}
ARG KVER
COPY ctx/modules/ /usr/lib/modules/
COPY ctx/qa-x/ /opt/qa-x/
COPY ctx/xkb/ /usr/share/X11/xkb/
COPY guest/qa-agent.sh guest/qa-netlab-etc.sh /usr/local/sbin/
COPY guest/qa-agent.service guest/qa-netlab-etc.service /etc/systemd/system/
RUN depmod "$KVER" \
 && printf '#!/bin/sh\nLD_LIBRARY_PATH=/opt/qa-x/lib exec /opt/qa-x/bin/xkbcomp "$@"\n' >/usr/bin/xkbcomp && chmod 755 /usr/bin/xkbcomp \
 && printf '9pnet_virtio\n9p\nveth\ntun\nnf_tables\n' >/etc/modules-load.d/qa.conf \
 && echo 'qa /qa 9p trans=virtio,version=9p2000.L,msize=262144,cache=none,nofail 0 0' >/etc/fstab \
 && mkdir -p /qa /etc/systemd/system/serial-getty@ttyS0.service.d \
 && printf '[Service]\nExecStart=\nExecStart=-/sbin/agetty --autologin root --keep-baud 115200,57600,38400,9600 - $TERM\n' \
      >/etc/systemd/system/serial-getty@ttyS0.service.d/autologin.conf \
 && systemctl enable qa-agent.service qa-netlab-etc.service \
 && tr -d - </proc/sys/kernel/random/uuid >/etc/machine-id \
 && systemctl is-enabled systemd-resolved.service | grep -qx disabled
