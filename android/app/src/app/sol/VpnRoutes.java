package app.sol;

import android.net.VpnService;
import android.system.OsConstants;

/** Apply the node's routing plan without pinning the VPN to a stale uplink. */
final class VpnRoutes {
    private VpnRoutes() { }

    static void apply(VpnService.Builder b, VpnPolicy.Spec spec) {
        b.setMtu(1280);
        for (String[] ad : spec.addresses) b.addAddress(ad[0], Integer.parseInt(ad[1]));
        for (String[] rt : spec.routes) b.addRoute(rt[0], Integer.parseInt(rt[1]));
        for (String d : spec.dns) b.addDnsServer(d);
        if (spec.bypassIPv4) b.allowFamily(OsConstants.AF_INET);
        // The excluded Sol UID uses the platform default, including after handoff.
        b.setUnderlyingNetworks(null);
        if (android.os.Build.VERSION.SDK_INT >= 29) b.setMetered(false);
    }
}
