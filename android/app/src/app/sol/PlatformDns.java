package app.sol;

import android.net.ConnectivityManager;
import android.net.DnsResolver;
import android.net.LocalServerSocket;
import android.net.LocalSocket;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.os.CancellationSignal;
import android.os.Process;
import android.util.Log;

import java.io.DataInputStream;
import java.io.DataOutputStream;
import java.io.IOException;
import java.util.UUID;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.Semaphore;
import java.util.concurrent.TimeUnit;

/**
 * API 29+. The excluded shell asks Android's own resolver on the current
 * non-VPN default. Only private-mode public questions arrive from the node.
 * One DNS-over-stream exchange per same-UID socket. No IP listener, cache of
 * network handles, or fallback to plaintext on Private DNS failure.
 */
final class PlatformDns implements AutoCloseable {
    final String name = "sol-dns-" + UUID.randomUUID();
    private final LocalServerSocket server;
    private final ConnectivityManager cm;
    private final Semaphore slots = new Semaphore(24);
    private volatile boolean closed;

    PlatformDns(ConnectivityManager manager) throws IOException {
        cm = manager;
        server = new LocalServerSocket(name);
        new Thread(this::serve, "sol-dns-accept").start();
    }

    private void serve() {
        try {
            while (!closed) {
                LocalSocket peer = server.accept();
                if (!slots.tryAcquire()) {
                    peer.close();
                    continue;
                }
                new Thread(() -> {
                    try (LocalSocket socket = peer) {
                        if (socket.getPeerCredentials().getUid() == Process.myUid()) query(socket);
                    } catch (Exception ignored) {
                        // EOF signals SERVFAIL to the node, including on network loss.
                    } finally { slots.release(); }
                }, "sol-dns-query").start();
            }
        } catch (IOException e) {
            if (!closed) Log.w("sol-dns", "Platform DNS unavailable");
        }
    }

    private Network current() {
        Network n = cm.getActiveNetwork();
        NetworkCapabilities caps = n == null ? null : cm.getNetworkCapabilities(n);
        if (caps == null || !caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN)
                || !caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
                || caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN)) return null;
        return n;
    }

    private void query(LocalSocket socket) throws Exception {
        socket.setSoTimeout(4000);
        DataInputStream in = new DataInputStream(socket.getInputStream());
        byte[] request = new byte[in.readUnsignedShort()];
        in.readFully(request);
        Network network = current();
        if (network == null || closed) return;
        CompletableFuture<byte[]> result = new CompletableFuture<>();
        CancellationSignal cancel = new CancellationSignal();
        try {
            DnsResolver.getInstance().rawQuery(network, request, DnsResolver.FLAG_EMPTY,
                    Runnable::run, cancel, new DnsResolver.Callback<byte[]>() {
                        @Override public void onAnswer(byte[] data, int code) { result.complete(data); }
                        @Override public void onError(DnsResolver.DnsException error) {
                            result.completeExceptionally(error);
                        }
                    });
            byte[] answer = result.get(4, TimeUnit.SECONDS);
            if (closed || !network.equals(current()) || answer.length > 65535) return;
            DataOutputStream out = new DataOutputStream(socket.getOutputStream());
            out.writeShort(answer.length);
            out.write(answer);
        } finally { cancel.cancel(); }
    }

    @Override public void close() {
        closed = true;
        try { server.close(); } catch (IOException ignored) { }
    }
}
