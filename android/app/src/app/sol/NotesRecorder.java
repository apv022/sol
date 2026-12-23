package app.sol;

import android.app.ActivityManager;
import android.app.ApplicationExitInfo;
import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.content.pm.ServiceInfo;
import android.media.AudioManager;
import android.media.AudioRecordingConfiguration;
import android.media.MediaRecorder;
import android.os.Build;
import android.os.Handler;
import android.os.HandlerThread;
import android.os.IBinder;
import android.os.PowerManager;
import android.os.SystemClock;
import android.provider.Settings;
import android.util.Log;

import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.io.RandomAccessFile;
import java.net.HttpURLConnection;
import java.net.URL;
import java.security.SecureRandom;
import java.util.List;
import java.util.Properties;
import java.util.concurrent.CopyOnWriteArrayList;

/**
 * Notes' voice recorder, outside the WebView: a microphone foreground service that records one
 * take straight to a file in app storage until the person stops it (the Stop button in Notes or on
 * the notification), whatever happens to the screen or the Notes page meanwhile.
 *
 * Only the Notes page starts it, from its visible Record button (SolWeb's bridge, which checks the
 * page and the microphone permission first); nothing else does, and it is never restarted by
 * itself (START_NOT_STICKY, no boot receiver). The take is written as the encoder produces it,
 * Ogg Opus or ADTS AAC (see RecFiles), synced to disk every few seconds, with a small record next
 * to it (take.properties). If the process dies mid-take (force-stop, a crash, the phone
 * restarting, microphone access revoked), the next look at the recorder repairs the file to its
 * last complete page, says why it stopped when Android can tell, and offers what was recorded.
 *
 * There is one take at a time: a finished take waits on disk until Notes has uploaded and saved
 * it (accept) or the person discards it. Memory use does not grow with the length of a take.
 */
public final class NotesRecorder extends Service {
    private static final String TAG = "SolRec";
    static final String ACTION_START = "app.sol.REC_START", ACTION_STOP = "app.sol.REC_STOP";
    static final String EXTRA_BITRATE = "bitrate", EXTRA_CTX = "ctx";
    private static final String CHANNEL = "notes-recording";
    private static final int NOTE_LIVE = 7301, NOTE_DONE = 7302;
    private static final long TICK_MS = 100, SYNC_MS = 5000;
    /** Stop before the disk is full (and refuse to start below twice this). */
    private static final long MIN_FREE = 32L << 20;

    /** Something showing Notes that wants the recorder's state as it changes (SolWeb). */
    interface Listener {
        void changed(String json);
        /** Whether Notes is on screen there now (then a stopped take needs no notification). */
        boolean showing();
    }

    private static final Object LOCK = new Object();
    private static final CopyOnWriteArrayList<Listener> listeners = new CopyOnWriteArrayList<>();
    private static NotesRecorder live;
    private static boolean starting;
    /** Why the last start failed (a code Notes maps to words), until the next start. */
    private static String startError = "";

    static void listen(Listener l) { listeners.addIfAbsent(l); }
    static void unlisten(Listener l) { listeners.remove(l); }

    static File dir(Context c) {
        File d = new File(c.getNoBackupFilesDir(), "notes-rec");
        //noinspection ResultOfMethodCallIgnored
        d.mkdirs();
        return d;
    }
    private static File record(Context c) { return new File(dir(c), "take.properties"); }
    private static File audio(Context c, RecFiles.Take t) { return new File(dir(c), t.id + t.ext); }
    private static File trace(Context c, RecFiles.Take t) { return new File(dir(c), t.id + ".lvl"); }

    static RecFiles.Take load(Context c) {
        File f = record(c);
        if (!f.isFile()) return null;
        Properties p = new Properties();
        try (InputStream in = new FileInputStream(f)) { p.load(in); } catch (IOException e) { return null; }
        RecFiles.Take t = RecFiles.Take.of(p);
        return t.valid() ? t : null;
    }

    private static void save(Context c, RecFiles.Take t) {
        File f = record(c), tmp = new File(dir(c), "take.properties.tmp");
        try (FileOutputStream out = new FileOutputStream(tmp)) {
            t.toProperties().store(out, null);
            out.getFD().sync();
        } catch (IOException e) {
            Log.w(TAG, "cannot write the take record", e);
            return;
        }
        if (!tmp.renameTo(f)) Log.w(TAG, "cannot replace the take record");
    }

