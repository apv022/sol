package app.sol;

public class ApkPolicyTest {
    static boolean allowed(String pkg, String version, int code, String... signers) {
        return ApkPolicy.upgrade("org.reader", "2.0", 7, new String[]{"A"}, pkg, version, code, signers);
    }
    static boolean rolled(String... history) {
        return ApkPolicy.upgrade("org.reader", "2.0", 7, new String[]{"A","B"}, "org.reader", "2.0", 8, history);
    }
    static void source() {
        String pkg = "org.example.reader", cert = "a".repeat(64);
        java.util.Map<String,String> f = new java.util.HashMap<>();
        f.put("publisher", "a".repeat(52));
        f.put("method", "sol-channel");
        f.put("format", "apk");
        if (!ApkPolicy.source(f, pkg, cert)) throw new AssertionError("legacy channel");
        f.put("method", "github-channel");
        f.put("repository", "small-team/reader");
        if (ApkPolicy.source(f, pkg, cert)) throw new AssertionError("missing identity");
        f.put("package", pkg);
        f.put("cert", cert);
        if (!ApkPolicy.source(f, pkg, cert) || ApkPolicy.source(f, pkg, "b".repeat(64))
                || ApkPolicy.source(f, "app.sol", cert)) throw new AssertionError("identity");
        for (String[] bad : new String[][] {{"Repository","small-team/reader"}, {"publisher","install"},
                {"publisher","b".repeat(52)}, {"format","sol-app"}, {"repository","../other"},
                {"repository","https://example.org/site"}, {"method","command"}, {"url","file://app"}}) {
            java.util.Map<String,String> altered = new java.util.HashMap<>(f);
            altered.put(bad[0], bad[1]);
            if (ApkPolicy.source(altered, pkg, cert)) throw new AssertionError(bad[0]);
        }
    }

    public static void main(String[] args) {
        source();
        if (!allowed("org.reader", "2.0", 8, "A")
                || allowed("app.sol", "2.0", 8, "A")
                || allowed("org.other", "2.0", 8, "A")
                || allowed("org.reader", "2.0", 8, "B")
                || !allowed("org.reader", "2.0", 8, "A", "B")
                || rolled("A") || rolled("A", "C") || !rolled("A", "B", "C")
                || ApkPolicy.upgrade("org.reader", "2.0", 1L<<32, new String[]{"A"}, "org.reader", "2.0", 8, new String[]{"A"})
                || !ApkPolicy.upgrade("org.reader", "2.0", 8, new String[]{"A"}, "org.reader", "2.0", 1L<<32, new String[]{"A"})
                || allowed("org.reader", "2.0", 8)
                || allowed("org.reader", "1.0", 8, "A")
                || allowed("org.reader", "2.0", 7, "A")) throw new AssertionError();
        System.out.println("ApkPolicy OK");
    }
}
