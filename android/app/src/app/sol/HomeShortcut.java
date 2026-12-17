package app.sol;

import java.net.URI;
import java.net.URISyntaxException;

/** Classifies the local Sol Home shortcut without granting that name an app origin. */
final class HomeShortcut {
    private HomeShortcut() {}

    static boolean allowed(String url, String method, boolean mainFrame, boolean userGesture) {
        if (!mainFrame || !userGesture || !"GET".equals(method)) return false;
        try {
            URI u = new URI(url);
            String authority = u.getRawAuthority();
            String path = u.getRawPath();
            return "http".equalsIgnoreCase(u.getScheme())
                    && ("home.sol".equalsIgnoreCase(authority) || "home.sol:80".equalsIgnoreCase(authority))
                    && ("".equals(path) || "/".equals(path))
                    && u.getRawQuery() == null && u.getRawFragment() == null;
        } catch (URISyntaxException | NullPointerException e) {
            return false;
        }
    }
}
