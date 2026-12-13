package app.sol;

public final class NotesAudioTest {
    private static final String NOTES = "http://notes.localhost:7777";
    private static void check(boolean want, String page, String origin, String... resources) {
        if (want != NotesAudio.allowed(page, origin, 7777, resources, "audio"))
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
        System.out.println("NotesAudioTest ok");
    }
}
