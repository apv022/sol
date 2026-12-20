package app.sol;

public class AnchorRequestTest {
    public static void main(String[] args) {
        String home="http://localhost:7777/", page=home+"#/devices", on="on:"+"a".repeat(52);
        if (AnchorRequest.allowed(home,page,page,"lan:"+"a".repeat(52)) || !AnchorRequest.allowed(home,page,page,on) || !AnchorRequest.allowed(home,home,page,"off")
                || AnchorRequest.allowed(home,home,home,on)
                || AnchorRequest.allowed(home,"http://photos.localhost:7777/",page,on))
            throw new AssertionError("frame scope");
        for (String bad : new String[]{null,"","authorize","lan:","lan:"+ "a".repeat(51),"lan:"+ "a".repeat(52)+" --offer","on:","offer",on+" --home_lan on"})
            if (AnchorRequest.allowed(home,page,page,bad)) throw new AssertionError(bad);
        if (AnchorRequest.error("sol: forbidden: not approved for internet").contains("forbidden")
            || !AnchorRequest.error("not offering internet").contains("offer")
            || AnchorRequest.error("private error").contains("private error")) throw new AssertionError("raw error");
    }
}
