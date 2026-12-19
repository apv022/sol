package app.sol;

import java.net.MalformedURLException;
import java.net.URL;
import java.util.HashSet;
import java.util.Set;

/**
 * What "Share to another app…" may ask of the shell, as pure logic (no Android types, so
 * android/test/run.sh tests it on a plain JDK). Invariants: only an authorized local app may
 * ask; it may name exactly one file of this node (a same-origin /raw?path=… URL, nothing else:
 * no other path, host, port, scheme or earlier version); the bytes are capped; the MIME type and
 * the file name are made safe before they reach another app.
 */
final class SharePolicy {
    private SharePolicy() { }

    /** The most bytes one shared file may take in the app cache. */
    static final long MAX_BYTES = 256L * 1024 * 1024;
    /** A shared copy not replaced by a newer share is deleted after this long. */
    static final long KEEP_MS = 60L * 60 * 1000;

    /**
     * The request path and query to fetch (for example {@code /raw?path=a.csv&v=<hash>&download=1}),
     * or null when the page may not ask for it. page is the top-level URL of the asking WebView.
     */
    static String request(String page, String url, int port) {
        return request(page, url, port, "files");
    }

    static String request(String page, String url, int port, String id) {
        if (id == null || !id.equals(DeviceAccess.app(page, port)) || url == null || url.length() > 8192
                || url.indexOf('\\') >= 0 || url.contains("\r") || url.contains("\n")) return null;
        URL p, u;
        try {
            p = new URL(page);
            u = new URL(p, url);
        } catch (MalformedURLException e) {
            return null;
        }
        if (!id.equals(DeviceAccess.app(u.toExternalForm(), port)) || u.getUserInfo() != null || u.getRef() != null) return null;
        if (!"/raw".equals(u.getPath()) || u.getQuery() == null) return null;
        Set<String> seen = new HashSet<>();
        for (String kv : u.getQuery().split("&", -1)) {
            int eq = kv.indexOf('=');
            String k = eq < 0 ? kv : kv.substring(0, eq);
            String v = eq < 0 ? "" : kv.substring(eq + 1);
            if (!seen.add(k)) return null;
            switch (k) {
                case "path": if (v.isEmpty() || v.length() > 4096) return null; break;
                case "v": if (!v.matches("[0-9A-Za-z_.:%-]{1,160}")) return null; break;
                case "download": if (!"1".equals(v)) return null; break;
                default: return null; // blob=<old version>, or anything else: not the selected file
            }
        }
        return seen.contains("path") ? u.getPath() + "?" + u.getQuery() : null;
    }

    /** A plain type/subtype (parameters dropped), else application/octet-stream. */
    static String mime(String m) {
        if (m == null) return "application/octet-stream";
        int semi = m.indexOf(';');
        String t = (semi < 0 ? m : m.substring(0, semi)).trim().toLowerCase(java.util.Locale.ROOT);
        return t.matches("[a-z0-9][a-z0-9!#$&^_.+-]{0,60}/[a-z0-9][a-z0-9!#$&^_.+-]{0,100}") && !t.endsWith("/*")
                ? t : "application/octet-stream";
    }

    /** A file name with no path parts or control characters, at most 120 chars, never empty. */
    static String fileName(String n) {
        if (n == null) return "shared";
        StringBuilder b = new StringBuilder();
        for (int i = 0; i < n.length() && b.length() < 120; i++) {
            char c = n.charAt(i);
            b.append(c == '/' || c == '\\' || c < 0x20 || c == 0x7f ? '_' : c);
        }
        String s = b.toString().trim();
        return s.isEmpty() || s.equals(".") || s.equals("..") ? "shared" : s;
    }

    /** Whether a response of this length (-1 when unknown) may be stored. */
    static boolean fits(long length) { return length <= MAX_BYTES; }

    /** The message for a failed fetch: status is the HTTP status, 0 when the node did not answer. */
    static String failure(int status) {
        if (status == 0) return "Sol is not running. Open Sol and try again.";
        if (status == 404 || status == 410) return "That file is no longer there.";
        if (status == 401 || status == 403) return "Sol would not give this file to this app.";
        if (status == 416) return "That file is empty or changed. Try again.";
        if (status >= 500) return "This file is not available right now. The device that has it may be offline. Try again when it is back.";
        return "Could not fetch the file (status " + status + ").";
    }
}
