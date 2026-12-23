package app.sol;

import android.database.Cursor;
import android.database.MatrixCursor;
import android.os.Bundle;
import android.os.CancellationSignal;
import android.os.ParcelFileDescriptor;
import android.provider.DocumentsContract;
import android.provider.DocumentsContract.Document;
import android.provider.DocumentsContract.Root;
import android.provider.DocumentsProvider;
import android.webkit.MimeTypeMap;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.File;
import java.io.FileNotFoundException;
import java.io.IOException;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.List;
import java.util.Locale;
import java.util.Set;

/**
 * The synced folder (SolDrive, the node's --files directory) as a "Sol" location in the system
 * Files app and every app's file picker, read and write. The node watches the folder, so what
 * another app writes here syncs like any other change.
 *
 * A phone keeps most folders online only (only what it opened or kept is on disk), so a folder is
 * listed from disk and from the Files app's own listing (`do files.list`), merged by
 * DriveListing: folders made on another device, empty or not, and online-only files show up
 * without mirroring the drive. Opening an online-only file keeps it on this phone first
 * (`files.keep` on that one file downloads it), then serves the local copy. Renaming or deleting
 * a folder, or anything not on disk, goes through Files' actions (files.move, files.delete) so
 * the whole tree changes, online-only parts included; files on disk are renamed and deleted on
 * disk, which the node's watcher publishes. When the node cannot be asked, only the disk is
 * listed and the system Files app says so.
 *
 * Document IDs are "drive:" plus the path relative to SolDrive ("drive:" is the folder itself).
 * Invariants: every ID resolves inside SolDrive (no "..", canonical path checked), and the
 * node's internal .sol folder is neither listed nor reachable. Only the system (holders of
 * MANAGE_DOCUMENTS) binds to it; other apps get per-document grants from the picker.
 */
public class DriveProvider extends DocumentsProvider {
    /** The provider's authority (matches the manifest). */
    static final String AUTHORITY = "app.sol.documents";
    private static final String ROOT = "sol";
    private static final String PREFIX = "drive:";
    private static final String INTERNAL = DriveListing.INTERNAL;

    private static final String[] ROOT_COLS = {Root.COLUMN_ROOT_ID, Root.COLUMN_FLAGS, Root.COLUMN_TITLE,
            Root.COLUMN_SUMMARY, Root.COLUMN_DOCUMENT_ID, Root.COLUMN_ICON, Root.COLUMN_AVAILABLE_BYTES, Root.COLUMN_MIME_TYPES};
    private static final String[] DOC_COLS = {Document.COLUMN_DOCUMENT_ID, Document.COLUMN_DISPLAY_NAME,
            Document.COLUMN_MIME_TYPE, Document.COLUMN_SIZE, Document.COLUMN_LAST_MODIFIED, Document.COLUMN_FLAGS,
            Document.COLUMN_SUMMARY};

    @Override public boolean onCreate() { return true; }

    private File drive() { return NodeService.driveDir(getContext()); }

    /** The file for a document ID, refusing anything outside SolDrive or inside .sol. */
    private File file(String id) throws FileNotFoundException {
        String rel = DriveListing.rel(id, PREFIX);
        if (rel == null) throw new FileNotFoundException(id);
        try {
            File base = drive().getCanonicalFile();
            File f = rel.isEmpty() ? base : new File(base, rel).getCanonicalFile();
            if (!f.equals(base) && !f.getPath().startsWith(base.getPath() + File.separator)) throw new FileNotFoundException(id);
            String inner = f.getPath().substring(base.getPath().length());
            if (inner.equals(File.separator + INTERNAL) || inner.startsWith(File.separator + INTERNAL + File.separator))
                throw new FileNotFoundException(id);
            return f;
        } catch (IOException e) {
            throw new FileNotFoundException(id);
        }
    }

    /** The path relative to SolDrive of a (checked) document id. */
    private String relOf(String id) throws FileNotFoundException {
        file(id); // the canonical-path checks
        return DriveListing.rel(id, PREFIX);
    }

    private static String idOf(String rel) { return PREFIX + rel; }

    private static String parentId(String id) {
        int i = id.lastIndexOf('/');
        return i < 0 ? PREFIX : id.substring(0, i);
    }

