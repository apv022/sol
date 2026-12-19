#!/bin/sh
# Remove glibc and its resolver/NSS pieces from donor library trees so the
# browsers use the Arch client's own glibc, NSS modules and libresolv.
set -eu
for dir in "$@"; do
    cd "$dir"
    rm -f ld-linux-x86-64.so.2 libc.so.6 libm.so.6 libmvec.so.1 libpthread.so.0 libdl.so.2 \
        librt.so.1 libresolv.so.2 libanl.so.1 libutil.so.1 libnsl.so.1 libthread_db.so.1 \
        libBrokenLocale.so.1 libc_malloc_debug.so.0 libmemusage.so libpcprofile.so \
        libnss_*.so* libSegFault.so libcidn.so.1
    rm -rf gconv audit
    # Debian's own glibc symlink farm and static/dev artefacts are not needed.
    rm -f libc.so libm.so libresolv.so libpthread.so libdl.so librt.so
done
