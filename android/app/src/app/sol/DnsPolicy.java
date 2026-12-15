package app.sol;

import java.util.LinkedHashSet;
import java.util.List;
import java.util.Set;

/**
 * The DNS servers file the node reads (internal/sysdns), as pure logic (no Android types, so
 * android/test/run.sh tests it on a plain JDK). The node is built without cgo and cannot ask
 * Android for names, so the shell writes the phone's network resolvers here. Invariants: one
 * address per line, only IPv4 or IPv6 literals (an IPv6 zone such as %wlan0 kept), no
 * duplicates, at most MAX_SERVERS, and an empty file when there is no network (the node then
 * says it has no DNS servers instead of trying a localhost resolver that Android doesn't run).
 */
final class DnsPolicy {
    private DnsPolicy() { }

    /** The file's name in the node's data directory. */
    static final String FILE = "dns-servers";
    /** The environment variable that tells the node where the file is (sysdns.FileEnv). */
    static final String ENV = "SOL_DNS_SERVERS_FILE";
    /** More servers than this are never useful to a stub resolver. */
    static final int MAX_SERVERS = 8;

    /** The file's contents for these host addresses, in order. */
    static String contents(List<String> hosts) {
        Set<String> seen = new LinkedHashSet<>();
        for (String h : hosts) {
            if (h == null) continue;
            h = h.trim();
            if (h.startsWith("/")) h = h.substring(1); // InetAddress.toString() form "/1.2.3.4"
            if (literal(h)) seen.add(h);
            if (seen.size() == MAX_SERVERS) break;
        }
        StringBuilder sb = new StringBuilder();
        for (String h : seen) sb.append(h).append('\n');
        return sb.toString();
    }

    /** Whether h looks like an IP literal: digits and dots, or hex and colons with an optional zone. */
    static boolean literal(String h) {
        if (h.isEmpty() || h.length() > 64) return false;
        String addr = h, zone = "";
        int pct = h.indexOf('%');
        if (pct >= 0) { addr = h.substring(0, pct); zone = h.substring(pct + 1); }
        if (addr.contains(":")) {
            if (!addr.matches("[0-9A-Fa-f:.]+") || addr.indexOf(':') == addr.lastIndexOf(':')) return false;
            return zone.isEmpty() ? pct < 0 : zone.matches("[A-Za-z0-9_.-]{1,32}");
        }
        if (pct >= 0) return false;
        String[] parts = addr.split("\\.", -1);
        if (parts.length != 4) return false;
        for (String p : parts) {
            if (!p.matches("[0-9]{1,3}") || Integer.parseInt(p) > 255) return false;
        }
        return !addr.equals("0.0.0.0");
    }
}