    private static void forget(Context c, RecFiles.Take t) {
        if (t != null) {
            //noinspection ResultOfMethodCallIgnored
            audio(c, t).delete();
            //noinspection ResultOfMethodCallIgnored
            trace(c, t).delete();
        }
        //noinspection ResultOfMethodCallIgnored
        record(c).delete();
        c.getSystemService(NotificationManager.class).cancel(NOTE_DONE);
    }

    // ---- what the bridge calls (any thread) ----

    /** The recorder as JSON for Notes: the take (recording or finished), or {"phase":"idle"}. */
    static String state(Context c) {
        synchronized (LOCK) {
            NotesRecorder s = live;
            if (s != null && s.take != null) {
                s.take.elapsedMs = SystemClock.elapsedRealtime() - s.startedRt;
                return s.take.json(System.currentTimeMillis(), true, s.level);
            }
            reconcile(c);
            RecFiles.Take t = load(c);
            if (t != null) return t.json(System.currentTimeMillis(), false, 0);
            StringBuilder b = new StringBuilder("{\"phase\":\"").append(starting ? "starting" : "idle").append("\",\"error\":");
            RecFiles.str(b, startError);
            return b.append('}').toString();
        }
    }

    /**
     * Starts a take (the caller has checked the page and RECORD_AUDIO). "" when the service was
     * asked to start (the outcome arrives as a state change), else why not: busy (a take is
     * recording or waiting to be saved), permission or start.
     */
    static String start(Context c, int bitrate, String ctx) {
        synchronized (LOCK) {
            if (live != null || starting) return "busy";
            reconcile(c);
            if (load(c) != null) return "busy";
            if (c.checkSelfPermission(android.Manifest.permission.RECORD_AUDIO) != PackageManager.PERMISSION_GRANTED) return "permission";
            starting = true;
            startError = "";
        }
        try {
            c.startForegroundService(new Intent(c, NotesRecorder.class).setAction(ACTION_START)
                    .putExtra(EXTRA_BITRATE, RecFiles.bitrate(bitrate)).putExtra(EXTRA_CTX, ctx == null ? "" : ctx));
        } catch (RuntimeException e) { // background start refused, or the like
            Log.w(TAG, "cannot start the recorder service", e);
            synchronized (LOCK) { starting = false; startError = "start"; }
            changed(c);
            return "start";
        }
        changed(c);
        return "";
    }

    /** The level of the take that is recording, 0..1, else 0. */
    static double level() {
        NotesRecorder s = live;
        return s != null ? s.level : 0;
    }

    /** Stops the take that is recording (it waits on disk for Notes). False when none is. */
    static boolean stop() {
        NotesRecorder s;
        synchronized (LOCK) { s = live; }
        if (s == null || s.handler == null) return false;
        s.handler.post(() -> s.finish(false, ""));
        return true;
    }

    /** Removing Sol: stops the take that is recording and deletes every file of the recorder. */
    static void wipe(Context c) {
        NotesRecorder s;
        synchronized (LOCK) { s = live; }
        if (s != null && s.handler != null) {
            s.handler.post(() -> s.finish(true, ""));
            for (int i = 0; i < 30; i++) {
                synchronized (LOCK) { if (live != s) break; }
                try { Thread.sleep(100); } catch (InterruptedException e) { break; }
            }
        }
        File[] left = dir(c).listFiles();
        if (left != null) for (File f : left) f.delete();
    }

    /** Throws away take id: stops it first if it is recording. */
    static boolean discard(Context c, String id) {
        if (!RecFiles.validId(id)) return false;
        NotesRecorder s;
        synchronized (LOCK) {
            s = live;
            if (s == null || s.take == null || !id.equals(s.take.id)) {
                RecFiles.Take t = load(c);
                if (t == null || !id.equals(t.id)) return false;
                forget(c, t);
                changed(c);
                return true;
            }
        }
        s.handler.post(() -> s.finish(true, ""));
        return true;
    }

    /** Notes has saved finished take id: its files go. */
    static boolean accept(Context c, String id) {
        synchronized (LOCK) {
            RecFiles.Take t = load(c);
            if (t == null || !id.equals(t.id) || !"finished".equals(t.phase) || (live != null && live.take != null && id.equals(live.take.id))) return false;
            forget(c, t);
        }
        changed(c);
        return true;
    }

