package app.sol;

public class PagePolicyTest {
    static final int P = 7777;
    static final String HOME = "http://localhost:7777/", FILES = "http://files.localhost:7777/";
    /** Pages this device did not write, and look-alikes. */
    static final String[] OTHERS = {
        null, "", "about:blank", "http://notes.bob.localhost:7777/", "http://nas.solnet.localhost:7777/",
        "http://web.laptop.solnet.localhost:7777/", "http://notes.abc.paired-app.localhost:7777/",
        "http://localhost:7777@evil/", "http://localhost:77777/", "https://localhost:7777/", "http://localhost.evil:7777/",
        "http://files.localhost:7777@evil/", "http://sol.localhost:7777/", "https://example.com/",
    };

    static void check(boolean ok, String what) { if (!ok) throw new AssertionError(what); }

    public static void main(String[] args) {
        check(PagePolicy.home(HOME, P) && PagePolicy.home(HOME + "#/apps", P) && !PagePolicy.home(FILES, P), "home");
        check(PagePolicy.own(HOME, P) && PagePolicy.own(FILES + "x?y#z", P), "own");
        check(PagePolicy.homeOr("calendar", HOME, P) && PagePolicy.homeOr("calendar", "http://calendar.localhost:7777/", P)
                && !PagePolicy.homeOr("calendar", FILES, P), "homeOr");
        for (String o : OTHERS) check(!PagePolicy.own(o, P) && !PagePolicy.home(o, P) && !PagePolicy.homeOr("calendar", o, P), "own " + o);

        String bob = "http://notes.bob.localhost:7777/", apkType = "application/vnd.android.package-archive";
        check(PagePolicy.sameOrigin(FILES, FILES + "raw?path=a", P) && PagePolicy.sameOrigin(bob, bob + "x.pdf", P), "same origin");
        for (String u : new String[]{FILES, HOME, "https://example.com/", "http://notes.bob.localhost:7777@evil/", null})
            check(!PagePolicy.sameOrigin(bob, u, P) && !PagePolicy.save(bob, u, P) && !PagePolicy.view(bob, u, "", "", P), "cross " + u);
        check(PagePolicy.save(FILES, "http://photos.localhost:7777/raw", P) && !PagePolicy.save(FILES, "https://example.com/x", P), "save");
        check(PagePolicy.view(bob, bob + "a.pdf", "application/pdf", "a.pdf", P), "a contact's PDF");
        check(PagePolicy.view(FILES, FILES + "raw?path=a.apk", apkType, "a.apk", P), "my own APK in Files");
        check(!PagePolicy.view(bob, bob + "x", apkType, "x", P) && !PagePolicy.view(bob, bob + "x", "Application/Vnd.Android.Package-Archive; a=b", "", P)
                && !PagePolicy.view(bob, bob + "x.APK?download=0", "", "", P) && !PagePolicy.view(bob, bob + "x", "text/plain", "x.apk", P), "a contact's APK");

        for (String s : new String[]{"https", "HTTP", "mailto", "tel"}) {
            check(PagePolicy.leave(HOME, s, true, false, P) && PagePolicy.leave(bob, s, true, true, P), "leave " + s);
            check(!PagePolicy.leave(bob, s, true, false, P) && !PagePolicy.leave(bob, s, false, true, P) && !PagePolicy.leave(HOME, s, false, true, P), "no leave " + s);
        }
        check(PagePolicy.leave(FILES, "bitcoin", true, true, P) && !PagePolicy.leave(FILES, "bitcoin", true, false, P)
                && !PagePolicy.leave(bob, "bitcoin", true, true, P) && !PagePolicy.leave(bob, "sol", true, true, P), "other schemes");
        for (String s : new String[]{"intent", "sol-app", "android-app", "content", "file", "javascript", "data", null})
            check(!PagePolicy.leave(HOME, s, true, true, P), "leave " + s);

        check(PagePolicy.shared("content", "media") && PagePolicy.shared("content", "com.example.files"), "shared");
        for (String a : new String[]{"app.sol.open", "app.sol.documents", "0@app.sol.share", "APP.SOL.open", "app.sol", "", null})
            check(!PagePolicy.shared("content", a), "shared from " + a);
        check(!PagePolicy.shared("file", "") && !PagePolicy.shared("file", null) && !PagePolicy.shared(null, "media"), "shared scheme");
        System.out.println("PagePolicy OK");
    }
}
