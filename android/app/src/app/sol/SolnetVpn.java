package app.sol;

import android.content.Context;
import android.content.Intent;
import android.net.ConnectivityManager;
import android.net.LinkProperties;
import android.net.LocalSocket;
import android.net.LocalSocketAddress;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.VpnService;
import android.os.ParcelFileDescriptor;
import android.util.Log;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.BufferedReader;
import java.io.File;
import java.io.FileDescriptor;
import java.io.IOException;
import java.io.InputStreamReader;
import java.io.OutputStream;
import java.net.InetAddress;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;

/**
 * Solnet system routing on Android (design/SOLNET.md "System mode"): a VPN that routes only my
 * personal /48, with the node's .sol resolver as its DNS, so every app reaches my devices'
 * shared services by name.
 *
 * <p>Invariants: Android asks the user once (VpnService.prepare, in SolWeb); only the /48 is
 * routed, never the default route; Sol itself is outside the VPN, so its own sync never depends
 * on it; the interface's file descriptor goes to the node over its private socket
 * (solnet-vpn.sock, same uid only) and this service keeps no copy, so the node's detach closes
 * the interface. Another VPN taking over (onRevoke) turns system routing off in the node.
 */
public final class SolnetVpn extends VpnService {
    static final String TAG = "SolnetVpn";
    static final String ACTION_START = "app.sol.solnet.START";
    static final String ACTION_STOP = "app.sol.solnet.STOP";

