package app.sol;

import java.util.Arrays;
import java.util.HashSet;
import java.util.List;

/** DriveListing on a plain JDK (android/test/run.sh): what the Sol location lists and allows. */
public final class DriveListingTest {
    private static int failed;

    private static void check(boolean ok, String what) {
        if (!ok) { failed++; System.err.println("FAIL: " + what); }
    }

    private static DriveListing.Entry disk(String name, boolean dir) { return new DriveListing.Entry(name, dir, 7, 1000, true, false, false); }
    private static DriveListing.Entry files(String name, boolean dir) { return new DriveListing.Entry(name, dir, 9, 2000, false, false, false); }

    public static void main(String[] args) {
        // The bug: a phone keeps folders online only, so the disk has only Notes. Files' listing
        // has the folders made on the desktop, empty or not; the merge shows them all.
        List<DriveListing.Entry> disk = Arrays.asList(disk("Notes", true), disk(".sol", true), disk("saved.pdf", false));
        List<DriveListing.Entry> remote = Arrays.asList(files("Notes", true), files("Projects", true), files("Empty", true),
                files("plan.txt", false), files("saved.pdf", false),
                new DriveListing.Entry("Shared", true, 0, 0, false, true, true));
        List<DriveListing.Entry> got = DriveListing.merge(disk, remote, true);
        check(got.toString().equals("[Empty/ (online), Notes/, Projects/ (online), Shared/ (online) ro virtual, plan.txt (online), saved.pdf]"),
                "merged root: " + got);
        check(DriveListing.merge(disk, null, true).toString().equals("[Notes/, saved.pdf]"), "without the node: disk only, no .sol");
        DriveListing.Entry saved = got.get(got.size() - 1);
        check(saved.local && saved.size == 7, "on disk wins for size and local");

        // .sol is only hidden at the top; elsewhere it is an ordinary name in listings.
        check(DriveListing.merge(Arrays.asList(disk(".sol", true)), null, false).size() == 1, ".sol below the top is listed");
        check(DriveListing.merge(Arrays.asList(disk("a/b", false), disk("..", true)), Arrays.asList(files("", false)), false).isEmpty(),
                "names that are not one path element are dropped");

        // Write rules: Shared and read-only shares never offer create, rename or delete.
        DriveListing.Entry shared = got.get(3);
        check(!DriveListing.canCreate(shared) && !DriveListing.canChange(shared, false), "virtual Shared is fixed");
        DriveListing.Entry ro = new DriveListing.Entry("Bob", true, 0, 0, false, true, false);
        check(!DriveListing.canCreate(ro) && !DriveListing.canChange(ro, false), "read-only share");
        check(!DriveListing.canWrite(new DriveListing.Entry("x.txt", false, 1, 1, true, true, false)), "read-only file");
        check(DriveListing.canCreate(got.get(0)) && DriveListing.canChange(got.get(0), false), "an online-only folder of mine can change");
        check(!DriveListing.canChange(disk("", true), true), "SolDrive itself is never renamed or deleted");

        // IDs: the path relative to SolDrive, nothing outside it and nothing in .sol.
        check("".equals(DriveListing.rel("drive:", "drive:")), "root id");
        check("Projects/Deep".equals(DriveListing.rel("drive:Projects/Deep", "drive:")), "nested id");
        for (String bad : new String[]{"drive:..", "drive:a/../b", "drive:./a", "drive:.sol", "drive:.sol/keys", "drive:a//b", "drive:a/", "other:a", null})
            check(DriveListing.rel(bad, "drive:") == null, "refused id " + bad);
        check("a/b".equals(DriveListing.join("a", "b")) && "b".equals(DriveListing.join("", "b")), "join");
        check("a".equals(DriveListing.parent("a/b")) && "".equals(DriveListing.parent("b")), "parent");

        // New documents never take an online-only name (the node would see an edit of that file).
        HashSet<String> taken = new HashSet<>(Arrays.asList("plan.txt", "plan (2).txt", "Empty"));
        check("plan (3).txt".equals(DriveListing.unique("plan.txt", false, taken)), "unique file");
        check("Empty (2)".equals(DriveListing.unique("Empty", true, taken)), "unique folder");
        check("new.txt".equals(DriveListing.unique("new.txt", false, taken)), "free name");

        check(DriveListing.summary(got.get(4)).startsWith("Online only"), "online-only file summary");
        check(DriveListing.summary(saved) == null && DriveListing.summary(shared) == null, "no summary for local or virtual");

        if (failed > 0) { System.err.println(failed + " failed"); System.exit(1); }
        System.out.println("DriveListingTest ok");
    }
}
