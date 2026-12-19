package app.sol.exitlab;

import android.app.Activity;
import android.content.Intent;
import android.net.VpnService;
import android.os.Build;
import android.os.Bundle;
import android.os.ParcelFileDescriptor;
import android.util.Log;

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

        private void check() {
            try {
                Builder builder = new Builder().setSession("Sol isolated capture")
                    .setMtu(1280).addAllowedApplication(getPackageName())
                    .addAddress("10.90.0.2", 32).addAddress("fd90::2", 128)
                    .addRoute("0.0.0.0", 0).addRoute("::", 0)
                    .addDnsServer("198.18.0.53").addDnsServer("2001:db8:53::53");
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
                Log.e(TAG, "failed " + e.getClass().getSimpleName());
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
