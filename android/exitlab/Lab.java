package app.sol;

import android.app.Activity;
import android.content.Intent;
import android.net.ConnectivityManager;
import android.net.LinkProperties;
import android.net.LocalSocket;
import android.net.LocalSocketAddress;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.VpnService;
import android.os.Build;
import android.os.Bundle;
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
                try (DatagramSocket socket = new DatagramSocket();
                     FileInputStream tun = new ParcelFileDescriptor.AutoCloseInputStream(guard.dup())) {
                    socket.send(new DatagramPacket(new byte[12], 12, resolver, 8088));
                    byte[] packet = new byte[2048];
                    for (int i = 0; i < 300; i++) {
                        int n = tun.read(packet);
                        if (n >= 48 && packet[6] == 17 && packet[42] == 31 && (packet[43]&255) == 152) {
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

        private void check() {
            try {
                try { platform(); }
                catch (Exception e) { Log.e(TAG, "platform failed", e); }
                privateRoute(false);
                privateRoute(true);
                Builder builder = new Builder().setSession("Sol isolated capture")
                        .addAllowedApplication(getPackageName());
                VpnRoutes.apply(builder, VpnPolicy.plan("exit", "fd90::2", "fd90::/48",
                        "fd90::53", "10.90.0.2", null));
                try (ParcelFileDescriptor guard = builder.establish()) {
                    if (guard == null) throw new SecurityException();
                    Thread.sleep(1500);
                    // Simulate loss of the daemon's fd. The service retains
                    // a second reference so the kernel still captures traffic.
                    try (ParcelFileDescriptor worker = guard.dup()) { probe(worker); }
                    Log.i(TAG, "captured");
                    try (ParcelFileDescriptor worker = guard.dup()) { probe(worker); }
                    Log.i(TAG, "worker loss captured");
                }
                Log.i(TAG, "closed");
            } catch (Exception e) {
                Log.e(TAG, "failed", e);
            } finally { stopSelf(); }
        }

        private static void probe(ParcelFileDescriptor fd) throws Exception {
            try (FileInputStream tun = new ParcelFileDescriptor.AutoCloseInputStream(fd)) {
                for (String address : new String[]{"198.18.0.53", "2001:db8:53::53"}) {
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
