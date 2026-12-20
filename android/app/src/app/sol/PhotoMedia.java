package app.sol;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.ContentUris;
import android.content.Context;
import android.content.pm.PackageManager;
import android.database.Cursor;
import android.net.Uri;
import android.os.Build;
import android.provider.MediaStore;
import java.util.*;

import static android.Manifest.permission.*;

/** The WebView never receives local media IDs, file paths, or an enumeration of albums. */
final class PhotoMedia {
    private static final int API = Build.VERSION.SDK_INT;
    private static final Uri STORE = MediaStore.Files.getContentUri("external");
    private static final String[] COLUMNS = {
        "_id", "_display_name", "mime_type", "_size", "date_modified",
        API >= 29 ? "relative_path" : "_data", API >= 29 ? "volume_name" : "bucket_id", "datetaken"
    };

    static String[] permissions() {
        List<String> result = new ArrayList<>();
        if (API < 33) result.add(READ_EXTERNAL_STORAGE);
        else {
            result.add(READ_MEDIA_IMAGES);
            result.add(READ_MEDIA_VIDEO);
        }
        if (API >= 34) result.add(READ_MEDIA_VISUAL_USER_SELECTED);
        // The original may contain EXIF. No coordinates are extracted.
        if (API >= 29) result.add(ACCESS_MEDIA_LOCATION);
        return result.toArray(new String[0]);
    }

    private static boolean granted(Context c, String permission) {
        return c.checkSelfPermission(permission) == PackageManager.PERMISSION_GRANTED;
    }

    static int access(Context c) {
        if (API < 33) return granted(c,READ_EXTERNAL_STORAGE) ? 3 : 0;
        return (granted(c,READ_MEDIA_IMAGES) ? 1 : 0) | (granted(c,READ_MEDIA_VIDEO) ? 2 : 0)
            | (API >= 34 && granted(c,READ_MEDIA_VISUAL_USER_SELECTED) ? 4 : 0);
    }

    static boolean originals(Context c) {
        return API < 29 || granted(c,ACCESS_MEDIA_LOCATION);
    }

    static String accessText(Context c) {
        return PhotoPolicy.accessText(access(c), originals(c));
    }

    // Use a volume plus exact directory on Q+. A same-named album on another volume
    // must never become part of the chosen one. Older providers supply an absolute path.
    static String album(Cursor row) {
        String path = row.getString(5);
        if (path == null) return "";
        if (API >= 29) return row.getString(6) + ":" + path;
        return path.substring(0, path.lastIndexOf('/') + 1);
    }

    static Cursor query(Context c) {
        String where = "media_type IN (1,3)";
        if (API >= 29) where += " AND is_pending=0";
        if (API >= 30) where += " AND is_trashed=0";
        return c.getContentResolver().query(STORE,COLUMNS,where,null,"datetaken DESC, _id");
    }

    static Uri uri(Cursor row) {
        if (API >= 29) {
            String volume = row.getString(6);
            return ContentUris.withAppendedId(row.getString(2).startsWith("image/") ?
                MediaStore.Images.Media.getContentUri(volume) : MediaStore.Video.Media.getContentUri(volume),row.getLong(0));
        }
        Uri base = row.getString(2).startsWith("image/") ?
            MediaStore.Images.Media.EXTERNAL_CONTENT_URI : MediaStore.Video.Media.EXTERNAL_CONTENT_URI;
        return ContentUris.withAppendedId(base,row.getLong(0));
    }

    static Uri original(Uri uri) {
        return API >= 29 ? MediaStore.setRequireOriginal(uri) : uri;
    }

    // MediaStore can leave DATE_TAKEN empty for imported JPEGs. Read only
    // the original capture fields. Never substitute a modification timestamp.
    static String capture(Context c, Cursor row, Uri doc) throws java.io.IOException {
        String known = PhotoPolicy.captured(row.getLong(7));
        if (!known.isEmpty() || !row.getString(2).equals("image/jpeg")) return known;
        try (java.io.InputStream in = c.getContentResolver().openInputStream(original(doc))) {
            if (in==null) throw new java.io.IOException();
            android.media.ExifInterface exif = new android.media.ExifInterface(in);
            return PhotoPolicy.exif(exif.getAttribute("DateTimeOriginal"),exif.getAttribute("OffsetTimeOriginal"));
        } catch (java.io.IOException invalidExif) { return ""; }
    }

