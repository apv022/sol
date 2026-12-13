package app.sol;

import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.TreeMap;

/**
 * What DriveProvider lists in one folder: the folder on disk merged with the Files app's own
 * listing (files.list). On a phone most folders are online only, so they and their files exist
 * in Files' tree but not on disk; listing only the disk hid them from the system Files app and
 * every file picker. Pure logic (no Android types) so android/test/run.sh can test it on a JDK.
 *
 * Invariants: ".sol" (the node's internal folder) is never listed and never a valid path element;
 * names that are not one clean path element are dropped; a name present on disk and in Files is
 * one row, local; virtual and read-only folders (Shared, people's shared folders) never offer
 * create, rename or delete.
 */
final class DriveListing {
    private DriveListing() { }

    /** The node's internal folder at the top of SolDrive. */
    static final String INTERNAL = ".sol";

    /** One child of a folder, from disk or from Files. */
    static final class Entry {
        final String name;
        final boolean dir;
        final long size, mtime;
        /** It is on this phone's disk (else online only: Files fetches it on open). */
        final boolean local;
        final boolean readOnly, virtual;

        Entry(String name, boolean dir, long size, long mtime, boolean local, boolean readOnly, boolean virtual) {
            this.name = name; this.dir = dir; this.size = size; this.mtime = mtime;
            this.local = local; this.readOnly = readOnly; this.virtual = virtual;
        }

        @Override public String toString() {
            return name + (dir ? "/" : "") + (local ? "" : " (online)") + (readOnly ? " ro" : "") + (virtual ? " virtual" : "");
        }
    }

    /** Whether name is usable as one path element below SolDrive (at the top, not ".sol"). */
    static boolean cleanName(String name, boolean top) {
        if (name == null || name.isEmpty() || name.equals(".") || name.equals("..")) return false;
        if (name.indexOf('/') >= 0 || name.indexOf('\0') >= 0) return false;
        return !(top && name.equals(INTERNAL));
    }

    /**
     * The path relative to SolDrive for a document id ("drive:" + path), or null when the id is not
     * ours or names "..", ".", an empty element or anything inside ".sol" (at any depth: the node's
     * own folder is only at the top, but nothing below SolDrive is called that on purpose).
     */
    static String rel(String id, String prefix) {
        if (id == null || !id.startsWith(prefix)) return null;
        String r = id.substring(prefix.length());
        if (r.isEmpty()) return "";
        for (String part : r.split("/", -1)) {
            if (part.isEmpty() || part.equals(".") || part.equals("..") || part.equals(INTERNAL)) return null;
        }
        return r;
    }

    /** The parent of a relative path ("" for a top-level name). */
    static String parent(String rel) {
        int i = rel.lastIndexOf('/');
        return i < 0 ? "" : rel.substring(0, i);
    }

    /** dir/name joined as a relative path. */
    static String join(String dir, String name) { return dir.isEmpty() ? name : dir + "/" + name; }

    /**
     * Merges a folder's disk children with Files' listing of it (null when the node could not be
     * asked: then only the disk is listed). Sorted by name, folders first, as Files shows them.
     */
    static List<Entry> merge(List<Entry> disk, List<Entry> files, boolean top) {
        Map<String, Entry> out = new TreeMap<>();
        if (files != null) for (Entry e : files) {
            if (!cleanName(e.name, top)) continue;
            out.put(e.name, new Entry(e.name, e.dir, e.size, e.mtime, false, e.readOnly, e.virtual));
        }
        for (Entry e : disk) {
            if (!cleanName(e.name, top)) continue;
            Entry f = out.get(e.name);
            // On disk wins for what is there now; Files still says whether it may be changed.
            boolean ro = f != null && f.readOnly, virt = f != null && f.virtual;
            out.put(e.name, new Entry(e.name, e.dir, e.size, e.mtime, true, ro, virt));
        }
        List<Entry> list = new ArrayList<>(out.values());
        Collections.sort(list, (a, b) -> a.dir != b.dir ? (a.dir ? -1 : 1)
                : a.name.toLowerCase(Locale.ROOT).compareTo(b.name.toLowerCase(Locale.ROOT)));
        return list;
    }

    /** Whether a folder may get new children (Files' virtual and read-only folders may not). */
    static boolean canCreate(Entry e) { return e.dir && !e.readOnly && !e.virtual; }

    /** Whether an entry may be renamed or deleted (never SolDrive itself, nor virtual or read-only). */
    static boolean canChange(Entry e, boolean isRoot) { return !isRoot && !e.readOnly && !e.virtual; }

    /** Whether a file's content may be written. */
    static boolean canWrite(Entry e) { return !e.dir && !e.readOnly && !e.virtual; }

    /**
     * A name for a new document in a folder whose children are taken (disk and online-only alike):
     * "name (2).ext" when taken, so creating never lands on an online-only file of the same name
     * (which the node would then see as an edit of it).
     */
    static String unique(String name, boolean folder, java.util.Set<String> taken) {
        if (!taken.contains(name)) return name;
        int dot = folder ? -1 : name.lastIndexOf('.');
        String base = dot > 0 ? name.substring(0, dot) : name, ext = dot > 0 ? name.substring(dot) : "";
        for (int i = 2; ; i++) {
            String n = base + " (" + i + ")" + ext;
            if (!taken.contains(n)) return n;
        }
    }

    /** The summary line for a row (shown in the system Files app's list view), or null. */
    static String summary(Entry e) {
        if (e.virtual) return null;
        if (!e.local && !e.dir) return "Online only: downloaded to this phone when opened";
        if (!e.local) return "Online only";
        return null;
    }
}
