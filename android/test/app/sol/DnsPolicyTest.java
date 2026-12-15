package app.sol;

import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;

/** DnsPolicy on a plain JDK (android/test/run.sh): what the node's DNS servers file holds. */
public final class DnsPolicyTest {
    private static int failed;

    private static void check(boolean ok, String what) {
        if (!ok) { failed++; System.err.println("FAIL: " + what); }
    }

    public static void main(String[] args) {
        check(DnsPolicy.contents(Arrays.asList("192.168.1.1", "/2001:db8::53", "fe80::1%wlan0")).equals("192.168.1.1\n2001:db8::53\nfe80::1%wlan0\n"),
                "addresses in order, InetAddress slash dropped, zone kept");
        check(DnsPolicy.contents(Arrays.asList("10.0.0.1", " 10.0.0.1 ", null)).equals("10.0.0.1\n"), "duplicates and nulls dropped");
        check(DnsPolicy.contents(new ArrayList<>()).isEmpty(), "no network: empty file");
        for (String bad : new String[]{"", "0.0.0.0", "256.1.1.1", "1.2.3", "1.2.3.4.5", "dns.google", "1.2.3.4%wlan0",
                "fe80::1%", "fe80::1%wl an0", "::1\n9.9.9.9", "abc", "1:2", "a".repeat(70)})
            check(!DnsPolicy.literal(bad), "rejected: " + bad);
        for (String ok : new String[]{"8.8.8.8", "::1", "2001:4860:4860::8888", "fe80::1%wlan0", "::ffff:1.2.3.4"})
            check(DnsPolicy.literal(ok), "accepted: " + ok);
        List<String> many = new ArrayList<>();
        for (int i = 1; i <= 20; i++) many.add("10.0.0." + i);
        check(DnsPolicy.contents(many).split("\n").length == DnsPolicy.MAX_SERVERS, "capped at MAX_SERVERS");
        if (failed > 0) System.exit(1);
        System.out.println("DnsPolicyTest: ok");
    }
}
