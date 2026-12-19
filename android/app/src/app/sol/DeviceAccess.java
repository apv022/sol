package app.sol;

/** A local app origin has exactly one label. No nested hostnames, userinfo or port aliases. */
final class DeviceAccess {
    static String app(String url, int port) {
        if (url == null || !url.startsWith("http://")) return null;
        int end = url.indexOf('.', 7);
        if (end < 0) return null;
        String id = url.substring(7, end);
        return id.matches("[a-z][a-z0-9-]{1,31}") && !id.equals("sol")
                && url.startsWith("http://" + id + ".localhost:" + port + "/") ? id : null;
    }

    static boolean microphone(String page, String origin, int port, String[] resources, String audio) {
        String id = app(page, port);
        String base = "http://" + id + ".localhost:" + port;
        return id != null && (base.equals(origin) || (base + "/").equals(origin))
                && resources != null && resources.length == 1 && audio.equals(resources[0]);
    }

    static boolean current(String id, String url, int port, int expectedGrant, int actualGrant, int expectedPage, int actualPage) {
        return id != null && expectedGrant == actualGrant && expectedPage == actualPage && id.equals(app(url, port));
    }

    static boolean eligible(String id, String registered, boolean ui, boolean external,
                            boolean declared, boolean running) {
        return id != null && id.equals(registered) && ui && !external && declared && running;
    }
}
