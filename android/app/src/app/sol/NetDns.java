package app.sol;

import android.content.Context;
import android.net.ConnectivityManager;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.util.Log;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.net.InetAddress;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;

/**
 * The phone's network resolvers, for the node and for Solnet. The node has no way to ask Android
 * for a name (it is built without cgo, and Android has no /etc/resolv.conf), so before each start
 * and on every change of the default network's link properties the shell writes the resolvers
 * to DnsPolicy.FILE, which the node reads on each lookup (internal/sysdns). Sol is excluded from
 * its own VPN, so a VPN network is never the source.
 */
final class NetDns {
    private NetDns() { }

    private static final String TAG = "sol-dns";
    private static final Object LOCK = new Object();

    /** The resolvers of the phone's own network: the active one first, else any internet uplink. */
    static InetAddress[] resolvers(Context c) {
        ConnectivityManager cm = c.getSystemService(ConnectivityManager.class);
        if (cm == null) return new InetAddress[0];
        // Prefer the default network over a dormant uplink.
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

    /** The servers file's path, which the node finds through DnsPolicy.ENV. */
    static File file(Context c) { return new File(NodeService.dataDir(c), DnsPolicy.FILE); }

    /** Writes the current resolvers atomically; logs only the count, never the addresses. */
    static void write(Context c) {
        List<String> hosts = new ArrayList<>();
        for (InetAddress ia : resolvers(c)) hosts.add(ia.getHostAddress());
        byte[] body = DnsPolicy.contents(hosts).getBytes(StandardCharsets.UTF_8);
        synchronized (LOCK) {
            File f = file(c), tmp = new File(f.getPath() + ".tmp");
            try {
                File dir = f.getParentFile();
                if (dir != null) dir.mkdirs();
                try (FileOutputStream out = new FileOutputStream(tmp)) {
                    out.write(body);
                    out.getFD().sync();
                }
                if (!tmp.renameTo(f)) throw new IOException("rename failed");
            } catch (IOException e) {
                Log.w(TAG, "cannot write the DNS servers file: " + e.getMessage());
                tmp.delete();
            }
        }
    }
}
