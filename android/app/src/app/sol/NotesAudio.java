package app.sol;

/** Only the local Notes page may request a voice memo, with no other capture resources. */
final class NotesAudio {
    /** Whether page (a top-level URL) is the local Notes app: only it may use the native recorder. */
    static boolean page(String page, int port) {
        return page != null && page.startsWith("http://notes.localhost:" + port + "/");
    }
}