    /** The take's level trace reduced to n bars, as a JSON array ("[]" when there is none). */
    static String bars(Context c, String id, int n) {
        RecFiles.Take t;
        synchronized (LOCK) { t = live != null && live.take != null ? live.take : load(c); }
        if (t == null || !t.id.equals(id) || n <= 0 || n > 4000) return "[]";
        File f = trace(c, t);
        byte[] b = new byte[(int) Math.min(f.length(), 4 * 3600 * 10)]; // four hours of 100 ms steps at most
        int len = 0;
        try (InputStream in = new FileInputStream(f)) {
            for (int r; len < b.length && (r = in.read(b, len, b.length - len)) > 0; ) len += r;
        } catch (IOException e) { return "[]"; }
        double[] v = RecFiles.bars(b, len, n);
        StringBuilder out = new StringBuilder("[");
        for (int i = 0; i < v.length; i++) out.append(i > 0 ? "," : "").append(String.format(java.util.Locale.ROOT, "%.3f", v[i]));
        return out.append(']').toString();
    }

    /** What an upload came to: {"id","hash","size"} or {"id","error"}. */
    interface Uploaded { void done(String json); }

    /**
     * Streams finished take id to the Notes app's blob store (PUT /_sol/v1/blobs on its origin,
     * as the Notes page itself would, with its session cookie) in 64 KB pieces, never all in
     * memory. Runs on its own thread; done gets the outcome. The take stays on disk until accept.
     */
    static boolean upload(Context c, String id, String name, String cookie, Uploaded done) {
        RecFiles.Take t;
        synchronized (LOCK) {
            t = load(c);
            if (t == null || !t.id.equals(id) || !"finished".equals(t.phase) || (live != null && live.take != null && id.equals(live.take.id))) return false;
        }
        File f = audio(c, t);
        String mime = t.mime;
        new Thread(() -> done.done(put(f, mime, id, name, cookie)), "notes-rec-upload").start();
        return true;
    }

    private static String put(File f, String mime, String id, String name, String cookie) {
        StringBuilder err = new StringBuilder("{\"id\":\"").append(id).append("\",\"error\":");
        HttpURLConnection c = null;
        try {
            long len = f.length();
            if (len <= 0) { RecFiles.str(err, "Nothing was recorded."); return err.append('}').toString(); }
            String host = "notes." + SolWeb.ORIGIN_SUFFIX + ":" + NodeService.PORT;
            c = (HttpURLConnection) new URL("http://127.0.0.1:" + NodeService.PORT + "/_sol/v1/blobs").openConnection();
            c.setRequestMethod("PUT");
            c.setRequestProperty("Host", host);
            c.setRequestProperty("Origin", "http://" + host);
            c.setRequestProperty("Accept", "application/json");
            c.setRequestProperty("Content-Type", mime);
            if (name != null && !name.isEmpty()) c.setRequestProperty("Sol-Name", java.net.URLEncoder.encode(name, "UTF-8").replace("+", "%20"));
            if (cookie != null) c.setRequestProperty("Cookie", cookie);
            c.setConnectTimeout(10_000);
            c.setReadTimeout(120_000);
            c.setDoOutput(true);
            c.setFixedLengthStreamingMode(len);
            byte[] buf = new byte[64 << 10];
            try (InputStream in = new FileInputStream(f); OutputStream out = c.getOutputStream()) {
                for (int r; (r = in.read(buf)) > 0; ) out.write(buf, 0, r);
            }
            int code = c.getResponseCode();
            InputStream body = code < 400 ? c.getInputStream() : c.getErrorStream();
            String text = body == null ? "" : new String(readAll(body, 1 << 16), java.nio.charset.StandardCharsets.UTF_8);
            org.json.JSONObject o = text.isEmpty() ? new org.json.JSONObject() : new org.json.JSONObject(text);
            if (code != 200) {
                org.json.JSONObject e = o.optJSONObject("error");
                RecFiles.str(err, "Upload failed: " + (e != null ? e.optString("message", "HTTP " + code) : "HTTP " + code));
                return err.append('}').toString();
            }
            String hash = o.optString("hash", "");
            long size = o.optLong("size", -1);
            if (hash.isEmpty() || size != len) {
                RecFiles.str(err, "Upload failed: the stored file does not match the recording.");
                return err.append('}').toString();
            }
            StringBuilder ok = new StringBuilder("{\"id\":\"").append(id).append("\",\"hash\":");
            RecFiles.str(ok, hash);
            return ok.append(",\"size\":").append(size).append('}').toString();
        } catch (IOException | org.json.JSONException | RuntimeException e) {
            RecFiles.str(err, "Upload failed: " + (e.getMessage() == null ? e.getClass().getSimpleName() : e.getMessage()));
            return err.append('}').toString();
        } finally {
            if (c != null) c.disconnect();
        }
    }

