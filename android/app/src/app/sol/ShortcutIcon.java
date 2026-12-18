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