    private static String mime(String name, boolean dir) {
        if (dir) return Document.MIME_TYPE_DIR;
        int dot = name.lastIndexOf('.');
        String t = dot < 0 ? null : MimeTypeMap.getSingleton().getMimeTypeFromExtension(name.substring(dot + 1).toLowerCase(Locale.ROOT));
        return t != null ? t : "application/octet-stream";
    }

    // ---- the Files app, asked through the node's CLI (`libsol.so do files.* --json`) ----

    /** A Files action's JSON answer, or null when the node is not running or the action failed. */
    private JSONObject files(String action, JSONObject args) {
        if (!NodeService.initialised(getContext())) return null;
        String[] r = CalendarSync.doAction(getContext(), action, args);
        if (!"0".equals(r[0])) return null;
        try { return new JSONObject(r[1]); } catch (JSONException e) { return null; }
    }

    private static JSONObject args(Object... kv) {
        JSONObject o = new JSONObject();
        try { for (int i = 0; i < kv.length; i += 2) o.put((String) kv[i], kv[i + 1]); } catch (JSONException e) { throw new IllegalStateException(e); }
        return o;
    }

    private static DriveListing.Entry entry(JSONObject e) {
        return new DriveListing.Entry(e.optString("name"), "dir".equals(e.optString("type")), e.optLong("size"), e.optLong("mtime"),
                false, e.optBoolean("read_only"), e.optBoolean("virtual"));
    }

    private static DriveListing.Entry entry(File f) {
        return new DriveListing.Entry(f.getName(), f.isDirectory(), f.isDirectory() ? 0 : f.length(), f.lastModified(), true, false, false);
    }

    /** Files' listing of a folder: entries, or null when the node could not answer. */
    private List<DriveListing.Entry> remoteChildren(String rel) {
        JSONObject o = files("files.list", args("path", rel));
        if (o == null) return null;
        List<DriveListing.Entry> out = new ArrayList<>();
        JSONArray es = o.optJSONArray("entries");
        if (es != null) for (int i = 0; i < es.length(); i++) {
            JSONObject e = es.optJSONObject(i);
            if (e != null) out.add(entry(e));
        }
        return out;
    }

    /** Files' view of one path (files.stat), or null when it has none or cannot be asked. */
    private DriveListing.Entry remoteStat(String rel) {
        if (rel.isEmpty()) return null;
        JSONObject o = files("files.stat", args("path", rel));
        return o == null ? null : entry(o);
    }

    /** One path as a row: on disk if it is there (with Files' write rules), else Files' view. */
    private DriveListing.Entry describe(String rel, File f, boolean askFiles) throws FileNotFoundException {
        DriveListing.Entry remote = askFiles ? remoteStat(rel) : null;
        if (f.exists()) {
            DriveListing.Entry e = entry(f);
            if (remote == null) return e;
            return new DriveListing.Entry(e.name, e.dir, e.size, e.mtime, true, remote.readOnly, remote.virtual);
        }
        if (remote == null) throw new FileNotFoundException(rel);
        return remote;
    }

    private void row(MatrixCursor c, String rel, DriveListing.Entry e) {
        boolean root = rel.isEmpty();
        int flags = 0;
        if (e.dir) {
            if (root || DriveListing.canCreate(e)) flags |= Document.FLAG_DIR_SUPPORTS_CREATE;
        } else if (DriveListing.canWrite(e)) {
            flags |= Document.FLAG_SUPPORTS_WRITE;
        }
        if (DriveListing.canChange(e, root)) flags |= Document.FLAG_SUPPORTS_DELETE | Document.FLAG_SUPPORTS_RENAME;
        c.newRow().add(Document.COLUMN_DOCUMENT_ID, idOf(rel))
                .add(Document.COLUMN_DISPLAY_NAME, root ? "Sol" : e.name)
                .add(Document.COLUMN_MIME_TYPE, mime(e.name, e.dir))
                .add(Document.COLUMN_SIZE, e.dir ? null : e.size)
                .add(Document.COLUMN_LAST_MODIFIED, e.mtime > 0 ? e.mtime : null)
                .add(Document.COLUMN_FLAGS, flags)
                .add(Document.COLUMN_SUMMARY, DriveListing.summary(e));
    }

