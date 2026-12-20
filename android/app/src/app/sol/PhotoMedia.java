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
import java.util.ArrayList;
import java.util.List;
import java.util.TreeSet;

import static android.Manifest.permission.*;

/** The WebView never receives local media IDs, file paths, or an enumeration of albums. */
final class PhotoMedia {
    private static final int API = Build.VERSION.SDK_INT;
    private static final Uri STORE = MediaStore.Files.getContentUri("external");
    private static final String[] COLUMNS = {
        "_id", "_display_name", "mime_type", "_size", "date_modified",
        API >= 29 ? "relative_path" : "_data", API >= 29 ? "volume_name" : "bucket_id"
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

    static Cursor query(Context c, String album) {
        String where = "media_type IN (1,3)";
        if (API >= 29) where += " AND is_pending=0";
        if (API >= 30) where += " AND is_trashed=0";
        String[] args = null;
        if (album != null && API >= 29) {
            where += " AND volume_name=? AND relative_path=?";
            args = album.split(":",2);
        }
        return c.getContentResolver().query(STORE,COLUMNS,where,args,"date_modified DESC");
    }

    static Uri uri(Cursor row) {
        Uri base = row.getString(2).startsWith("image/") ?
            MediaStore.Images.Media.EXTERNAL_CONTENT_URI : MediaStore.Video.Media.EXTERNAL_CONTENT_URI;
        return ContentUris.withAppendedId(base,row.getLong(0));
    }

    static Uri original(Uri uri) {
        return API >= 29 ? MediaStore.setRequireOriginal(uri) : uri;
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
            TreeSet<String> albums = new TreeSet<>();
            String camera = API >= 29 ? "external_primary:DCIM/Camera/" :
                android.os.Environment.getExternalStorageDirectory() + "/DCIM/Camera/";
            try (Cursor rows=query(a,null)) {
                if (rows == null) throw new IllegalStateException();
                while (rows.moveToNext()) {
                    String key = album(rows);
                    if (!key.isEmpty() && !key.equals(camera)) albums.add(key);
                }
            } catch (RuntimeException ex) {
                PhotoJob.prefs(a).edit().putString("message","Could not read albums. Check media access.").apply();
                return;
            }
            List<String> keys = new ArrayList<>(albums);
            keys.add(0,camera);
            String[] labels=keys.toArray(new String[0]);
            labels[0]="Camera · DCIM/Camera";
            a.runOnUiThread(() -> {
                if (!valid.getAsBoolean()) return;
                new AlertDialog.Builder(a).setTitle("Back up one album · " + accessText(a))
                    .setItems(labels,(dialog,i) -> { if (valid.getAsBoolean()) PhotoJob.select(a,keys.get(i),wifi); })
                    .setNegativeButton("Cancel",null).show();
            });
        },"photo-albums").start();
    }
}
