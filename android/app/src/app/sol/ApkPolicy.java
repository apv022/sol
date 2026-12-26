package app.sol;

/** Compare PackageManager's verified archive metadata with the installed signing lineage. */
final class ApkPolicy {
    // The source can describe the installed Android identity, never select it.
    static boolean source(java.util.Map<String,String> fields, String pkg, String cert) {
        for (String key : fields.keySet())
            if (!key.matches("method|format|publisher|repository|package|cert")) return false;
        if (!"apk".equals(fields.get("format")) ||
                !fields.getOrDefault("publisher", "").matches("[a-z2-7]{51}[aq]")) return false;
        boolean github = "github-channel".equals(fields.get("method"));
        if (github || fields.containsKey("package") || fields.containsKey("cert")) {
            if (!pkg.equals(fields.get("package")) || !cert.equals(fields.get("cert"))) return false;
        }
        if (github) return fields.getOrDefault("repository", "").matches(
                "[a-zA-Z0-9][a-zA-Z0-9-]{0,38}/[a-zA-Z0-9][a-zA-Z0-9._-]{0,99}");
        return "sol-channel".equals(fields.get("method")) && !fields.containsKey("repository");
    }

    static boolean upgrade(String pkg, String version, long installedCode, Object[] installedHistory,
                           String nextPackage, String nextVersion, long nextCode, Object[] nextHistory) {
        if (pkg == null || pkg.isEmpty() || !pkg.equals(nextPackage)
                || version == null || version.isEmpty() || !version.equals(nextVersion)
                || installedCode < 0 || nextCode <= installedCode || installedHistory == null
                || installedHistory.length == 0 || nextHistory == null
                || installedHistory.length > nextHistory.length) return false;
        // Android verifies each rotation. Do not accept an older key or a sibling
        // lineage merely because GET_SIGNATURES would return the same root.
        for (int i = 0; i < installedHistory.length; i++)
            if (installedHistory[i] == null || !installedHistory[i].equals(nextHistory[i])) return false;
        return true;
    }
}