    @Override
    public Cursor queryRoots(String[] projection) {
        MatrixCursor c = new MatrixCursor(projection != null ? projection : ROOT_COLS);
        if (!NodeService.initialised(getContext())) return c; // no Sol yet: no location
        drive().mkdirs();
        c.newRow().add(Root.COLUMN_ROOT_ID, ROOT)
                .add(Root.COLUMN_FLAGS, Root.FLAG_SUPPORTS_CREATE | Root.FLAG_SUPPORTS_IS_CHILD | Root.FLAG_LOCAL_ONLY)
                .add(Root.COLUMN_TITLE, "Sol")
                .add(Root.COLUMN_SUMMARY, "Synced with your devices")
                .add(Root.COLUMN_DOCUMENT_ID, PREFIX)
                .add(Root.COLUMN_ICON, R.mipmap.ic_launcher)
                .add(Root.COLUMN_AVAILABLE_BYTES, drive().getUsableSpace())
                .add(Root.COLUMN_MIME_TYPES, "*/*");
        return c;
    }

    @Override
    public Cursor queryDocument(String id, String[] projection) throws FileNotFoundException {
        File f = file(id);
        String rel = relOf(id);
        MatrixCursor c = new MatrixCursor(projection != null ? projection : DOC_COLS);
        if (rel.isEmpty()) {
            row(c, rel, entry(f));
            return c;
        }
        row(c, rel, describe(rel, f, true));
        return c;
    }

    @Override
    public Cursor queryChildDocuments(String parent, String[] projection, String sort) throws FileNotFoundException {
        File dir = file(parent);
        String rel = relOf(parent);
        MatrixCursor c = new MatrixCursor(projection != null ? projection : DOC_COLS);
        List<DriveListing.Entry> disk = new ArrayList<>();
        File[] kids = dir.isDirectory() ? dir.listFiles() : null;
        if (kids != null) for (File k : kids) disk.add(entry(k));
        List<DriveListing.Entry> remote = remoteChildren(rel);
        if (remote == null && !dir.isDirectory()) throw new FileNotFoundException(parent);
        for (DriveListing.Entry e : DriveListing.merge(disk, remote, rel.isEmpty())) row(c, DriveListing.join(rel, e.name), e);
        if (remote == null) {
            Bundle extras = new Bundle();
            extras.putString(DocumentsContract.EXTRA_INFO, "Sol is not running: only files on this phone are shown.");
            c.setExtras(extras);
        }
        c.setNotificationUri(getContext().getContentResolver(), DocumentsContract.buildChildDocumentsUri(AUTHORITY, parent));
        return c;
    }

    @Override
    public ParcelFileDescriptor openDocument(String id, String mode, CancellationSignal signal) throws FileNotFoundException {
        File f = file(id);
        String rel = relOf(id);
        if (f.isDirectory() || rel.isEmpty()) throw new FileNotFoundException(id);
        if (!f.exists()) {
            // Online only: keep this one file on the phone (Files downloads it), then open it.
            DriveListing.Entry e = remoteStat(rel);
            if (e == null || e.dir) throw new FileNotFoundException(id);
            if (!mode.equals("r") && !DriveListing.canWrite(e)) throw new FileNotFoundException(id + " is read only");
            if (files("files.keep", args("path", rel, "keep", true)) == null || !f.isFile())
                throw new FileNotFoundException(id + ": could not download it (is the device that has it online?)");
        } else if (!mode.equals("r")) {
            DriveListing.Entry e = remoteStat(rel); // a contact's file shared with me to read
            if (e != null && !DriveListing.canWrite(e)) throw new FileNotFoundException(id + " is read only");
        }
        int m = ParcelFileDescriptor.parseMode(mode);
        ParcelFileDescriptor pfd = ParcelFileDescriptor.open(f, m);
        if (!mode.equals("r")) changed(parentId(id));
        return pfd;
    }

