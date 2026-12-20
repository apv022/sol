package app.sol;

import android.content.Context;
import android.content.Intent;
import android.net.LocalSocket;
import android.net.LocalSocketAddress;
import android.net.VpnService;
import android.os.ParcelFileDescriptor;
import android.util.Log;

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
import java.util.ArrayList;
import java.util.List;

/**
 * Solnet system routing on Android (design/SOLNET.md "System mode", "Android VPN handoff"): the
 * VPN that lets every app reach my devices' shared services by name, and, when the node asks for
 * it, captures all traffic for Internet via Anchor.
 *
 * <p>The node decides what the VPN should be (its status "vpn" and the solnet_vpn event, which
 * Notifier forwards here as ACTION_SYNC); this service reconciles with VpnPolicy: it builds,
 * rebuilds or stops the VPN and hands each new interface to the node over its private socket
 * (solnet-vpn.sock, same uid only) with the mode it built. Invariants:
 *
 * <ul>
 *   <li>Android asks the user once (VpnService.prepare, in SolWeb). Without that consent nothing
 *       is built, and the switch says so.
 *   <li>Private mode routes only the /48 with the node's resolver as DNS; IPv4 bypasses. Exit
 *       mode routes everything (VpnPolicy). Sol itself is outside both, so its own sync and the
 *       exit's control connection never depend on the VPN.
 *   <li>A private-mode descriptor is not kept here: if the node dies the interface goes and the
 *       phone's normal routing returns. An exit-mode descriptor is kept, so the interface (and
 *       the block on public traffic) survives a node crash, and is handed over again when the
 *       node is back.
 *   <li>The switch's Off (ACTION_STOP) turns System routing off in the node; an exit capture
 *       stays until the exit itself is switched off. Android revoking the VPN (another VPN, or
 *       its settings) turns System routing and any exit off in the node, since Android has
 *       already restored normal routing.
 *   <li>Always-on: Android may start this service by itself (at boot, or after Sol died); it
 *       then starts the node, waits for it (bounded), and builds what the node wants.
 * </ul>
 */
public final class SolnetVpn extends VpnService {
    static final String TAG = "SolnetVpn";
    static final String ACTION_START = "app.sol.solnet.START";
    static final String ACTION_STOP = "app.sol.solnet.STOP";
    /** Reconcile with the node's wish (its solnet_vpn event, or the node starting). */
    static final String ACTION_SYNC = "app.sol.solnet.SYNC";

    /** Told the outcome of a start or stop (SolWeb shows it); called on a worker thread. */
    interface Listener { void changed(boolean on, String error); }
    static volatile Listener listener;

