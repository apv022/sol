package app.sol;

import java.nio.file.Files;
import java.nio.file.Path;

public final class ShortcutIconTest {
    public static void main(String[] args) throws Exception {
        byte[] png = new byte[33];
        byte[] header = java.util.Base64.getDecoder().decode("iVBORw0KGgoAAAANSUhEUgAAAMAAAADA");
        System.arraycopy(header, 0, png, 0, header.length);
        if (!ShortcutIcon.validPNG(png)) throw new AssertionError("192px");
        png[16] = 1;
        if (ShortcutIcon.validPNG(png) || ShortcutIcon.validPNG(new byte[300000])) throw new AssertionError("oversize");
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
