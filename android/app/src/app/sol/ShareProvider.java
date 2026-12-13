package app.sol;

import android.content.ContentProvider;
import android.content.ContentValues;
import android.content.Context;
import android.database.Cursor;
import android.database.MatrixCursor;
import android.net.Uri;
import android.os.ParcelFileDescriptor;
import android.provider.OpenableColumns;

import java.io.File;
import java.io.FileNotFoundException;
import java.io.IOException;

/**
 * Serves the one file "Share to another app…" just fetched, as content://app.sol.share/&lt;id&gt;/&lt;name&gt;,
 * read-only. Invariants: it only serves regular files two levels under cacheDir/share/ (a path
 * that resolves elsewhere is not found); it is not exported, so another app reaches the file only
 * through the FLAG_GRANT_READ_URI_PERMISSION on the one chooser intent; at most one shared copy
 * exists (a new share replaces the old), and a copy no newer share replaced goes after
 * {@link SharePolicy#KEEP_MS}. Kept apart from OpenProvider (the viewer's cache) so neither can
 * serve the other's files.
 */
public class ShareProvider extends ContentProvider {
    /** The provider's authority (matches the manifest). */
    static final String AUTHORITY = "app.sol.share";

    /** The directory every served file lives in. */
    static File dir(Context c) { return new File(c.getCacheDir(), "share"); }

    /**
     * Deletes every shared copy except keep's (null: all); keep's goes too once it is older than
     * the keep time. A directory with no file in it (a fetch that failed) always goes.
     */
    static void prune(Context c, File keep) {
        File[] ids = dir(c).listFiles();
        if (ids == null) return;
        long cutoff = System.currentTimeMillis() - SharePolicy.KEEP_MS;
        for (File d : ids) {
            boolean kept = keep != null && d.equals(keep.getParentFile()) && d.lastModified() >= cutoff;
            if (kept) continue;
            File[] fs = d.listFiles();
            if (fs != null) for (File f : fs) f.delete();
            d.delete();
        }
    }

    /** The content:// URI that serves f (a file two levels under {@link #dir}). */
    static Uri uri(File f) {
        return new Uri.Builder().scheme("content").authority(AUTHORITY)
                .appendPath(f.getParentFile().getName()).appendPath(f.getName()).build();
    }

    private File resolve(Uri u) throws FileNotFoundException {
        java.util.List<String> p = u.getPathSegments();
        if (p.size() != 2) throw new FileNotFoundException();
        try {
            File base = dir(getContext()).getCanonicalFile();
            File f = new File(new File(base, p.get(0)), p.get(1)).getCanonicalFile();
            File parent = f.getParentFile();
            if (parent == null || !base.equals(parent.getParentFile()) || !f.isFile()) throw new FileNotFoundException();
            return f;
        } catch (IOException e) {
            throw new FileNotFoundException();
        }
    }

    @Override public boolean onCreate() {
        // A new process: drop what is stale, keep the newest copy (its receiver may still be
        // reading it).
        prune(getContext(), newest(getContext()));
        return true;
    }

    private static File newest(Context c) {
        File best = null;
        File[] ids = dir(c).listFiles();
        if (ids != null) for (File d : ids) {
            File[] fs = d.listFiles();
            if (fs != null && fs.length == 1 && (best == null || d.lastModified() > best.getParentFile().lastModified())) best = fs[0];
        }
        return best;
    }

    @Override
    public ParcelFileDescriptor openFile(Uri u, String mode) throws FileNotFoundException {
        if (!"r".equals(mode)) throw new SecurityException("read-only");
        return ParcelFileDescriptor.open(resolve(u), ParcelFileDescriptor.MODE_READ_ONLY);
    }

    @Override
    public Cursor query(Uri u, String[] projection, String sel, String[] args, String sort) {
        File f;
        try { f = resolve(u); } catch (FileNotFoundException e) { return null; }
        String[] cols = projection != null ? projection : new String[]{OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE};
        MatrixCursor c = new MatrixCursor(cols, 1);
        Object[] row = new Object[cols.length];
        for (int i = 0; i < cols.length; i++) {
            if (OpenableColumns.DISPLAY_NAME.equals(cols[i])) row[i] = f.getName();
            else if (OpenableColumns.SIZE.equals(cols[i])) row[i] = f.length();
        }
        c.addRow(row);
        return c;
    }

    @Override
    public String getType(Uri u) {
        String n = u.getLastPathSegment();
        int dot = n == null ? -1 : n.lastIndexOf('.');
        String t = dot < 0 ? null : android.webkit.MimeTypeMap.getSingleton().getMimeTypeFromExtension(n.substring(dot + 1).toLowerCase(java.util.Locale.ROOT));
        return t != null ? t : "application/octet-stream";
    }

    @Override public Uri insert(Uri u, ContentValues v) { throw new UnsupportedOperationException("read-only"); }
    @Override public int delete(Uri u, String s, String[] a) { throw new UnsupportedOperationException("read-only"); }
    @Override public int update(Uri u, ContentValues v, String s, String[] a) { throw new UnsupportedOperationException("read-only"); }
}