    @Override
    public String createDocument(String parent, String mimeType, String displayName) throws FileNotFoundException {
        File dir = file(parent);
        String prel = relOf(parent);
        String name = clean(displayName);
        if (prel.isEmpty() && name.equals(INTERNAL)) throw new FileNotFoundException(name);
        boolean folder = Document.MIME_TYPE_DIR.equals(mimeType);
        // Names taken on disk or online only: a new file must never take an online-only file's name.
        Set<String> taken = new HashSet<>();
        String[] onDisk = dir.list();
        if (onDisk != null) for (String n : onDisk) taken.add(n);
        List<DriveListing.Entry> remote = remoteChildren(prel);
        if (remote != null) for (DriveListing.Entry e : remote) taken.add(e.name);
        if (!dir.isDirectory()) {
            // An online-only folder: make it on disk to put the new document in (it syncs).
            DriveListing.Entry e = remoteStat(prel);
            if (e == null || !DriveListing.canCreate(e) || !dir.mkdirs()) throw new FileNotFoundException(parent);
        } else if (!prel.isEmpty()) {
            DriveListing.Entry e = remoteStat(prel);
            if (e != null && !DriveListing.canCreate(e)) throw new FileNotFoundException(parent + " is read only");
        }
        File f = new File(dir, DriveListing.unique(name, folder, taken));
        try {
            if (folder ? !f.mkdir() : !f.createNewFile()) throw new FileNotFoundException(name);
        } catch (IOException e) {
            throw new FileNotFoundException(name);
        }
        changed(parent);
        return idOf(DriveListing.join(prel, f.getName()));
    }

    @Override
    public String renameDocument(String id, String displayName) throws FileNotFoundException {
        File f = file(id);
        String rel = relOf(id);
        if (rel.isEmpty()) throw new FileNotFoundException(id);
        String name = clean(displayName);
        String prel = DriveListing.parent(rel);
        if (prel.isEmpty() && name.equals(INTERNAL)) throw new FileNotFoundException(name);
        String to = DriveListing.join(prel, name);
        if (f.isFile()) {
            // A file on disk: rename it there; the node's watcher publishes the move.
            File dest = new File(f.getParentFile(), name);
            if (dest.exists() || remoteStat(to) != null || !f.renameTo(dest)) throw new IllegalStateException("cannot rename to " + name);
        } else if (files("files.move", args("from", rel, "to", to)) == null) {
            // A folder (online-only parts included) or an online-only file goes through Files;
            // without the node, a folder on disk is renamed there.
            File dest = new File(f.getParentFile(), name);
            if (!f.isDirectory() || dest.exists() || !f.renameTo(dest)) throw new IllegalStateException("cannot rename to " + name);
        }
        changed(parentId(id));
        return idOf(to);
    }

    @Override
    public void deleteDocument(String id) throws FileNotFoundException {
        File f = file(id);
        String rel = relOf(id);
        if (rel.isEmpty()) throw new FileNotFoundException(id);
        if (f.isFile()) {
            if (!f.delete()) throw new IllegalStateException("cannot delete");
        } else if (files("files.delete", args("paths", new JSONArray().put(rel))) != null) {
            removeEmptyDirs(f); // what Files deleted went to Trash; empty folders left on disk go too
        } else if (!f.isDirectory() || !deleteTree(f)) {
            throw new IllegalStateException("cannot delete (is Sol running?)");
        }
        changed(parentId(id));
    }

    @Override
    public String getDocumentType(String id) throws FileNotFoundException {
        File f = file(id);
        String rel = relOf(id);
        if (f.exists() || rel.isEmpty()) return mime(f.getName(), f.isDirectory());
        DriveListing.Entry e = remoteStat(rel);
        if (e == null) throw new FileNotFoundException(id);
        return mime(e.name, e.dir);
    }

    @Override
    public boolean isChildDocument(String parent, String id) {
        return id.startsWith(PREFIX) && parent.startsWith(PREFIX)
                && (parent.equals(PREFIX) || id.startsWith(parent + "/")) && !id.equals(parent);
    }

    private void changed(String parent) {
        getContext().getContentResolver().notifyChange(DocumentsContract.buildChildDocumentsUri(AUTHORITY, parent), null);
    }

    private static boolean deleteTree(File f) {
        File[] kids = f.isDirectory() ? f.listFiles() : null;
        if (kids != null) for (File k : kids) deleteTree(k);
        return f.delete();
    }

    /** Deletes the empty folders under and at f, never a file (an unpublished edit stays). */
    private static void removeEmptyDirs(File f) {
        File[] kids = f.isDirectory() ? f.listFiles() : null;
        if (kids == null) return;
        for (File k : kids) removeEmptyDirs(k);
        String[] left = f.list();
        if (left != null && left.length == 0) f.delete();
    }

    /** A display name usable as one path element. */
    private static String clean(String n) {
        n = n == null ? "" : n.replace('/', '_').replace('\0', '_').trim();
        if (n.isEmpty() || n.equals(".") || n.equals("..")) throw new IllegalArgumentException("bad name");
        return n;
    }
}