    private static byte[] readAll(InputStream in, int max) throws IOException {
        java.io.ByteArrayOutputStream b = new java.io.ByteArrayOutputStream();
        byte[] buf = new byte[8192];
        for (int r; b.size() < max && (r = in.read(buf)) > 0; ) b.write(buf, 0, r);
        return b.toByteArray();
    }

    /** Tells every listener the current state. */
    private static void changed(Context c) {
        if (listeners.isEmpty()) return;
        String json = state(c);
        for (Listener l : listeners) l.changed(json);
    }

    private static boolean showing() {
        for (Listener l : listeners) if (l.showing()) return true;
        return false;
    }

    /**
     * A take whose record says it is recording, while no recorder runs in this process, was cut
     * off: repair its file, note why, and keep it for Notes. Called with LOCK held.
     */
    private static void reconcile(Context c) {
        if (live != null || starting) return;
        RecFiles.Take t = load(c);
        if (t == null || "finished".equals(t.phase)) return;
        File f = audio(c, t);
        RecFiles.Scan s = new RecFiles.Scan();
        try (RandomAccessFile raf = new RandomAccessFile(f, "rw")) {
            s = RecFiles.repair(raf, ".ogg".equals(t.ext));
        } catch (IOException e) {
            Log.w(TAG, "cannot repair the cut-off take", e);
        }
        t.phase = "finished";
        t.interrupted = true;
        t.reason = RecFiles.reason(t.bootCount, bootCount(c), exitReason(c, t.started));
        t.durationMs = s.durationMs;
        t.bytes = s.good;
        if (s.good == 0) t.error = "Nothing was recorded.";
        save(c, t);
        Log.i(TAG, "recovered a cut-off take: " + t.reason + ", " + t.durationMs + " ms, " + t.bytes + " bytes");
        doneNotice(c, t);
    }

    private static int bootCount(Context c) {
        try { return Settings.Global.getInt(c.getContentResolver(), Settings.Global.BOOT_COUNT, -1); }
        catch (RuntimeException e) { return -1; }
    }

    /** The reason the app's process last exited since since (Android 11+), or -1. */
    private static int exitReason(Context c, long since) {
        if (Build.VERSION.SDK_INT < 30) return -1;
        try {
            List<ApplicationExitInfo> l = c.getSystemService(ActivityManager.class).getHistoricalProcessExitReasons(null, 0, 8);
            for (ApplicationExitInfo e : l) {
                if (e.getTimestamp() >= since && c.getPackageName().equals(e.getProcessName())) return e.getReason();
            }
        } catch (RuntimeException ignored) { }
        return -1;
    }

    private static void channel(Context c) {
        NotificationManager nm = c.getSystemService(NotificationManager.class);
        if (nm.getNotificationChannel(CHANNEL) == null) {
            nm.createNotificationChannel(new NotificationChannel(CHANNEL, c.getString(R.string.rec_channel), NotificationManager.IMPORTANCE_LOW));
        }
    }

