package app.sol;

public final class NotesAudioTest {
    private static final String NOTES = "http://notes.localhost:7777";
    private static void check(boolean want, String page, String origin, String... resources) {
        if (want != (NotesAudio.page(page, 7777) && DeviceAccess.microphone(page, origin, 7777, resources, "audio")))
            throw new AssertionError("unexpected microphone permission");
    }

    public static void main(String[] args) {
        check(true, NOTES + "/#memo", NOTES, "audio");
        check(true, NOTES + "/", NOTES + "/", "audio");
        for (String bad : new String[]{null, "http://localhost:7777/", "http://notes.localhost:7778/",
                "http://files.localhost:7777/", NOTES + "@example.invalid/", "https://notes.localhost:7777/"}) {
            check(false, bad, NOTES, "audio");
            check(false, NOTES + "/", bad, "audio");
        }
        check(false, NOTES + "/", NOTES, "audio", "video");
        check(false, NOTES + "/", NOTES, "video");
        check(false, NOTES + "/", NOTES);
        // The native recorder's bridge answers only on the Notes page itself.
        if (!NotesAudio.page(NOTES + "/", 7777) || !NotesAudio.page(NOTES + "/#voice", 7777)) throw new AssertionError("notes page");
        for (String bad : new String[]{null, "", NOTES, "http://localhost:7777/", "http://notes.localhost:7778/",
                "http://notes.localhost:77770/", "http://files.localhost:7777/", "https://notes.localhost:7777/",
                "http://evil.notes.localhost:7777/", "http://notes.localhost.evil:7777/"})
            if (NotesAudio.page(bad, 7777)) throw new AssertionError("not the notes page: " + bad);
        System.out.println("NotesAudioTest ok");
    }
}
