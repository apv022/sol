package app.sol;

public class AnchorRequestTest {
    public static void main(String[] args) {
        String home="http://localhost:7777/", page=home+"#/devices", on="on:"+"a".repeat(52);
        if (!AnchorRequest.allowed(home,page,page,on) || !AnchorRequest.allowed(home,home,page,"off")
                || AnchorRequest.allowed(home,home,home,on)
                || AnchorRequest.allowed(home,"http://photos.localhost:7777/",page,on))
            throw new AssertionError("frame scope");
        for (String bad : new String[]{null,"","authorize","on:","offer",on+" --home_lan on"})
            if (AnchorRequest.allowed(home,page,page,bad)) throw new AssertionError(bad);
    }
}