    private static PendingIntent openNotes(Context c) {
        return PendingIntent.getActivity(c, 7301, AppActivity.intent(c, "notes", "Notes"),
                PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
    }

    /** A take stopped while Notes was not on screen, or was cut off: say so, once. */
    private static void doneNotice(Context c, RecFiles.Take t) {
        channel(c);
        String title, text;
        String len = clock(t.durationMs);
        if (t.bytes == 0) { title = c.getString(R.string.rec_failed); text = t.interrupted ? RecFiles.reasonText(t.reason) : t.error; }
        else if (t.interrupted) { title = c.getString(R.string.rec_cut, len); text = RecFiles.reasonText(t.reason) + " " + c.getString(R.string.rec_open_to_save); }
        else { title = c.getString(R.string.rec_stopped, len); text = c.getString(R.string.rec_open_to_save); }
        Notification n = new Notification.Builder(c, CHANNEL)
                .setSmallIcon(R.drawable.ic_notification)
                .setContentTitle(title)
                .setContentText(text)
                .setStyle(new Notification.BigTextStyle().bigText(text))
                .setContentIntent(openNotes(c))
                .setAutoCancel(true)
                .build();
        try { c.getSystemService(NotificationManager.class).notify(NOTE_DONE, n); } catch (RuntimeException ignored) { }
    }

    static String clock(long ms) {
        long s = Math.max(0, ms / 1000), h = s / 3600, m = (s % 3600) / 60;
        return h > 0 ? String.format(java.util.Locale.ROOT, "%d:%02d:%02d", h, m, s % 60) : String.format(java.util.Locale.ROOT, "%d:%02d", m, s % 60);
    }

    // ---- the service ----

    private HandlerThread thread;
    private Handler handler;
    private MediaRecorder rec;
    private RandomAccessFile out;
    private FileOutputStream traceOut;
    private final byte[] traceBuf = new byte[64];
    private int traceLen;
    private RecFiles.Take take;
    private long startedRt, lastSync, silencedAt = -1;
    private volatile double level;
    private boolean finishing;
    private PowerManager.WakeLock wake;
    private Object recordingCallback; // AudioManager.AudioRecordingCallback (Android 10+)

    @Override
    public IBinder onBind(Intent i) { return null; }

    @Override
    public int onStartCommand(Intent i, int flags, int startId) {
        String a = i == null ? null : i.getAction();
        if (ACTION_STOP.equals(a)) {
            if (!stop() && live == null) stopSelf();
            return START_NOT_STICKY;
        }
        if (!ACTION_START.equals(a) || take != null) {
            if (take == null) stopSelf();
            return START_NOT_STICKY;
        }
        channel(this);
        // Foreground first: Android allows only a few seconds after startForegroundService.
        try {
            if (Build.VERSION.SDK_INT >= 30) startForeground(NOTE_LIVE, liveNotice(false), ServiceInfo.FOREGROUND_SERVICE_TYPE_MICROPHONE);
            else startForeground(NOTE_LIVE, liveNotice(false));
        } catch (RuntimeException e) { // no microphone permission, or not allowed from here
            Log.w(TAG, "cannot go foreground for recording", e);
            failStart("start");
            return START_NOT_STICKY;
        }
        String err = begin(i.getIntExtra(EXTRA_BITRATE, RecFiles.BITRATE_DEFAULT), i.getStringExtra(EXTRA_CTX));
        if (!err.isEmpty()) failStart(err);
        return START_NOT_STICKY;
    }

    private void failStart(String code) {
        synchronized (LOCK) { starting = false; startError = code; }
        stopForeground(STOP_FOREGROUND_REMOVE);
        stopSelf();
        changed(this);
    }

    /** Opens the file and starts capture; "" on success, else a start-error code. */
    private String begin(int bitrate, String ctx) {
        File d = dir(this);
        if (d.getUsableSpace() < 2 * MIN_FREE) return "storage";
        RecFiles.Format fmt = RecFiles.format(Build.VERSION.SDK_INT);
        RecFiles.Take t = new RecFiles.Take();
        byte[] r = new byte[16];
        new SecureRandom().nextBytes(r);
        StringBuilder id = new StringBuilder();
        for (byte b : r) id.append(String.format(java.util.Locale.ROOT, "%02x", b & 0xff));
        t.id = id.toString();
        t.phase = "recording";
        t.ext = fmt.ext;
        t.mime = fmt.mime;
        t.ctx = ctx == null ? "" : ctx;
        t.bitrate = RecFiles.bitrate(bitrate);
        t.bootCount = bootCount(this);
        MediaRecorder m = new MediaRecorder();
        try {
            out = new RandomAccessFile(audio(this, t), "rw");
            out.setLength(0);
            traceOut = new FileOutputStream(trace(this, t));
            m.setAudioSource(MediaRecorder.AudioSource.MIC);
            if (fmt.ogg) {
                m.setOutputFormat(MediaRecorder.OutputFormat.OGG);
                m.setAudioEncoder(MediaRecorder.AudioEncoder.OPUS);
                m.setAudioSamplingRate(48000);
            } else {
                m.setOutputFormat(MediaRecorder.OutputFormat.AAC_ADTS);
                m.setAudioEncoder(MediaRecorder.AudioEncoder.AAC);
                m.setAudioSamplingRate(44100);
            }
            m.setAudioChannels(1);
            m.setAudioEncodingBitRate(t.bitrate);
            m.setOutputFile(out.getFD());
            m.setOnErrorListener((mr, what, extra) -> {
                Log.w(TAG, "recorder error " + what + "/" + extra);
                if (handler != null) handler.post(() -> finish(false, "The microphone stopped with an error (" + what + "/" + extra + ")."));
            });
            m.prepare();
            m.start();
        } catch (IOException | RuntimeException e) {
            Log.w(TAG, "cannot start capture", e);
            m.release();
            closeFiles();
            forget(this, t);
            return "capture";
        }
        rec = m;
        startedRt = SystemClock.elapsedRealtime();
        t.started = System.currentTimeMillis();
        t.heartbeat = t.started;
        take = t;
        save(this, t);
        wake = getSystemService(PowerManager.class).newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "sol:notes-recording");
        wake.setReferenceCounted(false);
        wake.acquire(12 * 3600_000L); // a safety limit, far past any take; released on every way out
        thread = new HandlerThread("notes-rec");
        thread.start();
        handler = new Handler(thread.getLooper());
        if (Build.VERSION.SDK_INT >= 29) watchSilencing();
        synchronized (LOCK) { live = this; starting = false; }
        getSystemService(NotificationManager.class).cancel(NOTE_DONE);
        lastSync = startedRt;
        handler.postDelayed(this::tick, TICK_MS);
        Log.i(TAG, "recording " + t.ext + " at " + t.bitrate + " bps");
        changed(this);
        return "";
    }