    private static final Object LOCK = new Object();
    /** The mode of the VPN this shell built (null: none). Guarded by LOCK. */
    private static String established;
    /** Our copy of an exit-mode interface (null otherwise). Guarded by LOCK. */
    private static ParcelFileDescriptor held;

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        String a = intent == null ? null : intent.getAction();
        if (ACTION_STOP.equals(a)) {
            new Thread(() -> {
                String[] r = NodeService.cli2(this, "do", "sol.solnet.set", "--system", "off", "--json");
                synchronized (LOCK) { if (!VpnPolicy.EXIT.equals(established)) teardown(); }
                tell(false, r[0].equals("0") ? "" : r[1]);
                reconcile(false);
            }, "solnet-vpn-stop").start();
            return START_NOT_STICKY;
        }
        if (ACTION_START.equals(a)) {
            new Thread(() -> {
                String[] r = NodeService.cli2(this, "do", "sol.solnet.set", "--system", "on", "--json");
                if (!r[0].equals("0")) { fail("could not switch System routing on: " + r[1]); return; }
                reconcile(false);
            }, "solnet-vpn-start").start();
            return START_NOT_STICKY;
        }
        boolean byAndroid = a == null || VpnService.SERVICE_INTERFACE.equals(a); // always-on
        new Thread(() -> reconcile(byAndroid), "solnet-vpn-sync").start();
        return START_NOT_STICKY;
    }

    /** Brings the VPN in line with the node's wish. */
    private void reconcile(boolean byAndroid) {
        if (byAndroid && !NodeService.isReady()) awaitNode();
        String[] r = NodeService.cli2(this, "do", "sol.solnet.status", "--json");
        if (!r[0].equals("0")) {
            synchronized (LOCK) { if (established == null) stopSelf(); }
            if (!byAndroid) tell(false, "the node did not answer: " + r[1]);
            return;
        }
        synchronized (LOCK) {
            try {
                JSONObject st = new JSONObject(r[1]);
                JSONObject v = st.optJSONObject("vpn");
                boolean solnet = st.optBoolean("enabled");
                String want, attached;
                if (v != null) {
                    want = v.optString("want", VpnPolicy.OFF);
                    attached = v.optString("attached", "none");
                    solnet = v.optBoolean("solnet", solnet);
                } else { // a node older than the wish: System routing on means private mode
                    want = solnet && st.optBoolean("system") ? VpnPolicy.PRIVATE : VpnPolicy.OFF;
                    attached = "system".equals(st.optString("routing")) ? VpnPolicy.PRIVATE : "none";
                }
                switch (VpnPolicy.step(want, attached, established, held != null, solnet)) {
                    case STOP:
                        teardown();
                        tell(false, "");
                        stopSelf();
                        break;
                    case HAND_AGAIN:
                        handAgain(want, st, v);
                        break;
                    case ESTABLISH:
                        establish(want, st, v);
                        break;
                    default:
                        if (established == null) stopSelf();
                }
            } catch (JSONException | RuntimeException e) {
                fail("could not read the node's answer: " + e.getMessage());
            }
        }
    }

    private VpnPolicy.Spec plan(String want, JSONObject st, JSONObject v) {
        List<String> upstream = new ArrayList<>();
        for (InetAddress ia : NetDns.resolvers(this)) upstream.add(ia.getHostAddress());
        return VpnPolicy.plan(want, st.optString("address", null), st.optString("prefix", null),
                st.optString("dns", null), v == null ? null : v.optString("local4", null), upstream);
    }

    /** Builds the VPN for want and hands it over. Called with LOCK held. */
    private void establish(String want, JSONObject st, JSONObject v) {
        if (VpnService.prepare(this) != null) {
            fail("Android needs your permission for Sol's VPN: switch System routing on in Sol");
            return;
        }
        VpnPolicy.Spec spec = plan(want, st, v);
        if (spec == null) { fail("turn Solnet on first"); return; }
        Builder b = new Builder().setSession(VpnPolicy.EXIT.equals(want) ? "Sol: Internet via Anchor" : "Solnet").setMtu(1280);
        for (String[] ad : spec.addresses) b.addAddress(ad[0], Integer.parseInt(ad[1]));
        for (String[] rt : spec.routes) b.addRoute(rt[0], Integer.parseInt(rt[1]));
        for (String d : spec.dns) b.addDnsServer(d);
        try {
            b.addDisallowedApplication(getPackageName()); // Sol's own traffic never rides it
        } catch (android.content.pm.PackageManager.NameNotFoundException e) {
            fail("could not keep Sol outside the VPN");
            return;
        }
        if (spec.bypassIPv4) b.allowFamily(android.system.OsConstants.AF_INET);
        if (android.os.Build.VERSION.SDK_INT >= 29) b.setMetered(false); // follow the underlying network
        ParcelFileDescriptor pfd = b.establish(); // replaces any earlier interface at once
        if (pfd == null) { fail("Android did not allow the VPN (switch System routing on again to be asked)"); return; }
        ParcelFileDescriptor old = held;
        held = null;
        established = want;
        String err;
        try {
            err = handOff(pfd.getFileDescriptor(), spec.hello);
        } catch (IOException | JSONException e) {
            err = "could not hand the VPN to the node: " + e.getMessage();
        }
        if (spec.retain) {
            held = pfd; // exit: the block holds even if the node refused or dies
        } else {
            closeQuietly(pfd); // the node holds its own copy
            if (err != null) established = null;
        }
        closeQuietly(old);
        if (err != null) {
            Log.w(TAG, err);
            tell(spec.retain, err);
            return;
        }
        tell(true, "");
    }

    /** Hands the kept exit-mode interface to a node that does not hold it (it restarted). */
    private void handAgain(String want, JSONObject st, JSONObject v) {
        VpnPolicy.Spec spec = plan(want, st, v);
        if (spec == null || held == null) return;
        try {
            String err = handOff(held.getFileDescriptor(), spec.hello);
            if (err != null) Log.w(TAG, "handing the exit interface again: " + err);
        } catch (IOException | JSONException e) {
            Log.w(TAG, "handing the exit interface again: " + e.getMessage());
        }
    }

    /** Drops what this shell holds. Called with LOCK held. */
    private static void teardown() {
        closeQuietly(held);
        held = null;
        established = null;
    }

    private static void closeQuietly(ParcelFileDescriptor p) {
        if (p != null) try { p.close(); } catch (IOException ignored) { }
    }

    /** Waits (bounded) for the node to serve after Android started this service by itself. */
    private void awaitNode() {
        Intent node = new Intent(this, NodeService.class);
        try {
            startForegroundService(node);
        } catch (RuntimeException e) {
            Log.w(TAG, "always-on: could not start the node: " + e.getMessage());
            return;
        }
        for (int i = 0; i < 120 && !NodeService.isReady(); i++) {
            try { Thread.sleep(500); } catch (InterruptedException e) { return; }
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

    @Override
    public void onRevoke() {
        // Another VPN took over, or the user disconnected Sol's VPN in Android's settings: Android
        // already routes normally, so the node must stop claiming System routing or an exit.
        new Thread(() -> {
            boolean exit;
            synchronized (LOCK) { exit = VpnPolicy.EXIT.equals(established); teardown(); }
            if (exit) NodeService.cli2(this, "do", "sol.solnet.exit", "--operation", "off", "--json");
            NodeService.cli2(this, "do", "sol.solnet.set", "--system", "off", "--json");
            tell(false, exit ? "Android turned Sol's VPN off: Internet via Anchor is off and apps use your network directly"
                    : "Android turned the Solnet VPN off (another VPN, or its settings)");
            stopSelf();
        }, "solnet-vpn-revoke").start();
    }

    private void fail(String why) {
        Log.w(TAG, why);
        tell(false, why);
        synchronized (LOCK) { if (established == null) stopSelf(); }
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

    /** Whether the exit capture is wanted (the node's marker file, solnet_vpn.go). */
    static boolean exitWanted(Context c) { return new File(NodeService.dataDir(c), "solnet-vpn-exit").exists(); }

    /** At node start: reconcile if a VPN is wanted (or kept) and Android still allows it. */
    static void nodeReady(Context c) {
        boolean keep;
        synchronized (LOCK) { keep = established != null; }
        if ((keep || wanted(c) || exitWanted(c)) && VpnService.prepare(c) == null) sync(c);
    }

    /** The node's solnet_vpn event: reconcile when there is something to build or drop. */
    static void wishChanged(Context c) {
        boolean keep;
        synchronized (LOCK) { keep = established != null || held != null; }
        // An Off event with no interface to release needs no permission check.
        if (keep || ((wanted(c) || exitWanted(c)) && VpnService.prepare(c) == null)) sync(c);
    }

    /** Asks this service to reconcile with the node's wish. */
    static void sync(Context c) {
        try {
            c.startService(new Intent(c, SolnetVpn.class).setAction(ACTION_SYNC));
        } catch (RuntimeException e) {
            Log.w(TAG, "could not reconcile the VPN: " + e.getMessage());
        }
    }
}
