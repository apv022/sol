package app.sol;

/** Only the local Notes page may request a voice memo, with no other capture resources. */
final class NotesAudio {
    /** Whether page (a top-level URL) is the local Notes app: only it may use the native recorder. */
    static boolean page(String page, int port) {
        return page != null && page.startsWith("http://notes.localhost:" + port + "/");
    }

    static boolean allowed(String page, String origin, int port, String[] resources, String audio) {
        String notes = "http://notes.localhost:" + port;
        return page != null && page.startsWith(notes + "/")
                && (notes.equals(origin) || (notes + "/").equals(origin))
                && resources.length == 1 && audio.equals(resources[0]);
    }
}
