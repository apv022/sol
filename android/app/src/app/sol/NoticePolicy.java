package app.sol;

final class NoticePolicy {
    static boolean allowed(boolean enabled, boolean sync, long age, long limit) {
        return enabled && (!sync || age <= limit);
    }

    static boolean bound(String pkg, String resolved, String cert, String installed) {
        return !pkg.isEmpty() && !"app.sol".equals(pkg) && pkg.equals(resolved)
                && cert.matches("[0-9a-f]{64}") && cert.equals(installed);
    }
}