    /** Every 100 ms: the level (for Notes' live waveform and the saved bars); every 5 s: sync. */
    private void tick() {
        if (rec == null || finishing) return;
        int amp = 0;
        try { amp = rec.getMaxAmplitude(); } catch (RuntimeException ignored) { }
        level = Math.min(1, amp / 32767.0);
        traceBuf[traceLen++] = (byte) RecFiles.levelByte(amp);
        long now = SystemClock.elapsedRealtime();
        if (traceLen == traceBuf.length || now - lastSync >= SYNC_MS) flushTrace();
        if (now - lastSync >= SYNC_MS) {
            lastSync = now;
            try { out.getFD().sync(); } catch (IOException e) { Log.w(TAG, "sync failed", e); }
            synchronized (LOCK) {
                take.heartbeat = System.currentTimeMillis();
                take.elapsedMs = now - startedRt;
                try { take.bytes = out.length(); } catch (IOException ignored) { }
                save(this, take);
            }
            if (dir(this).getUsableSpace() < MIN_FREE) { finish(false, "The phone is almost out of storage, so the recording was stopped."); return; }
            changed(this);
        }
        handler.postDelayed(this::tick, TICK_MS);
    }

    private void flushTrace() {
        if (traceOut == null || traceLen == 0) return;
        try { traceOut.write(traceBuf, 0, traceLen); } catch (IOException ignored) { }
        traceLen = 0;
    }

    /**
     * Android 10+ silences an app's capture while a call (or another privileged app) has the
     * microphone; the take keeps running, so that stretch is silent. Note where, for Notes to
     * show, and say so on the notification while it lasts.
     */
    private void watchSilencing() {
        AudioManager am = getSystemService(AudioManager.class);
        AudioManager.AudioRecordingCallback cb = new AudioManager.AudioRecordingCallback() {
            @Override
            public void onRecordingConfigChanged(List<AudioRecordingConfiguration> configs) {
                boolean silenced = false;
                for (AudioRecordingConfiguration c : configs) silenced |= c.isClientSilenced();
                silenced(silenced);
            }
        };
        try { am.registerAudioRecordingCallback(cb, handler); recordingCallback = cb; } catch (RuntimeException ignored) { }
    }

