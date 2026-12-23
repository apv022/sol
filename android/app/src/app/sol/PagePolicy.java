package app.sol;

import java.util.Locale;

/**
 * What a page in Sol's WebView may ask of the phone, as pure logic (no Android types, so
 * android/test/run.sh tests it on a plain JDK). window.SolAndroid is there on every page the
 * WebView shows, and those include pages this device did not write: a contact's app
 * (app.name.localhost), another device's site (name.solnet.localhost). Invariants: only Home and
 * the apps installed here (one label before .localhost) get answers; what changes the phone or
 * the node is Home's alone; a page names only files of its own origin.
 */
final class PagePolicy {
    private PagePolicy() { }

    /** Sol Home itself. */
    static boolean home(String page, int port) {
        return page != null && page.startsWith("http://localhost:" + port + "/");
    }

    /** Home, or an app installed on this device. */
    static boolean own(String page, int port) {
        return home(page, port) || DeviceAccess.app(page, port) != null;
    }

    /** Home, or the one app id. */
    static boolean homeOr(String id, String page, int port) {
        return home(page, port) || id.equals(DeviceAccess.app(page, port));
    }

    /** scheme://host:port/ of a plain local URL, or null. */
    private static String origin(String url, int port) {
        if (url == null || !url.startsWith("http://")) return null;
        int slash = url.indexOf('/', 7);
        if (slash < 0) return null;
        String host = url.substring(7, slash);
        return host.matches("([a-z0-9-]+\\.)*localhost:" + port) ? url.substring(0, slash + 1) : null;
    }

    /** Whether page and url are of one local origin. */
    static boolean sameOrigin(String page, String url, int port) {
        String a = origin(page, port);
        return a != null && a.equals(origin(url, port));
    }

    /** Whether a file page led to may be saved: another device's or person's page has only its own. */
    static boolean save(String page, String url, int port) {
        return origin(url, port) != null && (own(page, port) || sameOrigin(page, url, port));
    }

    /**
     * Whether a file page led to may be handed to another app: as for save, and an Android
     * package only from Home or an app installed here (a contact's page must not bring up the
     * installer).
     */
    static boolean view(String page, String url, String type, String name, int port) {
        return save(page, url, port) && (own(page, port) || !apk(type) && !apk(name) && !apk(url));
    }

    private static boolean apk(String s) {
        if (s == null) return false;
        String l = s.toLowerCase(Locale.ROOT);
        return l.contains("vnd.android.package-archive") || l.matches("(?s).*\\.(apk|apks|apkm|xapk)([?&#;\"'\\s].*)?");
    }

    /**
     * Whether a link to another program may leave the WebView. Never from a frame, and never one
     * that names a component or a file on this phone. Home and the apps here may use any other
     * scheme; other pages only the common ones, and only when the person tapped.
     */
    static boolean leave(String page, String scheme, boolean mainFrame, boolean gesture, int port) {
        if (scheme == null || !mainFrame) return false;
        String s = scheme.toLowerCase(Locale.ROOT);
        switch (s) {
            case "http": case "https": case "mailto": case "tel": case "sms": case "smsto": case "geo":
                return gesture || own(page, port);
            case "intent": case "android-app": case "sol-app": case "content": case "file":
            case "javascript": case "data": case "blob": case "about":
                return false;
            default:
                return own(page, port) && gesture;
        }
    }

    /** The most bytes one file shared into Sol may have. */
    static final long MAX_SHARED = 4L * 1024 * 1024 * 1024;

    /**
     * Whether a URI another app shared into Sol may be read: a content:// one, and not from Sol's
     * own providers (Sol can read its private files, the app that shared the URI can not).
     */
    static boolean shared(String scheme, String authority) {
        if (!"content".equals(scheme) || authority == null) return false;
        String a = authority.substring(authority.lastIndexOf('@') + 1).toLowerCase(Locale.ROOT);
        return !a.isEmpty() && !a.equals("app.sol") && !a.startsWith("app.sol.");
    }
}
