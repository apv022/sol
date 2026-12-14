package app.sol;

final class NoticePolicy {
    static boolean allowed(boolean enabled, boolean sync, long age, long limit) {
        return enabled && (!sync || age <= limit);
    }

    static boolean chat(boolean approval, String app, String from, String device, String id) {
        return !approval && "raygent".equals(app) && from.isEmpty() && !device.isEmpty()
                && id.matches("[a-zA-Z0-9_.-]{1,128}") && !".".equals(id) && !"..".equals(id);
    }
}
