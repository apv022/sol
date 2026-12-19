package app.sol;

public class ApkPolicyTest {
    static boolean allowed(String pkg, String version, int code, String... signers) {
        return ApkPolicy.upgrade("org.reader", "2.0", 7, new String[]{"A"}, pkg, version, code, signers);
    }
    public static void main(String[] args) {
        if (!allowed("org.reader", "2.0", 8, "A")
                || allowed("app.sol", "2.0", 8, "A")
                || allowed("org.other", "2.0", 8, "A")
                || allowed("org.reader", "2.0", 8, "B")
                || allowed("org.reader", "2.0", 8, "A", "B")
                || allowed("org.reader", "2.0", 8)
                || allowed("org.reader", "1.0", 8, "A")
                || allowed("org.reader", "2.0", 7, "A")) throw new AssertionError();
        System.out.println("ApkPolicy OK");
    }
}
