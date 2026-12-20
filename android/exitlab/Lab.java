package app.sol;

import android.app.Activity;
import android.content.Intent;
import android.net.ConnectivityManager;
import android.net.DnsResolver;
import android.net.LinkProperties;
import android.net.LocalSocket;
import android.net.LocalSocketAddress;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.VpnService;
import android.os.Build;
import android.os.Bundle;
import android.os.CancellationSignal;
import android.os.ParcelFileDescriptor;
import android.util.Log;

import java.io.DataInputStream;
import java.io.DataOutputStream;
import java.io.FileInputStream;
import java.net.DatagramPacket;
import java.net.DatagramSocket;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.net.Socket;

/** Standalone AVD-only capture test. No production manifest entry, peer or Internet access. */
public final class Lab extends Activity {
    private static final String TAG = "SolCapture";
    private static boolean emulator() {
        return Build.HARDWARE.equals("ranchu") && Build.MODEL.equals("Android SDK built for x86_64");
    }

    @Override protected void onCreate(Bundle state) {
        super.onCreate(state);
        if (!emulator()) { finish(); return; }
        Intent consent = VpnService.prepare(this);
        if (consent != null) startActivityForResult(consent, 1);
        else startTest();
    }

    @Override protected void onActivityResult(int request, int result, Intent data) {
        if (request == 1 && result == RESULT_OK) startTest();
        else { Log.i(TAG, "denied"); finish(); }
    }

    private void startTest() {
        startService(new Intent(this, Capture.class));
    }

    /** The only allowed UID is this test APK. No production app can be captured. */
    public static final class Capture extends VpnService {
        private boolean running;
        @Override public synchronized int onStartCommand(Intent i, int flags, int id) {
            if (!running && emulator() && prepare(this) == null) {
                running = true;
                new Thread(this::check).start();
            }
            return START_NOT_STICKY;
        }

        // Only the disposable lab may omit DNS. Send numeric packets only
        // during the control, never a private hostname to an outside server.
        private void privateRoute(boolean useDns) throws Exception {
            VpnPolicy.Spec spec = VpnPolicy.plan("private", "fd90::2", "fd90::/48",
                    "fd90::53", null, null);
            if (!useDns) spec.dns.clear();
            Builder builder = new Builder().setSession("Sol private").addAllowedApplication(getPackageName());
            VpnRoutes.apply(builder, spec);
            try (ParcelFileDescriptor guard = builder.establish()) {
                if (guard == null) throw new SecurityException();
                ConnectivityManager cm = getSystemService(ConnectivityManager.class);
                InetAddress resolver = InetAddress.getByName("fd90::53");
                boolean matched = false;
                for (int i = 0; i < 100 && !matched; i++) {
                    Thread.sleep(100);
                    Network n = cm.getActiveNetwork();
                    NetworkCapabilities caps = cm.getNetworkCapabilities(n);
                    LinkProperties lp = cm.getLinkProperties(n);
                    matched = caps != null && caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN)
                            && lp != null && lp.getDnsServers().contains(resolver) == useDns;
                }
                if (!matched) throw new IllegalStateException("resolver selection");
                awaitSource("fd90::53", InetAddress.getByName("fd90::2"));
                try (DatagramSocket socket = new DatagramSocket();
                     FileInputStream tun = new ParcelFileDescriptor.AutoCloseInputStream(guard.dup())) {
                    socket.send(new DatagramPacket(new byte[12], 12, resolver, 8088));
                    byte[] packet = new byte[2048];
                    for (int i = 0; i < 300; i++) {
                        int n = tun.read(packet);
                        if (n >= 48 && packet[6] == 17 && packet[42] == 31 && (packet[43]&255) == 152) {
                            if (useDns) checkSystemQuery(guard);
                            Log.i(TAG, useDns ? "private Sol DNS" : "private platform DNS");
                            return;
                        }
                        Thread.sleep(10);
                    }
                    throw new IllegalStateException("private capture");
                }
            }
        }

        // Test the same-UID bridge before capture. The lab UID is inside
        // this VPN, whereas production excludes the shell UID.
        private void platform() throws Exception {
            try (PlatformDns dns = new PlatformDns(getSystemService(ConnectivityManager.class))) {
                for (int type : new int[]{1, 28}) {
                    try (LocalSocket socket = new LocalSocket()) {
                        socket.connect(new LocalSocketAddress(dns.name));
                        socket.setSoTimeout(6000);
                        DataOutputStream out = new DataOutputStream(socket.getOutputStream());
                        byte[] query = {12, 34, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0,
                                3, 'l','a','b', 4,'t','e','s','t', 0, 0,(byte)type, 0,1};
                        out.writeShort(query.length);
                        out.write(query);
                        DataInputStream in = new DataInputStream(socket.getInputStream());
                        byte[] answer = new byte[in.readUnsignedShort()];
                        in.readFully(answer);
                        if (answer.length <= query.length || answer[0] != 12 || answer[1] != 34
                                || answer[7] != 1 || answer[answer.length-1] != 7)
                            throw new IllegalStateException("platform answer");
                        Log.i(TAG, "platform answer " + type);
                    }
                }
            }
        }

        private static final String TEST4 = "198.18.0.53";
        private static final String TEST6 = "2001:db8:53::53";

        // Android may publish LinkProperties before netd installs the UID routes.
        // UDP connect selects a source without transmitting a test packet.
        private static InetAddress source(String address) throws Exception {
            try (DatagramSocket socket = new DatagramSocket()) {
                socket.connect(new InetSocketAddress(address, 8088));
                return socket.getLocalAddress();
            }
        }

