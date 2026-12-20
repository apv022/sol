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

    static final String ALL = "*";

    static boolean noise(String key) {
        String p = "/" + key.substring(key.indexOf(':')+1).toLowerCase(Locale.ROOT);
        for (String part : p.split("/")) {
            if (part.startsWith(".") || part.equals("cache") || part.equals("caches")
                || part.equals("tmp") || part.equals("thumbnails") || part.endsWith("_cache")
                || part.endsWith("-cache") || part.equals("appcache")) return true;
        }
        return p.contains("/android/data/") || p.contains("/android/obb/");
    }

    static String label(String key) {
        String last = new java.io.File(key.substring(key.indexOf(':')+1)).getName();
        String clean = last.replaceAll("[\\p{Cntrl}\\\\]", " ").trim();
        return clean.isEmpty() ? "Other photos" : clean;
    }

    static boolean selected(java.util.Set<String> keys, String actual) {
        return !actual.isEmpty() && (keys.contains(actual) || (keys.contains(ALL) && !noise(actual)));
    }

    static String exif(String date, String offset) {
        if (date==null) return "";
        try {
            java.time.LocalDateTime dt = java.time.LocalDateTime.parse(date.trim(),
                DateTimeFormatter.ofPattern("uuuu:MM:dd HH:mm:ss",Locale.ROOT)
                    .withResolverStyle(java.time.format.ResolverStyle.STRICT));
            if (offset!=null && !offset.trim().isEmpty())
                return captured(dt.toInstant(ZoneOffset.of(offset.trim())).toEpochMilli());
            // Camera wall time with no zone. Do not silently attach UTC.
            return dt.format(DateTimeFormatter.ofPattern("uuuu-MM-dd'T'HH:mm:ss.SSS",Locale.ROOT));
        } catch (java.time.DateTimeException badDate) { return ""; }
    }

    static String captured(long millis) {
        if (millis <= 0 || millis > 253402300799999L) return "";
        return DateTimeFormatter.ofPattern("uuuu-MM-dd'T'HH:mm:ss.SSS'Z'", Locale.ROOT)
            .withZone(ZoneOffset.UTC).format(Instant.ofEpochMilli(millis));
    }

    static String path(String capture, String name, String hash, int collision) {
        String date = capture.isEmpty() ? "Undated" : capture.replace(':','-');
        String suffix = collision == 0 ? "" : "-" + collision;
        return "Photos/" + date + "--" + hash.substring(7) + suffix
            + name.substring(name.lastIndexOf('.')).toLowerCase(Locale.ROOT);
    }
}
