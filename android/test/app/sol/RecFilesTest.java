package app.sol;

import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.RandomAccessFile;
import java.util.List;
import java.util.Properties;

/**
 * NotesRecorder's file rules on a plain JDK: repairing a cut-off Ogg Opus or ADTS take, the
 * durations read from it, the take record, the bitrate targets and why a take stopped. The
 * takes are synthetic (pages and frames built here with the right framing and checksums), so the
 * long cases (20 and 60 minutes at both bitrates) run in a moment.
 */
public final class RecFilesTest {
    private static void check(boolean ok, String what) { if (!ok) throw new AssertionError(what); }

    // ---- synthetic Ogg Opus ----

    private static void le(ByteArrayOutputStream b, long v, int n) { for (int i = 0; i < n; i++) b.write((int) (v >>> (8 * i)) & 0xff); }

    /** One Ogg page holding packets (each under 255*255 bytes), with its checksum. */
    static byte[] page(int flags, long granule, int seq, byte[]... packets) {
        ByteArrayOutputStream lacing = new ByteArrayOutputStream(), body = new ByteArrayOutputStream();
        for (byte[] p : packets) {
            int n = p.length;
            while (n >= 255) { lacing.write(255); n -= 255; }
            lacing.write(n);
            body.write(p, 0, p.length);
        }
        ByteArrayOutputStream b = new ByteArrayOutputStream();
        b.write('O'); b.write('g'); b.write('g'); b.write('S'); b.write(0); b.write(flags);
        le(b, granule, 8); le(b, 0x50a1, 4); le(b, seq, 4); le(b, 0, 4);
        b.write(lacing.size());
        b.write(lacing.toByteArray(), 0, lacing.size());
        b.write(body.toByteArray(), 0, body.size());
        byte[] out = b.toByteArray();
        int crc = RecFiles.oggCrc(out, out.length);
        out[22] = (byte) crc; out[23] = (byte) (crc >>> 8); out[24] = (byte) (crc >>> 16); out[25] = (byte) (crc >>> 24);
        return out;
    }

    static byte[] opusHead(int preSkip) {
        ByteArrayOutputStream b = new ByteArrayOutputStream();
        b.write("OpusHead".getBytes(), 0, 8);
        b.write(1); b.write(1); le(b, preSkip, 2); le(b, 48000, 4); le(b, 0, 2); b.write(0);
        return b.toByteArray();
    }

    /**
     * Writes an Ogg Opus take of seconds at bps the way Android's writer does: the two header
     * pages, then pages of 20 ms packets (about one page a second). Returns the page starts.
     */
    static long[] writeOgg(File f, int seconds, int bps) throws IOException {
        int preSkip = 312, perPage = 50, packet = bps / 8 / 50; // bytes in one 20 ms packet
        long[] starts = new long[seconds + 3];
        try (FileOutputStream out = new FileOutputStream(f)) {
            long at = 0; int seq = 0;
            byte[] p = page(2, 0, seq++, opusHead(preSkip)); starts[0] = at; out.write(p); at += p.length;
            p = page(0, 0, seq++, "OpusTags\0\0\0\0\0\0\0\0".getBytes()); starts[1] = at; out.write(p); at += p.length;
            byte[][] pk = new byte[perPage][];
            for (int i = 0; i < perPage; i++) { pk[i] = new byte[packet]; for (int j = 0; j < packet; j++) pk[i][j] = (byte) (i * 31 + j); }
            for (int s = 0; s < seconds; s++) {
                long granule = preSkip + (long) (s + 1) * 48000;
                p = page(0, granule, seq++, pk);
                starts[2 + s] = at;
                out.write(p);
                at += p.length;
            }
            starts[seconds + 2] = at;
        }
        return starts;
    }

    // ---- synthetic ADTS ----

    static byte[] adts(int rateIndex, int payload) {
        int size = 7 + payload;
        byte[] h = new byte[size];
        h[0] = (byte) 0xff; h[1] = (byte) 0xf1; // MPEG-4, no CRC
        h[2] = (byte) ((1 << 6) | (rateIndex << 2)); // AAC LC
        h[3] = (byte) ((1 << 6) | ((size >> 11) & 0x3)); // mono
        h[4] = (byte) ((size >> 3) & 0xff);
        h[5] = (byte) (((size & 0x7) << 5) | 0x1f);
        h[6] = (byte) 0xfc; // one raw block
        return h;
    }

    static void writeAdts(File f, int seconds, int bps) throws IOException {
        int frames = (int) Math.ceil(seconds * 44100 / 1024.0), payload = bps / 8 * 1024 / 44100;
        byte[] fr = adts(4, payload); // 44.1 kHz
        try (FileOutputStream out = new FileOutputStream(f)) { for (int i = 0; i < frames; i++) out.write(fr); }
    }

