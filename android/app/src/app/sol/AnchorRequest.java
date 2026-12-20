package app.sol;

final class AnchorRequest {
    static boolean devices(String home, String page) {
        return (home+"#/devices").equals(page);
    }
    static boolean allowed(String home, String frame, String page, String request) {
        return devices(home,page) && (home.equals(frame) || devices(home,frame))
            && request!=null && (request.equals("off") || request.matches("on:[a-z2-7]{52}"));
    }

    static String error(String output) {
        if (output != null) {
            if (output.contains("not offering internet")) return "Ask the Anchor owner to offer internet access.";
            if (output.contains("not approved for internet")) return "Ask the Anchor owner to authorize this device.";
            if (output.contains("forwarding is unavailable")) return "Ask the Anchor owner to check network setup.";
            if (output.contains("not connected")) return "Reconnect to the selected Anchor first.";
        }
        return "Could not change routing. Check VPN permission, the Anchor connection and this device’s approval.";
    }
}
