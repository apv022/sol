package app.sol;

/** SharePolicy on a plain JDK (android/test/run.sh): who may share what, and the safe name, type and size. */
public final class SharePolicyTest {
    private static int failed;

    private static void check(boolean ok, String what) {
        if (!ok) { failed++; System.err.println("FAIL: " + what); }
    }

    private static final String FILES = "http://files.localhost:7777/";
    private static final String ASK = "/raw?path=Reports%2Fq1.csv&v=sha256%3Aab12-_Z&download=1";

    public static void main(String[] args) {
        // The Files page asking for one file of its own origin.
        check(ASK.equals(SharePolicy.request(FILES, ASK, 7777)), "relative /raw url");
        check(ASK.equals(SharePolicy.request(FILES + "#/Reports", "http://files.localhost:7777" + ASK, 7777)), "absolute same-origin url");
        check("/raw?path=a.txt".equals(SharePolicy.request(FILES, "/raw?path=a.txt", 7777)), "path alone");

        // Other pages (other apps, the launcher, other sites) may not ask, even for a Files URL.
        for (String page : new String[]{"http://notes.localhost:7777/", "http://localhost:7777/", "http://evil.example/", "https://files.localhost:7777/",
                "http://files.localhost:8888/", "http://files.localhost.evil.example:7777/", null, "not a url"})
            check(SharePolicy.request(page, ASK, 7777) == null, "page refused: " + page);

        // The Files page may name only /raw of its own origin, one file, no earlier version.
        for (String url : new String[]{null, "", "/", "/raw", "/raw?v=abc", "/raw?path=", "/raw?path=a&path=b", "/raw?path=a&blob=old",
                "/raw?path=a&v=" + "x".repeat(161), "/raw?path=a&v=a/b", "/raw?path=a&download=0", "/raw?path=a&x=1",
                "/_sol/actions/files.read", "/raw/../x?path=a", "/rawx?path=a", "/raw?path=a#frag",
                "http://localhost:7777/raw?path=a", "http://notes.localhost:7777/raw?path=a", "http://files.localhost:7778/raw?path=a",
                "http://evil.example/raw?path=a", "https://files.localhost:7777/raw?path=a", "file:///data/data/app.sol/files/x",
                "content://app.sol.documents/document/drive:x", "http://u:p@files.localhost:7777/raw?path=a", "javascript:alert(1)"})
            check(SharePolicy.request(FILES, url, 7777) == null, "url refused: " + url);

        check("text/csv".equals(SharePolicy.mime("text/csv; charset=utf-8")), "mime drops parameters");
        check("text/plain".equals(SharePolicy.mime(" Text/Plain ")), "mime lower case");
        for (String m : new String[]{null, "", "csv", "*/*", "text/*", "text/csv\nx", "a/b/c", "<script>/x", "text/ csv"})
            check("application/octet-stream".equals(SharePolicy.mime(m)), "mime refused: " + m);

        check("q1.csv".equals(SharePolicy.fileName("q1.csv")), "name kept");
        check("a_b_c".equals(SharePolicy.fileName("a/b\\c")), "path separators");
        check("shared".equals(SharePolicy.fileName("..")) && "shared".equals(SharePolicy.fileName("")) && "shared".equals(SharePolicy.fileName(null)) && "shared".equals(SharePolicy.fileName(".")), "empty and dot names");
        check("a_b".equals(SharePolicy.fileName("a\nb")), "control characters");
        check(SharePolicy.fileName("x".repeat(500)).length() == 120, "long names are cut");
        check("Rapport é 日本.txt".equals(SharePolicy.fileName("Rapport é 日本.txt")), "unicode kept");

        check(SharePolicy.fits(-1) && SharePolicy.fits(0) && SharePolicy.fits(SharePolicy.MAX_BYTES) && !SharePolicy.fits(SharePolicy.MAX_BYTES + 1), "size bound");
        check(SharePolicy.failure(0).contains("not running") && SharePolicy.failure(404).contains("no longer")
                && SharePolicy.failure(503).contains("offline") && SharePolicy.failure(403).contains("would not")
                && SharePolicy.failure(418).contains("418"), "failure messages");

        if (failed > 0) { System.err.println(failed + " failed"); System.exit(1); }
        System.out.println("SharePolicyTest ok");
    }
}