    private void silenced(boolean now) {
        if (take == null || finishing) return;
        long at = SystemClock.elapsedRealtime() - startedRt;
        if (now && silencedAt < 0) {
            silencedAt = at;
        } else if (!now && silencedAt >= 0) {
            synchronized (LOCK) { take.gaps = RecFiles.addGap(take.gaps, silencedAt, at); }
            silencedAt = -1;
        } else return;
        try { getSystemService(NotificationManager.class).notify(NOTE_LIVE, liveNotice(now)); } catch (RuntimeException ignored) { }
        changed(this);
    }

    private Notification liveNotice(boolean silenced) {
        PendingIntent stop = PendingIntent.getService(this, 7302, new Intent(this, NotesRecorder.class).setAction(ACTION_STOP),
                PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
        Notification.Builder b = new Notification.Builder(this, CHANNEL)
                .setSmallIcon(R.drawable.ic_notification)
                .setContentTitle(getString(silenced ? R.string.rec_silenced : R.string.rec_live))
                .setContentText(getString(silenced ? R.string.rec_silenced_text : R.string.rec_live_text))
                .setContentIntent(openNotes(this))
                .setOngoing(true)
                .setOnlyAlertOnce(true)
                .setCategory(Notification.CATEGORY_SERVICE)
                .setUsesChronometer(true)
                .setShowWhen(true)
                .setWhen(take != null ? take.started : System.currentTimeMillis())
                .addAction(new Notification.Action.Builder(null, getString(R.string.rec_stop), stop).build());
        if (Build.VERSION.SDK_INT >= 31) b.setForegroundServiceBehavior(Notification.FOREGROUND_SERVICE_IMMEDIATE);
        return b.build();
    }

    /**
     * Ends the take: stops the encoder (which writes its last page), syncs and closes the file,
     * and either keeps it for Notes (finished) or deletes it (discard). error, if not empty, is
     * why capture ended without Stop.
     */
    private void finish(boolean discard, String error) {
        if (finishing || take == null) return;
        finishing = true;
        if (recordingCallback != null && Build.VERSION.SDK_INT >= 29) {
            try { getSystemService(AudioManager.class).unregisterAudioRecordingCallback((AudioManager.AudioRecordingCallback) recordingCallback); } catch (RuntimeException ignored) { }
        }
        long at = SystemClock.elapsedRealtime() - startedRt;
        if (rec != null) {
            try { rec.stop(); } catch (RuntimeException e) { Log.w(TAG, "recorder stop", e); }
            rec.release();
            rec = null;
        }
        flushTrace();
        try { if (out != null) out.getFD().sync(); } catch (IOException ignored) { }
        RecFiles.Take t = take;
        synchronized (LOCK) {
            if (silencedAt >= 0) t.gaps = RecFiles.addGap(t.gaps, silencedAt, at);
            if (discard) {
                closeFiles();
                forget(this, t);
            } else {
                RecFiles.Scan s = new RecFiles.Scan();
                try { s = RecFiles.repair(out, ".ogg".equals(t.ext)); } catch (IOException e) { Log.w(TAG, "scan", e); }
                closeFiles();
                t.phase = "finished";
                t.durationMs = s.durationMs;
                t.bytes = s.good;
                t.elapsedMs = at;
                if (!error.isEmpty()) { t.error = error; t.interrupted = true; t.reason = "error"; }
                if (s.good == 0 && t.error.isEmpty()) t.error = "Nothing was recorded.";
                save(this, t);
            }
            live = null;
        }
        stopForeground(STOP_FOREGROUND_REMOVE);
        if (wake != null && wake.isHeld()) wake.release();
        if (!discard && (!error.isEmpty() || !showing())) doneNotice(this, t);
        Log.i(TAG, discard ? "take discarded" : "take finished: " + t.durationMs + " ms, " + t.bytes + " bytes");
        take = null;
        changed(this);
        if (thread != null) thread.quitSafely();
        stopSelf();
    }

    private void closeFiles() {
        try { if (out != null) out.close(); } catch (IOException ignored) { }
        out = null;
        try { if (traceOut != null) traceOut.close(); } catch (IOException ignored) { }
        traceOut = null;
    }

    @Override
    public void onDestroy() {
        // Android is stopping the service with a take still running (not our own stopSelf):
        // end it here so the file is complete, and tell the person.
        if (take != null && !finishing) finish(false, "Android stopped the recorder.");
        synchronized (LOCK) { if (live == this) live = null; starting = false; }
        super.onDestroy();
    }
}