    private static RecFiles.Scan repair(File f, boolean ogg) throws IOException {
        try (RandomAccessFile r = new RandomAccessFile(f, "rw")) { return RecFiles.repair(r, ogg); }
    }

    public static void main(String[] args) throws IOException {
        File dir = java.nio.file.Files.createTempDirectory("recfiles").toFile();
        try { run(dir); } finally {
            File[] l = dir.listFiles();
            if (l != null) for (File x : l) x.delete();
            dir.delete();
        }
        System.out.println("RecFilesTest ok");
    }

    private static void run(File dir) throws IOException {
        // bitrate targets: exactly two
        check(RecFiles.bitrate(128_000) == 128_000 && RecFiles.bitrate(256_000) == 256_000, "two targets");
        check(RecFiles.bitrate(0) == 128_000 && RecFiles.bitrate(320_000) == 128_000 && RecFiles.bitrate(-1) == 128_000, "others → default");
        check(RecFiles.format(29).ogg && ".ogg".equals(RecFiles.format(34).ext) && !RecFiles.format(28).ogg && ".aac".equals(RecFiles.format(26).ext), "formats");

        // ids
        check(RecFiles.validId("0123456789abcdef0123456789abcdef"), "id");
        for (String bad : new String[]{null, "", "0123456789ABCDEF0123456789abcdef", "../../etc/passwd", "0123456789abcdef0123456789abcde", "0123456789abcdef0123456789abcdef0"})
            check(!RecFiles.validId(bad), "bad id " + bad);

        // A whole Ogg take scans clean with the right duration.
        File f = new File(dir, "a.ogg");
        long[] starts = writeOgg(f, 30, 128_000);
        RecFiles.Scan s = repair(f, true);
        check(!s.cut && s.good == f.length() && s.durationMs == 30_000 && s.units == 32, "clean ogg: " + s.durationMs + " " + s.units);

        // Cut mid-page (the process died while the encoder wrote): back to the last whole page.
        try (RandomAccessFile r = new RandomAccessFile(f, "rw")) { r.setLength(starts[20] + 100); }
        s = repair(f, true);
        check(s.cut && s.good == starts[20] && f.length() == starts[20] && s.durationMs == 18_000, "cut ogg: " + s.durationMs);
        // and repairing again changes nothing
        s = repair(f, true);
        check(!s.cut && s.durationMs == 18_000, "repair is idempotent");

        // A zero-filled tail (the file grew but the data never reached the disk) is cut too.
        writeOgg(f, 10, 128_000);
        long whole = f.length();
        try (RandomAccessFile r = new RandomAccessFile(f, "rw")) { r.setLength(whole + 4096); }
        s = repair(f, true);
        check(s.cut && s.good == whole && s.durationMs == 10_000, "zero tail");

        // A corrupted page stops the scan there (its checksum fails); the pages before it stay.
        starts = writeOgg(f, 10, 128_000);
        try (RandomAccessFile r = new RandomAccessFile(f, "rw")) { r.seek(starts[7] + 40); r.write(0x55 ^ r.read()); }
        s = repair(f, true);
        check(s.good == starts[7] && s.durationMs == 5_000, "bad crc: " + s.durationMs);

        // Only the headers (stopped at once): no audio, nothing cut.
        starts = writeOgg(f, 0, 128_000);
        s = repair(f, true);
        check(!s.cut && s.durationMs == 0 && s.units == 2, "headers only");
        // An empty file and garbage are both "nothing".
        new FileOutputStream(f).close();
        s = repair(f, true);
        check(s.good == 0 && !s.cut && s.durationMs == 0, "empty");
        try (FileOutputStream o = new FileOutputStream(f)) { o.write("not an ogg file".getBytes()); }
        s = repair(f, true);
        check(s.good == 0 && f.length() == 0, "garbage is cut to nothing");

        // ADTS (Android 8 and 9).
        File a = new File(dir, "a.aac");
        writeAdts(a, 12, 128_000);
        long frames = (long) Math.ceil(12 * 44100 / 1024.0);
        s = repair(a, false);
        check(!s.cut && s.units == frames && Math.abs(s.durationMs - 12_000) <= 25, "clean adts: " + s.durationMs);
        try (RandomAccessFile r = new RandomAccessFile(a, "rw")) { r.setLength(r.length() - 3); }
        s = repair(a, false);
        check(s.cut && s.units == frames - 1, "cut adts");

        // Long takes: 20 and 60 minutes at both targets. Sizes follow the bitrate, the scan finds
        // every second, and a cut near the end loses less than a second.
        for (int min : new int[]{20, 60}) for (int bps : new int[]{128_000, 256_000}) {
            File l = new File(dir, "long.ogg");
            long t0 = System.nanoTime();
            starts = writeOgg(l, min * 60, bps);
            long size = l.length();
            s = repair(l, true);
            check(s.durationMs == min * 60_000L, "long duration " + min + " " + bps);
            double kbps = size * 8.0 / (min * 60) / 1000;
            check(Math.abs(kbps - bps / 1000.0) < bps / 1000.0 * 0.02, "long size " + kbps);
            try (RandomAccessFile r = new RandomAccessFile(l, "rw")) { r.setLength(size - 1000); }
            s = repair(l, true);
            check(s.durationMs == (min * 60 - 1) * 1000L, "long cut");
            System.out.printf("RecFilesTest: %d min at %d kbps: %.1f MB (%.1f kbps), scanned and cut in %d ms%n",
                    min, bps / 1000, size / 1e6, kbps, (System.nanoTime() - t0) / 1_000_000);
            l.delete();
        }

        // The take record round-trips, and its JSON escapes what Notes put in ctx.
        RecFiles.Take t = new RecFiles.Take();
        t.id = "0123456789abcdef0123456789abcdef"; t.phase = "finished"; t.ext = ".ogg"; t.mime = "audio/ogg";
        t.ctx = "{\"path\":\"voice-notes\",\"standalone\":true,\"t\":\"é\u2028</script>\"}";
        t.bitrate = 256_000; t.started = 1_700_000_000_000L; t.durationMs = 3_600_000; t.bytes = 115_000_000;
        t.bootCount = 42; t.interrupted = true; t.reason = "reboot";
        t.gaps = RecFiles.addGap(RecFiles.addGap("", 1000, 4000), 9000, 9500);
        Properties p = t.toProperties();
        RecFiles.Take back = RecFiles.Take.of(p);
        check(back.valid() && back.ctx.equals(t.ctx) && back.bitrate == 256_000 && back.bootCount == 42 && back.interrupted
                && back.durationMs == 3_600_000 && back.gaps.equals("1000-4000,9000-9500"), "record round trip");
        String json = back.json(0, false, 0);
        check(json.contains("\"duration\":3600000") && json.contains("\"elapsed\":3600000") && json.contains("\"gaps\":[[1000,4000],[9000,9500]]"), "json: " + json);
        check(!json.contains("\u2028") && !json.contains("é") && json.contains("\\u00e9") && json.contains("\\u2028") && json.contains("\\\"path\\\""), "json escapes: " + json);
        for (char c : json.toCharArray()) check(c >= 0x20 && c <= 0x7e, "ascii json");
        RecFiles.Take blank = RecFiles.Take.of(new Properties());
        check(!blank.valid(), "an empty record names no take");
        RecFiles.Take odd = RecFiles.Take.of(p); odd.ext = ".exe";
        check(!odd.valid(), "only .ogg and .aac");

        List<long[]> g = RecFiles.gapList("5-1,x-2,10-20,,3");
        check(g.size() == 1 && g.get(0)[0] == 10 && g.get(0)[1] == 20, "malformed gaps skipped");
        check(RecFiles.addGap("1-2", 5, 5).equals("1-2"), "empty gap ignored");

        // Why a take stopped.
        check(RecFiles.reason(3, 4, RecFiles.EXIT_USER_REQUESTED).equals("reboot"), "boot count wins");
        check(RecFiles.reason(3, 3, RecFiles.EXIT_USER_REQUESTED).equals("force-stop"), "force-stop");
        check(RecFiles.reason(3, 3, RecFiles.EXIT_USER_STOPPED).equals("force-stop"), "user stopped");
        check(RecFiles.reason(3, 3, RecFiles.EXIT_PERMISSION_CHANGE).equals("permission"), "permission");
        check(RecFiles.reason(3, 3, RecFiles.EXIT_LOW_MEMORY).equals("low-memory"), "memory");
        check(RecFiles.reason(3, 3, RecFiles.EXIT_CRASH).equals("crash"), "crash");
        check(RecFiles.reason(-1, 5, -1).equals("unknown") && RecFiles.reason(3, -1, -1).equals("unknown"), "unknown");
        for (String r : new String[]{"reboot", "force-stop", "permission", "low-memory", "crash", "killed", "error", "unknown"})
            check(!RecFiles.reasonText(r).isEmpty(), "text for " + r);

        // Levels.
        check(RecFiles.levelByte(0) == 0 && RecFiles.levelByte(32767) == 255 && RecFiles.levelByte(99999) == 255, "level bytes");
        byte[] tr = new byte[36000]; // an hour at 10 a second
        for (int i = 0; i < tr.length; i++) tr[i] = (byte) (i % 600 == 0 ? 200 : 20);
        double[] bars = RecFiles.bars(tr, tr.length, 480);
        check(bars.length == 480 && Math.abs(bars[0] - 1) < 1e-9 && bars[1] > 0 && bars[1] < 1, "bars");
        check(RecFiles.bars(tr, 0, 10)[0] == 0 && RecFiles.bars(new byte[5], 5, 3)[2] == 0, "silent bars");
    }
}
