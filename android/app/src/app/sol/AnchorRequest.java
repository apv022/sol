package app.sol;

final class AnchorRequest {
    static boolean devices(String home, String page) {
        return (home+"#/devices").equals(page);
    }
    static boolean allowed(String home, String frame, String page, String request) {
        return devices(home,page) && (home.equals(frame) || devices(home,frame))
            && request!=null && (request.equals("off") || request.matches("on:[a-z2-7]{52}"));
    }
}
