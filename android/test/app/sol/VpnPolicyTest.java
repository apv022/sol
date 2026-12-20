package app.sol;

import java.util.Arrays;
import java.util.List;

/** VpnPolicy: the VPN for each wish, and what the shell does about the node's wish. */
public final class VpnPolicyTest {
    private static int failures;

    private static void check(boolean ok, String what) {
        if (!ok) { failures++; System.out.println("FAIL " + what); }
    }

    private static boolean has(List<String[]> l, String a, String b) {
        for (String[] e : l) if (e[0].equals(a) && e[1].equals(b)) return true;
        return false;
    }

    public static void main(String[] args) {
        String addr = "fdfc:731e:1a22:0:e0e5:bd8b:3a31:7f09", prefix = "fdfc:731e:1a22::/48", dns = "fdfc:731e:1a22::53";
        List<String> ups = Arrays.asList("192.168.1.1", "fe80::1%wlan0", "bad\"value", null);

        VpnPolicy.Spec p = VpnPolicy.plan("private", addr, prefix, dns, null, ups);
        check(p != null, "private plan");
        check(p.routes.size() == 1 && has(p.routes, "fdfc:731e:1a22::", "48"), "private routes only the /48");
        check(p.addresses.size() == 1 && has(p.addresses, addr, "128"), "private: one /128 address, no IPv4");
        check(p.bypassIPv4, "private lets IPv4 bypass (a v6-only VPN blocks IPv4 otherwise)");
        check(!p.retain, "private descriptor is not kept: a dead node gives normal routing back");
        check(p.dns.equals(Arrays.asList(dns)), "private DNS is the resolver only");
        check(p.hello.equals("{\"v\":2,\"mode\":\"private\",\"dns\":[\"192.168.1.1\",\"fe80::1%wlan0\"]}"), "private hello: " + p.hello);

        VpnPolicy.Spec e = VpnPolicy.plan("exit", addr, prefix, dns, "10.90.0.2", ups);
        check(e != null, "exit plan");
        check(has(e.routes, "0.0.0.0", "0") && has(e.routes, "::", "0") && e.routes.size() == 2, "exit routes both default routes");
        check(has(e.addresses, addr, "128") && has(e.addresses, "10.90.0.2", "32"), "exit addresses");
        check(!e.bypassIPv4, "exit: no family bypasses the VPN");
        check(e.retain, "exit descriptor kept: the block outlives a node crash");
        check(e.dns.equals(Arrays.asList(dns)), "exit DNS is the resolver only");
        check(e.hello.startsWith("{\"v\":2,\"mode\":\"exit\""), "exit hello");

        check(VpnPolicy.plan("off", addr, prefix, dns, null, ups) == null, "off: no VPN");
        check(VpnPolicy.plan("exit", addr, prefix, dns, null, ups) == null, "exit without local IPv4");
        check(VpnPolicy.plan("exit", addr, prefix, dns, "fd00::1", ups) == null, "exit with a v6 'IPv4'");
        check(VpnPolicy.plan("private", "10.0.0.1", prefix, dns, null, ups) == null, "IPv4 device address refused");
        check(VpnPolicy.plan("private", addr, "fdfc:731e:1a22::/64", dns, null, ups) == null, "not a /48");
        check(VpnPolicy.plan("all", addr, prefix, dns, "10.90.0.2", ups) == null, "unknown wish");

        // step(want, attached, established, holding, solnet)
        check(VpnPolicy.step("off", "none", null, false, true) == VpnPolicy.Step.NONE, "off and nothing built");
        check(VpnPolicy.step("off", "private", "private", false, true) == VpnPolicy.Step.STOP, "off stops a private VPN");
        check(VpnPolicy.step("off", "none", null, true, true) == VpnPolicy.Step.STOP, "off drops a kept descriptor");
        check(VpnPolicy.step("private", "none", null, false, true) == VpnPolicy.Step.ESTABLISH, "Solnet on again: build the VPN again");
        check(VpnPolicy.step("private", "private", "private", false, true) == VpnPolicy.Step.NONE, "in line");
        check(VpnPolicy.step("exit", "private", "private", false, true) == VpnPolicy.Step.ESTABLISH, "exit on: rebuild");
        check(VpnPolicy.step("private", "exit", "exit", true, true) == VpnPolicy.Step.ESTABLISH, "exit off: rebuild private");
        check(VpnPolicy.step("exit", "none", "exit", true, true) == VpnPolicy.Step.HAND_AGAIN, "node restarted: hand the kept descriptor again");
        check(VpnPolicy.step("exit", "none", "exit", true, false) == VpnPolicy.Step.NONE, "Solnet off: keep blocking, nothing to attach");
        check(VpnPolicy.step("private", "none", "private", false, true) == VpnPolicy.Step.ESTABLISH, "private lost: build again");

        if (failures > 0) { System.out.println("VpnPolicyTest: " + failures + " failed"); System.exit(1); }
        System.out.println("VpnPolicyTest ok");
    }
}
