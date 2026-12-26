package app.sol;

public class WebInsetsTest {
    private static void check(String host, boolean hosted, int left, int top, int right, int bottom, int ime) {
        WebInsets m = new WebInsets(host, left, top, right, bottom, ime, false);
        if (m.hosted != hosted || m.left != (hosted ? left : 0) || m.top != (hosted ? top : 0)
                || m.right != (hosted ? right : 0) || m.bottom + ime != (hosted ? Math.max(bottom, ime) : ime))
            throw new AssertionError(host);
    }

    public static void main(String[] args) {
        for (String host : new String[]{"git.0123456789abcdef.paired-app.localhost",
                "reader.abcdef0123456789.paired-app.localhost"}) {
            check(host, true, 0, 103, 0, 48, 0);
            check(host, true, 112, 54, 88, 0, 0);
            check(host, true, 88, 54, 112, 42, 740);
            check(host, true, 0, 69, 0, 120, 27);
            check(host, true, 0, 0, 0, 0, 0);
        }
        for (String host : new String[]{"localhost", null, "files.localhost", "paired-app.localhost",
                "other.paired-app.localhost.invalid"}) check(host, false, 76, 125, 2, 68, 0);
        for (String host : new String[]{"localhost", "git.0123456789abcdef.paired-app.localhost"}) {
            WebInsets page = new WebInsets(host, 0, 128, 0, 52, 0, true);
            if (!page.consume || page.top != 0 || page.bottom != 0) throw new AssertionError("double inset");
        }
        if (new WebInsets("photos.localhost", 0, 128, 0, 52, 0, false).consume)
            throw new AssertionError("bundled apps keep their viewport");
        System.out.println("WebInsets OK");
    }
}
