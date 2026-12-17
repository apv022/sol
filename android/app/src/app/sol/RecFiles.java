package app.sol;

import java.io.IOException;
import java.io.RandomAccessFile;
import java.util.ArrayList;
import java.util.List;
import java.util.Properties;

/**
 * Plain-Java helpers for Notes' native recorder (NotesRecorder): the take's files and the rules
 * around them, with no Android types so android/test runs them on a JDK.
 *
 * A take is written as it is recorded, either Ogg Opus (Android 10+) or AAC in ADTS frames
 * (Android 8 and 9); both are a run of self-contained pages or frames, so a take that was cut
 * off (the process killed, the phone rebooted) is repaired by cutting the file at the end of its
 * last complete, intact page or frame. Nothing is ever re-encoded or reordered.
 */
final class RecFiles {
    private RecFiles() {}

    /** The only two targets Notes offers: 128 kbps (the default) and 256 kbps (the maximum). */
    static final int BITRATE_DEFAULT = 128_000, BITRATE_MAX = 256_000;

    /** A bitrate Notes may ask for, or the default for anything else. */
    static int bitrate(int asked) {
        return asked == BITRATE_MAX ? BITRATE_MAX : BITRATE_DEFAULT;
    }

    /** A take id: 32 lower-case hex digits (random, so a URL holding it is not guessable). */
    static boolean validId(String id) {
        if (id == null || id.length() != 32) return false;
        for (int i = 0; i < 32; i++) {
            char c = id.charAt(i);
            if (!((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f'))) return false;
        }
        return true;
    }

    /** The container a take is written in on this Android version. */
    static final class Format {
        final boolean ogg;
        final String ext, mime;
        Format(boolean ogg) { this.ogg = ogg; ext = ogg ? ".ogg" : ".aac"; mime = ogg ? "audio/ogg" : "audio/aac"; }
    }

    /** Ogg Opus where MediaRecorder can write it (Android 10, API 29), else AAC in ADTS frames. */
    static Format format(int sdk) { return new Format(sdk >= 29); }

    // ---- repair ----

    /** What a scan found: the length of the intact part and the audio it holds. */
    static final class Scan {
        long good;      // bytes from the start that are complete, intact pages or frames
        long durationMs; // audio in those bytes
        boolean cut;    // there were bytes after `good` (a page or frame cut off)
        int units;      // pages or frames
    }

    static Scan scan(RandomAccessFile f, boolean ogg) throws IOException {
        return ogg ? scanOgg(f) : scanAdts(f);
    }

    /** Scans and cuts the file at the end of its last intact page or frame. */
    static Scan repair(RandomAccessFile f, boolean ogg) throws IOException {
        Scan s = scan(f, ogg);
        if (s.cut) f.setLength(s.good);
        return s;
    }

    private static final int[] CRC = new int[256];
    static {
        for (int i = 0; i < 256; i++) {
            int r = i << 24;
            for (int j = 0; j < 8; j++) r = (r & 0x80000000) != 0 ? (r << 1) ^ 0x04c11db7 : r << 1;
            CRC[i] = r;
        }
    }

    /** The Ogg page checksum over b[0..n) (with the checksum field read as zero). */
    static int oggCrc(byte[] b, int n) {
        int c = 0;
        for (int i = 0; i < n; i++) {
            int v = (i >= 22 && i < 26) ? 0 : b[i] & 0xff;
            c = (c << 8) ^ CRC[((c >>> 24) & 0xff) ^ v];
        }
        return c;
    }

    private static Scan scanOgg(RandomAccessFile f) throws IOException {
        Scan s = new Scan();
        long len = f.length(), at = 0, lastGranule = -1;
        int preSkip = 0;
        byte[] head = new byte[27 + 255];
        byte[] page = new byte[65307];
        while (at + 27 <= len) {
            f.seek(at);
            f.readFully(head, 0, 27);
            if (head[0] != 'O' || head[1] != 'g' || head[2] != 'g' || head[3] != 'S' || head[4] != 0) break;
            int nseg = head[26] & 0xff;
            if (at + 27 + nseg > len) break;
            f.readFully(head, 27, nseg);
            int body = 0;
            for (int i = 0; i < nseg; i++) body += head[27 + i] & 0xff;
            int size = 27 + nseg + body;
            if (at + size > len) break;
            System.arraycopy(head, 0, page, 0, 27 + nseg);
            f.readFully(page, 27 + nseg, body);
            int want = (page[22] & 0xff) | (page[23] & 0xff) << 8 | (page[24] & 0xff) << 16 | (page[25] & 0xff) << 24;
            if (oggCrc(page, size) != want) break;
            if (s.units == 0 && body >= 19 && new String(page, 27 + nseg, 8, java.nio.charset.StandardCharsets.US_ASCII).equals("OpusHead")) {
                preSkip = (page[27 + nseg + 10] & 0xff) | (page[27 + nseg + 11] & 0xff) << 8;
            }
            long g = 0;
            for (int i = 13; i >= 6; i--) g = (g << 8) | (page[i] & 0xff);
            if (g != -1) lastGranule = g; // -1: no packet ends on this page
            s.units++;
            at += size;
        }
        s.good = at;
        s.cut = at < len;
        if (lastGranule > preSkip) s.durationMs = (lastGranule - preSkip) * 1000 / 48000;
        return s;
    }

    private static final int[] AAC_RATES = {96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350};

    private static Scan scanAdts(RandomAccessFile f) throws IOException {
        Scan s = new Scan();
        long len = f.length(), at = 0, samples = 0;
        int rate = 0;
        byte[] h = new byte[7];
        while (at + 7 <= len) {
            f.seek(at);
            f.readFully(h);
            if ((h[0] & 0xff) != 0xff || (h[1] & 0xf6) != 0xf0) break; // sync word, layer 0
            int ri = (h[2] >> 2) & 0xf;
            if (ri >= AAC_RATES.length) break;
            int size = (h[3] & 0x3) << 11 | (h[4] & 0xff) << 3 | (h[5] & 0xe0) >> 5;
            int headLen = (h[1] & 1) == 1 ? 7 : 9;
            if (size < headLen || at + size > len) break;
            if (rate == 0) rate = AAC_RATES[ri];
            else if (rate != AAC_RATES[ri]) break; // not one stream: stop at the damage
            samples += 1024L * ((h[6] & 0x3) + 1);
            s.units++;
            at += size;
        }
        s.good = at;
        s.cut = at < len;
        if (rate > 0) s.durationMs = samples * 1000 / rate;
        return s;
    }

    // ---- the take's record ----

    /**
     * What Notes needs to know about the one take on disk, kept in take.properties next to it and
     * rewritten (write to a temporary file, then rename) as it changes. phase is recording while
     * the recorder runs, finished once it has stopped or the take was recovered.
     */
    static final class Take {
        String id = "", phase = "", ext = "", mime = "", ctx = "", reason = "", error = "";
        int bitrate;
        long started;     // wall clock ms when capture started
        long heartbeat;   // wall clock ms of the last heartbeat while recording
        long elapsedMs;   // audio time recorded (while recording: at the last heartbeat)
        long bytes;
        long durationMs;  // set once finished (from the file itself)
        int bootCount = -1;
        boolean interrupted;
        String gaps = ""; // "start-end,start-end" in ms from the start: where the microphone was silenced (a call)

        Properties toProperties() {
            Properties p = new Properties();
            p.setProperty("id", id); p.setProperty("phase", phase); p.setProperty("ext", ext); p.setProperty("mime", mime);
            p.setProperty("ctx", ctx); p.setProperty("reason", reason); p.setProperty("error", error);
            p.setProperty("bitrate", Integer.toString(bitrate)); p.setProperty("started", Long.toString(started));
            p.setProperty("heartbeat", Long.toString(heartbeat)); p.setProperty("elapsed", Long.toString(elapsedMs));
            p.setProperty("bytes", Long.toString(bytes)); p.setProperty("duration", Long.toString(durationMs));
            p.setProperty("boot", Integer.toString(bootCount)); p.setProperty("interrupted", Boolean.toString(interrupted));
            p.setProperty("gaps", gaps);
            return p;
        }

        static Take of(Properties p) {
            Take t = new Take();
            t.id = p.getProperty("id", ""); t.phase = p.getProperty("phase", ""); t.ext = p.getProperty("ext", "");
            t.mime = p.getProperty("mime", ""); t.ctx = p.getProperty("ctx", ""); t.reason = p.getProperty("reason", "");
            t.error = p.getProperty("error", "");
            t.bitrate = (int) num(p, "bitrate"); t.started = num(p, "started"); t.heartbeat = num(p, "heartbeat");
            t.elapsedMs = num(p, "elapsed"); t.bytes = num(p, "bytes"); t.durationMs = num(p, "duration");
            t.bootCount = (int) num(p, "boot"); t.interrupted = Boolean.parseBoolean(p.getProperty("interrupted", "false"));
            t.gaps = p.getProperty("gaps", "");
            return t;
        }

        private static long num(Properties p, String k) {
            try { return Long.parseLong(p.getProperty(k, "0")); } catch (NumberFormatException e) { return 0; }
        }

        /** Whether this record names a usable take (an id and a known container). */
        boolean valid() { return validId(id) && (".ogg".equals(ext) || ".aac".equals(ext)); }

        /**
         * The take as JSON for the Notes page: no file paths, only what it shows and needs (the
         * page uploads a finished take with NotesRecorder.upload and plays the stored blob).
         */
        String json(long now, boolean live, double level) {
            StringBuilder b = new StringBuilder("{");
            field(b, "id", id); field(b, "phase", phase); field(b, "ext", ext); field(b, "mime", mime);
            field(b, "ctx", ctx); field(b, "reason", reason); field(b, "error", error);
            b.append("\"bitrate\":").append(bitrate).append(',');
            b.append("\"started\":").append(started).append(',');
            long el = live || "recording".equals(phase) ? elapsedMs : durationMs; // live: the caller sets elapsedMs first
            b.append("\"elapsed\":").append(el).append(',');
            b.append("\"bytes\":").append(bytes).append(',');
            b.append("\"duration\":").append(durationMs).append(',');
            b.append("\"interrupted\":").append(interrupted).append(',');
            b.append("\"live\":").append(live).append(',');
            b.append("\"level\":").append(String.format(java.util.Locale.ROOT, "%.3f", level)).append(',');
            b.append("\"gaps\":[");
            List<long[]> g = gapList(gaps);
            for (int i = 0; i < g.size(); i++) b.append(i > 0 ? "," : "").append('[').append(g.get(i)[0]).append(',').append(g.get(i)[1]).append(']');
            b.append("]}");
            return b.toString();
        }
    }

    static void field(StringBuilder b, String k, String v) {
        b.append('"').append(k).append("\":");
        str(b, v);
        b.append(',');
    }

    /** v as a JSON string (every control character and anything outside ASCII escaped). */
    static void str(StringBuilder b, String v) {
        b.append('"');
        if (v != null) for (int i = 0; i < v.length(); i++) {
            char c = v.charAt(i);
            if (c == '"' || c == '\\') b.append('\\').append(c);
            else if (c < 0x20 || c > 0x7e) b.append(String.format(java.util.Locale.ROOT, "\\u%04x", (int) c));
            else b.append(c);
        }
        b.append('"');
    }

    /** "1000-4000,9000-9500" → [[1000,4000],[9000,9500]] (malformed parts are skipped). */
    static List<long[]> gapList(String s) {
        List<long[]> out = new ArrayList<>();
        if (s == null || s.isEmpty()) return out;
        for (String part : s.split(",")) {
            int dash = part.indexOf('-');
            if (dash <= 0) continue;
            try {
                long a = Long.parseLong(part.substring(0, dash)), z = Long.parseLong(part.substring(dash + 1));
                if (a >= 0 && z >= a) out.add(new long[]{a, z});
            } catch (NumberFormatException ignored) { }
        }
        return out;
    }

    /** Appends a gap, at most 200 kept (a take silenced that often has bigger problems). */
    static String addGap(String gaps, long start, long end) {
        if (end <= start) return gaps;
        if (gapList(gaps).size() >= 200) return gaps;
        return (gaps == null || gaps.isEmpty() ? "" : gaps + ",") + start + "-" + end;
    }

    // ---- why a take was cut off ----

    /** ApplicationExitInfo reasons (Android 11), copied so this class needs no Android types. */
    static final int EXIT_UNKNOWN = 0, EXIT_SIGNALED = 2, EXIT_LOW_MEMORY = 3, EXIT_CRASH = 4, EXIT_CRASH_NATIVE = 5,
            EXIT_ANR = 6, EXIT_PERMISSION_CHANGE = 8, EXIT_USER_REQUESTED = 10, EXIT_USER_STOPPED = 11, EXIT_OTHER = 13;

    /**
     * Why a take that was recording is no longer: reboot when the boot count moved (or the device
     * says it restarted), else the process's last exit reason when Android reports one (-1: none).
     */
    static String reason(int bootAtStart, int bootNow, int exitReason) {
        if (bootAtStart >= 0 && bootNow >= 0 && bootNow != bootAtStart) return "reboot";
        switch (exitReason) {
            case EXIT_USER_REQUESTED: case EXIT_USER_STOPPED: return "force-stop";
            case EXIT_PERMISSION_CHANGE: return "permission";
            case EXIT_LOW_MEMORY: return "low-memory";
            case EXIT_CRASH: case EXIT_CRASH_NATIVE: case EXIT_ANR: return "crash";
            case EXIT_SIGNALED: case EXIT_OTHER: return "killed";
            default: return "unknown";
        }
    }

    /** What to tell the person about a take that was cut off and recovered. */
    static String reasonText(String reason) {
        switch (reason) {
            case "reboot": return "The phone restarted during the recording.";
            case "force-stop": return "Sol was force-stopped during the recording.";
            case "permission": return "Microphone access was turned off during the recording.";
            case "low-memory": return "Android closed Sol to free memory during the recording.";
            case "crash": return "Sol stopped unexpectedly during the recording.";
            case "killed": return "Android closed Sol during the recording.";
            case "error": return "The microphone stopped with an error.";
            default: return "The recording was cut off.";
        }
    }

    // ---- levels ----

    /** Reduces a level trace (one byte per 100 ms, 0..255) to n bars between 0 and 1. */
    static double[] bars(byte[] trace, int len, int n) {
        double[] out = new double[Math.max(0, n)];
        if (len <= 0 || n <= 0) return out;
        int max = 0;
        for (int i = 0; i < n; i++) {
            int a = (int) ((long) i * len / n), z = Math.max(a + 1, (int) ((long) (i + 1) * len / n)), m = 0;
            for (int j = a; j < z && j < len; j++) m = Math.max(m, trace[j] & 0xff);
            out[i] = m;
            max = Math.max(max, m);
        }
        if (max == 0) return out;
        for (int i = 0; i < n; i++) out[i] = Math.sqrt(out[i] / max);
        return out;
    }

    /** MediaRecorder.getMaxAmplitude (0..32767) to one trace byte, on a square-root scale. */
    static int levelByte(int amplitude) {
        if (amplitude <= 0) return 0;
        return Math.min(255, (int) Math.round(Math.sqrt(Math.min(32767, amplitude) / 32767.0) * 255));
    }
}
