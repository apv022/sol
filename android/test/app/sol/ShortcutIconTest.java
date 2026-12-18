package app.sol;

import java.nio.file.Files;
import java.nio.file.Path;

public final class ShortcutIconTest {
    public static void main(String[] args) throws Exception {
        Path p = Files.createTempFile("icon", ".png");
        try {
            Files.write(p, new byte[]{1, 2});
            String before = ShortcutIcon.fingerprint(p.toFile());
            Files.write(p, new byte[]{2, 1});
            String after = ShortcutIcon.fingerprint(p.toFile());
            if (before.equals(after) || !after.equals(ShortcutIcon.fingerprint(p.toFile())))
                throw new AssertionError("equal-size icon replacement");
        } finally {
            Files.delete(p);
        }
        if (!"fallback".equals(ShortcutIcon.fingerprint(p.toFile()))) throw new AssertionError();
    }
}
