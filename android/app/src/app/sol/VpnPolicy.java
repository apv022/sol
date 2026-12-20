package app.sol;

import java.util.ArrayList;
import java.util.List;

/**
 * What the Solnet VPN should look like and what the shell should do about it, as pure logic (no
 * Android types, so android/test/run.sh tests it on a plain JDK). SolnetVpn applies it.
 *
 * <p>The node decides (sol.solnet.status "vpn", and the solnet_vpn event): want is "off",
 * "private" or "exit"; attached is what the node holds now ("none", "private", "exit"). Invariants:
 *
 * <ul>
 *   <li>Private mode routes only my /48 (the device's /128 address, the resolver as the only DNS
 *       server) and lets IPv4 bypass the VPN: a VPN that configures no IPv4 would otherwise block
 *       IPv4 for every app. Everything else stays on the phone's network.
 *   <li>Exit mode routes 0.0.0.0/0 and ::/0 with fixed addresses (the device's Solnet /128 and
 *       the node's local IPv4 /32), no family bypass, the resolver as the only DNS server. The
 *       node keeps my /48 on Solnet and sends the rest only through the Anchor's tunnel or drops
 *       it. The shell keeps its own copy of an exit-mode descriptor, so the capture (and the
 *       block) outlives a node crash; a private-mode descriptor is never kept, so if the node
 *       dies the phone's normal routing returns.
 *   <li>Sol's own app is outside both modes (its node and Tor carry the control connection that
 *       the exit itself rides on).
 * </ul>
 */
final class VpnPolicy {
    private VpnPolicy() { }

    static final String OFF = "off";
    static final String PRIVATE = "private";
    static final String EXIT = "exit";

    /** The handoff protocol version this shell speaks (design/SOLNET.md "Android VPN handoff"). */
    static final int HANDOFF_VERSION = 2;

    /** One VpnService.Builder configuration. */
    static final class Spec {
        String mode;
        final List<String[]> addresses = new ArrayList<>(); // {address, prefix length}
        final List<String[]> routes = new ArrayList<>();
        final List<String> dns = new ArrayList<>();
        /** allowFamily(AF_INET): IPv4 bypasses the VPN. */
        boolean bypassIPv4;
        /** The shell keeps a copy of the descriptor (exit mode). */
        boolean retain;
        /** The handoff's JSON line (without the newline). */
        String hello;
    }

    /**
     * The VPN for want, or null when there should be none or the node's answer is incomplete.
     * address is the device's Solnet address, prefix the /48, dns the resolver, local4 the exit
     * mode's IPv4 address, upstream the phone's resolvers now (IP literals; others are skipped).
     */
    static Spec plan(String want, String address, String prefix, String dns, String local4, List<String> upstream) {
        if (!PRIVATE.equals(want) && !EXIT.equals(want)) return null;
        if (!lit(address) || !address.contains(":") || !lit(dns) || prefix == null) return null;
        String[] pf = prefix.split("/");
        if (pf.length != 2 || !lit(pf[0]) || !pf[1].equals("48")) return null;
        Spec s = new Spec();
        s.mode = want;
        s.addresses.add(new String[]{address, "128"});
        s.dns.add(dns);
        if (PRIVATE.equals(want)) {
            s.routes.add(new String[]{pf[0], "48"});
            s.bypassIPv4 = true;
        } else {
            if (!lit(local4) || local4.contains(":")) return null;
            s.addresses.add(new String[]{local4, "32"});
            s.routes.add(new String[]{"0.0.0.0", "0"});
            s.routes.add(new String[]{"::", "0"});
            s.retain = true;
        }
        StringBuilder j = new StringBuilder("{\"v\":").append(HANDOFF_VERSION).append(",\"mode\":\"").append(want).append("\",\"dns\":[");
        int n = 0;
        if (upstream != null) {
            for (String u : upstream) {
                if (!lit(u)) continue; // literals hold no quotes or backslashes
                if (n++ > 0) j.append(',');
                j.append('"').append(u).append('"');
            }
        }
        s.hello = j.append("]}").toString();
        return s;
    }

    private static boolean lit(String s) { return s != null && DnsPolicy.literal(s); }

    /** What the shell does about the node's wish. */
    enum Step { NONE, STOP, ESTABLISH, HAND_AGAIN }

    /**
     * want and attached from the node, established the mode of the VPN this shell built (null:
     * none), holding whether it keeps an exit-mode descriptor, solnet whether Solnet is on in the
     * node (an interface can only be attached then).
     */
    static Step step(String want, String attached, String established, boolean holding, boolean solnet) {
        if (!PRIVATE.equals(want) && !EXIT.equals(want)) return established == null && !holding ? Step.NONE : Step.STOP;
        if (!want.equals(established)) return Step.ESTABLISH;
        if (want.equals(attached)) return Step.NONE;
        if (!solnet) return Step.NONE; // nothing can be attached yet; the exit block stays
        return EXIT.equals(want) && holding ? Step.HAND_AGAIN : Step.ESTABLISH;
    }
}