        private static void awaitSource(String address, InetAddress expected) throws Exception {
            for (int i = 0; i < 150; i++) {
                try {
                    if (expected.equals(source(address))) return;
                } catch (java.net.SocketException unavailable) {
                    // The old interface may already be gone.
                }
                Thread.sleep(100);
            }
            throw new IllegalStateException("route for " + address);
        }

        private void check() {
            try {
                platform();
                InetAddress before4 = source(TEST4), before6 = source(TEST6);
                ConnectivityManager cm = getSystemService(ConnectivityManager.class);
                Network before = cm.getActiveNetwork();
                LinkProperties link = cm.getLinkProperties(before);
                if (link == null || link.getDnsServers().isEmpty()) throw new IllegalStateException("no DNS");
                privateRoute(false);
                privateRoute(true);
                Builder builder = new Builder().setSession("Sol isolated capture")
                        .addAllowedApplication(getPackageName());
                VpnRoutes.apply(builder, VpnPolicy.plan("exit", "fd90::2", "fd90::/48",
                        "fd90::53", "10.90.0.2", null));
                try (ParcelFileDescriptor guard = builder.establish()) {
                    if (guard == null) throw new SecurityException();
                    awaitSource(TEST4, InetAddress.getByName("10.90.0.2"));
                    awaitSource(TEST6, InetAddress.getByName("fd90::2"));
                    // Simulate loss of the daemon's fd. The service retains
                    // a second reference so the kernel still captures traffic.
                    try (ParcelFileDescriptor worker = guard.dup()) { probe(worker); }
                    Log.i(TAG, "captured");
                    try (ParcelFileDescriptor worker = guard.dup()) { probe(worker); }
                    checkSystemQuery(guard);
                    Log.i(TAG, "worker loss captured");
                }
                awaitSource(TEST4, before4);
                awaitSource(TEST6, before6);
                LinkProperties after = cm.getLinkProperties(cm.getActiveNetwork());
                if (!before.equals(cm.getActiveNetwork()) || after == null
                        || !link.getDnsServers().equals(after.getDnsServers()))
                    throw new IllegalStateException("network restoration");
                platform();
                Log.i(TAG, "closed");
            } catch (Exception e) {
                Log.e(TAG, "failed", e);
            } finally { stopSelf(); }
        }

        // Ask through Android's default resolver with no network override.
        // Observe the actual question on the TUN, then cancel before teardown.
        private static void checkSystemQuery(ParcelFileDescriptor guard) throws Exception {
            CancellationSignal cancel = new CancellationSignal();
            try (FileInputStream tun = new ParcelFileDescriptor.AutoCloseInputStream(guard.dup())) {
                DnsResolver.getInstance().rawQuery(null, "probe.sol", 1, 28,
                        DnsResolver.FLAG_NO_CACHE_LOOKUP | DnsResolver.FLAG_NO_CACHE_STORE,
                        Runnable::run, cancel, new DnsResolver.Callback<byte[]>() {
                            @Override public void onAnswer(byte[] data, int code) { }
                            @Override public void onError(DnsResolver.DnsException error) { }
                        });
                byte[] packet = new byte[2048];
                byte[] dst = InetAddress.getByName("fd90::53").getAddress();
                byte[] q = {5,'p','r','o','b','e',3,'s','o','l',0,0,28,0,1};
                for (int i = 0; i < 500; i++) {
                    int n;
                    try {
                        n = tun.read(packet);
                    } catch (java.io.IOException e) {
                        if (!(e.getCause() instanceof android.system.ErrnoException)
                                || ((android.system.ErrnoException)e.getCause()).errno != android.system.OsConstants.EAGAIN)
                            throw e;
                        n = 0;
                    }
                    if (n >= 60 + q.length && packet[6] == 17 && packet[42] == 0 && packet[43] == 53
                            && java.util.Arrays.equals(dst, java.util.Arrays.copyOfRange(packet, 24, 40))
                            && java.util.Arrays.equals(q, java.util.Arrays.copyOfRange(packet, 60, 60 + q.length))) {
                        Log.i(TAG, "system query captured");
                        return;
                    }
                    Thread.sleep(10);
                }
                throw new IllegalStateException("system query missing");
            } finally { cancel.cancel(); }
        }

        private static void probe(ParcelFileDescriptor fd) throws Exception {
            try (FileInputStream tun = new ParcelFileDescriptor.AutoCloseInputStream(fd)) {
                for (String address : new String[]{TEST4, TEST6}) {
                    InetAddress dst = InetAddress.getByName(address);
                    for (int port : new int[]{53, 8088}) {
                        try (DatagramSocket socket = new DatagramSocket()) {
                            socket.send(new DatagramPacket(new byte[12], 12, dst, port));
                        }
                        try (Socket socket = new Socket()) {
                            socket.connect(new InetSocketAddress(dst, port), 300);
                            throw new SecurityException();
                        } catch (java.net.SocketTimeoutException expected) { }
                    }
                }
                int seen = 0;
                byte[] packet = new byte[2048];
                for (int i = 0; i < 300 && seen != 255; i++) {
                    int n = tun.read(packet);
                    if (n <= 0) { Thread.sleep(10); continue; }
                    int version = (packet[0] >>> 4) & 15;
                    int offset = version == 4 ? 20 : 40;
                    if (n < offset + 4) continue;
                    int protocol = packet[version == 4 ? 9 : 6] & 255;
                    int port = (packet[offset + 2] & 255) * 256 + (packet[offset + 3] & 255);
                    if ((protocol == 6 || protocol == 17) && (port == 53 || port == 8088))
                        seen |= 1 << ((version == 4 ? 0 : 4) + (protocol == 6 ? 2 : 0) + (port == 53 ? 1 : 0));
                }
                if (seen != 255) throw new IllegalStateException();
            }
        }
    }
}
