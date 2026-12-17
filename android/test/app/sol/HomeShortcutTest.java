package app.sol;

public final class HomeShortcutTest {
    private static void check(boolean pass, String reason) {
        if (!pass) throw new AssertionError(reason);
    }

    public static void main(String[] args) {
        check(HomeShortcut.allowed("http://home.sol", "GET", true, true), "bare home");
        check(HomeShortcut.allowed("http://HOME.SOL:80/", "GET", true, true), "canonical default port");
        for (String url : new String[]{"https://home.sol/", "http://home.sol:7777/",
                "http://user@home.sol/", "http://home.sol/admin/", "http://home.sol/?to=admin",
                "http://home.sol/#/apps", "http://home.sol//", "http://home.sol.example/",
                "http://home.sol./", "http://%68ome.sol/"}) {
            check(!HomeShortcut.allowed(url, "GET", true, true), url);
        }
        check(!HomeShortcut.allowed("http://home.sol/", "POST", true, true), "post");
        check(!HomeShortcut.allowed("http://home.sol/", "GET", false, true), "subframe");
        check(!HomeShortcut.allowed("http://home.sol/", "GET", true, false), "unexpected navigation");
        System.out.println("HomeShortcutTest OK");
    }
}
