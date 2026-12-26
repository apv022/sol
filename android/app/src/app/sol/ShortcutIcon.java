package app.sol;

import java.io.File;
import java.io.FileInputStream;
import java.io.IOException;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.Arrays;

/** Launcher icons can change without changing file size or the app name. */
final class ShortcutIcon {
    private ShortcutIcon() {}

    // Android receives only one bounded, rasterized square from Home.
    static boolean validPNG(byte[] b) {
        if (b == null || b.length < 33 || b.length > 256 * 1024) return false;
        byte[] header = {(byte)137,80,78,71,13,10,26,10,0,0,0,13,73,72,68,82,
                0,0,0,(byte)192,0,0,0,(byte)192};
        for (int i = 0; i < header.length; i++) if (b[i] != header[i]) return false;
        return true;
    }

    static String fingerprint(File file) {
        try (FileInputStream in = new FileInputStream(file)) {
            MessageDigest digest = MessageDigest.getInstance("SHA-256");
            byte[] buf = new byte[8192];
            for (int n; (n = in.read(buf)) != -1; ) digest.update(buf, 0, n);
            return Arrays.toString(digest.digest());
        } catch (IOException e) {
            return "fallback";
        } catch (NoSuchAlgorithmException e) {
            throw new AssertionError(e);
        }
    }
}
