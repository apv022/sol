package app.sol;

/** Only the local Notes page may request a voice memo, with no other capture resources. */
final class NotesAudio {
    static boolean allowed(String page, String origin, int port, String[] resources, String audio) {
        String notes = "http://notes.localhost:" + port;
        return page != null && page.startsWith(notes + "/")
                && (notes.equals(origin) || (notes + "/").equals(origin))
                && resources.length == 1 && audio.equals(resources[0]);
    }
}