    /** Told the outcome of a start or stop (SolWeb shows it); called on a worker thread. */
    interface Listener { void changed(boolean on, String error); }
    static volatile Listener listener;

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        String a = intent == null ? null : intent.getAction();
        if (ACTION_STOP.equals(a)) {
            new Thread(() -> {
                String[] r = NodeService.cli2(this, "do", "sol.solnet.set", "--system", "off", "--json");
                tell(false, r[0].equals("0") ? "" : r[1]);
                stopSelf();
            }, "solnet-vpn-stop").start();
            return START_NOT_STICKY;
        }
        new Thread(this::start, "solnet-vpn-start").start();
        return START_NOT_STICKY;
    }

    /** Builds the VPN from the node's status and hands it over. */
    private void start() {
        String[] r = NodeService.cli2(this, "do", "sol.solnet.status", "--json");
        if (!r[0].equals("0")) { fail("the node did not answer: " + r[1]); return; }
        ParcelFileDescriptor pfd = null;
        try {
            JSONObject st = new JSONObject(r[1]);
            if (!st.optBoolean("enabled")) { fail("turn Solnet on first"); return; }
            String addr = st.getString("address"), dns = st.getString("dns"), prefix = st.getString("prefix");
            String[] pf = prefix.split("/");
            JSONArray upstream = new JSONArray();
            for (InetAddress ia : phoneResolvers()) upstream.put(ia.getHostAddress());
            if (upstream.length() == 0) { fail("No network DNS available. Connect and try again."); return; }
            Builder b = new Builder()
                    .setSession("Solnet")
                    .setMtu(1280)
                    .addAddress(addr, 128)
                    .addRoute(pf[0], Integer.parseInt(pf[1]))
                    .addDnsServer(dns);
            try {
                b.addDisallowedApplication(getPackageName()); // Sol's own traffic never rides it
            } catch (android.content.pm.PackageManager.NameNotFoundException e) {
                fail("could not keep Sol outside the VPN");
                return;
            }
            // A VPN that configures no IPv4 blocks IPv4 for every app; Solnet routes only the
            // /48 and must leave all other traffic, IPv4 included, as it was.
            b.allowFamily(android.system.OsConstants.AF_INET);
            if (android.os.Build.VERSION.SDK_INT >= 29) b.setMetered(false);
            pfd = b.establish();
            if (pfd == null) { fail("Android did not allow the VPN (switch System routing on again to be asked)"); return; }
            String err = handOff(pfd.getFileDescriptor(), new JSONObject().put("dns", upstream).toString());
            if (err != null) { fail(err); return; }
            tell(true, "");
        } catch (JSONException | IOException | RuntimeException e) {
            fail("could not start the VPN: " + e.getMessage());
        } finally {
            if (pfd != null) try { pfd.close(); } catch (IOException ignored) {} // the node holds its own copy
        }
    }

    /** Sends the interface to the node with one JSON line; returns null or the node's error. */
    private String handOff(FileDescriptor fd, String json) throws IOException, JSONException {
        File sock = new File(NodeService.dataDir(this), "solnet-vpn.sock");
        try (LocalSocket s = new LocalSocket()) {
            s.connect(new LocalSocketAddress(sock.getAbsolutePath(), LocalSocketAddress.Namespace.FILESYSTEM));
            s.setFileDescriptorsForSend(new FileDescriptor[]{fd});
            OutputStream out = s.getOutputStream();
            out.write((json + "\n").getBytes(StandardCharsets.UTF_8));
            out.flush();
            BufferedReader in = new BufferedReader(new InputStreamReader(s.getInputStream(), StandardCharsets.UTF_8));
            String line = in.readLine();
            if (line == null) return "the node refused the VPN";
            JSONObject ans = new JSONObject(line);
            return ans.optBoolean("ok") ? null : ans.optString("error", "the node refused the VPN");
        }
    }

    /** The resolvers of the phone's own network, for names that are not .sol. */
    private InetAddress[] phoneResolvers() {
        ConnectivityManager cm = getSystemService(ConnectivityManager.class);
        if (cm == null) return new InetAddress[0];
        // Sol is excluded from the VPN. Prefer its default network over a dormant uplink.
        Network active = cm.getActiveNetwork();
        if (active != null) {
            NetworkCapabilities caps = cm.getNetworkCapabilities(active);
            LinkProperties props = cm.getLinkProperties(active);
            if (caps != null && !caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN)
                    && props != null && !props.getDnsServers().isEmpty())
                return props.getDnsServers().toArray(new InetAddress[0]);
        }
        for (Network n : cm.getAllNetworks()) {
            NetworkCapabilities nc = cm.getNetworkCapabilities(n);
            if (nc == null || nc.hasTransport(NetworkCapabilities.TRANSPORT_VPN)
                    || !nc.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)) continue;
            LinkProperties lp = cm.getLinkProperties(n);
            if (lp != null && !lp.getDnsServers().isEmpty()) return lp.getDnsServers().toArray(new InetAddress[0]);
        }
        return new InetAddress[0];
    }

    @Override
    public void onRevoke() {
        // Another VPN took over, or the user disconnected Solnet in Android's settings.
        new Thread(() -> {
            NodeService.cli2(this, "do", "sol.solnet.set", "--system", "off", "--json");
            tell(false, "Android turned the Solnet VPN off (another VPN, or its settings)");
            stopSelf();
        }, "solnet-vpn-revoke").start();
    }

    private void fail(String why) {
        Log.w(TAG, why);
        tell(false, why);
        stopSelf();
    }

    private static void tell(boolean on, String error) {
        Listener l = listener;
        if (l != null) l.changed(on, error);
    }

    /** Whether system routing is switched on in the node's config (with Solnet on). */
    static boolean wanted(Context c) {
        try {
            File cfg = new File(NodeService.dataDir(c), "config.json");
            if (!cfg.exists()) return false;
            JSONObject j = new JSONObject(new String(Files.readAllBytes(cfg.toPath()), StandardCharsets.UTF_8));
            return j.optBoolean("solnet", false) && j.optBoolean("solnet_system", false);
        } catch (IOException | JSONException e) {
            return false;
        }
    }

    /** At node start: brings the VPN back if it is wanted and Android still allows it. */
    static void nodeReady(Context c) {
        if (wanted(c) && VpnService.prepare(c) == null) {
            c.startService(new Intent(c, SolnetVpn.class).setAction(ACTION_START));
        }
    }
}