    static boolean unchanged(Context c, Uri uri, String selected, long size, long modified) {
        try (Cursor fresh = c.getContentResolver().query(uri,COLUMNS,null,null,null)) {
            return fresh != null && fresh.moveToFirst() && selected.equals(album(fresh))
                && fresh.getLong(3) == size && fresh.getLong(4) == modified;
        }
    }

    static void choose(Activity a, boolean wifi, java.util.function.BooleanSupplier valid) {
        if (access(a)==0) {
            PhotoJob.prefs(a).edit().putString("message","Media access denied. Check Android permissions.").apply();
            return;
        }
        new Thread(() -> {
            Map<String,Integer> counts = new TreeMap<>();
            String camera = API >= 29 ? "external_primary:DCIM/Camera/" :
                android.os.Environment.getExternalStorageDirectory() + "/DCIM/Camera/";
            Set<String> prior = PhotoJob.sources(a);
            counts.put(camera,0);
            for (String key : prior) if (!PhotoPolicy.ALL.equals(key)) counts.put(key,0);
            try (Cursor rows=query(a)) {
                if (rows == null) throw new IllegalStateException();
                while (rows.moveToNext()) {
                    String key = album(rows);
                    if (key.isEmpty() || (PhotoPolicy.noise(key) && !prior.contains(key))
                            || !PhotoPolicy.accepts(rows.getString(1),rows.getString(2))) continue;
                    counts.merge(key,1,Integer::sum);
                }
            } catch (RuntimeException ex) {
                PhotoJob.prefs(a).edit().putString("message","Could not read albums. Check media access.").apply();
                return;
            }
            List<String> keys = new ArrayList<>(counts.keySet());
            keys.sort(Comparator.comparingInt((String k) -> k.equals(camera) ? 0 :
                PhotoPolicy.label(k).equalsIgnoreCase("Screenshots") ? 1 : 2)
                .thenComparing(PhotoPolicy::label,String.CASE_INSENSITIVE_ORDER));
            String[] labels = new String[keys.size()];
            boolean[] checked = new boolean[keys.size()];
            Set<String> chosen = new HashSet<>(prior);
            if (chosen.remove(PhotoPolicy.ALL)) chosen.addAll(keys);
            if (prior.isEmpty()) chosen.add(camera);
            Map<String,Integer> occurrences = new HashMap<>();
            for (String key : keys) occurrences.merge(PhotoPolicy.label(key),1,Integer::sum);
            for (int i=0; i<labels.length; i++) {
                String key=keys.get(i), label=PhotoPolicy.label(key);
                if (occurrences.get(label)>1) {
                    java.io.File parent=new java.io.File(key.substring(key.indexOf(':')+1)).getParentFile();
                    label += " ("+(parent==null ? "Root" : parent.getName()) +
                        (API>=29 && !key.startsWith("external_primary:") ? ", external storage" : "") + ")";
                }
                labels[i]=label+" · "+counts.get(key);
                checked[i]=chosen.contains(key);
            }
            a.runOnUiThread(() -> {
                if (!valid.getAsBoolean()) return;
                AlertDialog.Builder picker = new AlertDialog.Builder(a)
                    .setTitle(prior.contains(PhotoPolicy.ALL) ? "Switch to selected albums" : "Choose backup albums")
                    .setMultiChoiceItems(labels,checked,(dialog,i,on) -> {
                        if (on) chosen.add(keys.get(i)); else chosen.remove(keys.get(i));
                    })
                    .setPositiveButton("Save",(d,i) -> {
                        if (!valid.getAsBoolean()) return;
                        if (chosen.isEmpty()) PhotoJob.off(a);
                        else PhotoJob.select(a,chosen,wifi);
                    }).setNegativeButton("Cancel",null);
                if ((access(a)&3)==3 && originals(a)) {
                    picker.setNeutralButton("All media…",(d,i) -> {
                        if (!valid.getAsBoolean()) return;
                        new AlertDialog.Builder(a).setTitle("Back up all photos and videos?")
                            .setMessage("Include existing and future supported photos and videos in every accessible album, including downloads and screenshots. Hidden and cache folders are excluded. Originals may include location data. Removing an album later leaves saved files in Sol.")
                            .setPositiveButton("Back up all",(dialog,which) -> {
                                if (valid.getAsBoolean() && (access(a)&3)==3 && originals(a))
                                    PhotoJob.select(a,Collections.singleton(PhotoPolicy.ALL),wifi);
                            }).setNegativeButton("Cancel",null).show();
                    });
                }
                picker.show();
            });
        },"photo-albums").start();
    }
}
