package app.sol;

import java.util.Locale;
import java.time.Instant;
import java.time.ZoneOffset;
import java.time.format.DateTimeFormatter;

final class PhotoPolicy {
    static String accessText(int access, boolean original) {
        if (access == 0) return "No media access";
        String mode;
        if ((access & 3) == 3) mode = "All photos and videos";
        else if (access == 4) mode = "Limited · selected items only. New shots need selection.";
        else if ((access & 1) != 0) mode = access == 5 ? "All photos · selected videos only" : "Photos only";
        else mode = access == 6 ? "All videos · selected photos only" : "Videos only";
        return original ? mode : mode + " · Original metadata access needed";
    }

    // Bucket display names are not unique. Always compare the full, volume-scoped key.
    static boolean inAlbum(String selected, String actual, String name, String mime) {
        return selected != null && !selected.isEmpty() && selected.equals(actual) && accepts(name,mime);
    }

    static boolean accepts(String name, String mime) {
        if (name == null || mime == null || name.startsWith(".")) return false;
        String lower = name.toLowerCase(Locale.ROOT);
        return (mime.startsWith("image/") && lower.matches(".+\\.(jpeg|jpg|png|gif|heic|webp|avif)"))
            || (mime.startsWith("video/") && lower.matches(".+\\.(mp4|m4v|webm|mov)"));
    }

    static boolean allowed(boolean enabled, boolean grant, boolean wifiOnly, boolean wifi) {
        return enabled && grant && (!wifiOnly || wifi);
    }

    static String path(String device, long modified, String name, String hash) {
        String date = modified > 0 ? DateTimeFormatter.ofPattern("uuuu/MM/dd", Locale.ROOT)
            .withZone(ZoneOffset.UTC).format(Instant.ofEpochMilli(modified)) : "Undated";
        int dot = name.lastIndexOf('.');
        String stem = name.substring(0, Math.min(dot, 90)).replaceAll("[^A-Za-z0-9_-]", "_");
        return "Photos/" + device + "/" + date + "/" + stem + "-" + hash.substring(7, 31)
            + name.substring(dot).toLowerCase(Locale.ROOT);
    }
}
