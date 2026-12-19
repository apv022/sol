package app.sol;

import java.util.Arrays;

/** Compare PackageManager's archive metadata with the receipt and installed identity. */
final class ApkPolicy {
    static boolean upgrade(String pkg, String version, int installedCode, Object[] installedSigners,
                           String nextPackage, String nextVersion, int nextCode, Object[] nextSigners) {
        return pkg != null && !pkg.isEmpty() && pkg.equals(nextPackage)
                && version != null && !version.isEmpty() && version.equals(nextVersion)
                && nextCode > installedCode && nextSigners != null && nextSigners.length > 0
                && Arrays.equals(nextSigners, installedSigners);
    }
}
