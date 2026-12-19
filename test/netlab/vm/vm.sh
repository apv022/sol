# Host-side control of the lab VM. Sourced by run.sh (bash).
# vm_boot DISK_DIR SHARE: boot a throwaway qcow2 overlay of the cached disk with
# SHARE (the run's output directory) as the 9p tag "qa"; no network NIC.
# vm_run TIMEOUT SCRIPT: run SCRIPT as root in the VM, print its output, return its status.
# vm_stop: power off and remove the overlay.

: "${QA_VM_MEM:=5120}"
: "${QA_VM_CPUS:=4}"

vm_boot() {
    local disk=$1
    VM_SHARE=$2
    VM_DIR="$VM_SHARE/vm"
    mkdir -p "$VM_DIR" "$VM_SHARE/ctl/in" "$VM_SHARE/ctl/out"
    rm -f "$VM_SHARE/ctl/agent-ready"
    qemu-img create -q -f qcow2 -b "$disk/qa-arch.raw" -F raw "$VM_DIR/overlay.qcow2"
    local accel=tcg,thread=multi
    [ -w /dev/kvm ] && accel=kvm
    qemu-system-x86_64 -machine q35 -accel "$accel" -cpu max -smp "$QA_VM_CPUS" -m "$QA_VM_MEM" \
        -display none -serial "file:$VM_DIR/console.log" -monitor "unix:$VM_DIR/monitor.sock,server,nowait" \
        -kernel "$disk/vmlinuz" -append "root=/dev/vda rw console=ttyS0 init=/usr/lib/systemd/systemd" \
        -drive "file=$VM_DIR/overlay.qcow2,if=virtio,format=qcow2" \
        -virtfs "local,path=$VM_SHARE,mount_tag=qa,security_model=none,id=qa" -nic none \
        >"$VM_DIR/qemu.log" 2>&1 &
    VM_PID=$!
    local i
    for i in $(seq 1 120); do
        [ -f "$VM_SHARE/ctl/agent-ready" ] && return 0
        kill -0 "$VM_PID" 2>/dev/null || { echo "qemu exited, see $VM_DIR/qemu.log" >&2; return 1; }
        sleep 2
    done
    echo "lab VM did not come up in 240s (see $VM_DIR/console.log)" >&2
    return 1
}

vm_run() {
    local t=$1 n
    shift
    n=c$(date +%s%N)
    printf '%s\n' "$*" >"$VM_SHARE/ctl/in/.$n"
    mv "$VM_SHARE/ctl/in/.$n" "$VM_SHARE/ctl/in/$n.sh"
    local deadline=$(($(date +%s) + t))
    while [ ! -f "$VM_SHARE/ctl/out/$n.rc" ]; do
        if [ "$(date +%s)" -gt "$deadline" ]; then
            echo "vm_run: timed out after ${t}s" >&2
            return 124
        fi
        kill -0 "$VM_PID" 2>/dev/null || { echo "vm_run: VM died" >&2; return 125; }
        sleep 1
    done
    cat "$VM_SHARE/ctl/out/$n.out"
    return "$(cat "$VM_SHARE/ctl/out/$n.rc")"
}

vm_stop() {
    [ -n "${VM_PID:-}" ] || return 0
    echo system_powerdown | timeout 5 socat - "UNIX-CONNECT:$VM_DIR/monitor.sock" >/dev/null 2>&1 || :
    for _ in $(seq 1 30); do kill -0 "$VM_PID" 2>/dev/null || break; sleep 1; done
    kill "$VM_PID" 2>/dev/null || :
    wait "$VM_PID" 2>/dev/null || :
    rm -f "$VM_DIR/overlay.qcow2"
    VM_PID=
}
