package app.sol;

/** Layout only. The caller has already checked the top-level Sol origin. */
final class WebInsets {
    // Home scrolls the whole document. Keep even a scrolled header outside the bars.
    final boolean hosted;
    final int left, top, right, bottom;

    WebInsets(String host, int left, int top, int right, int bottom, int keyboard) {
        hosted = "localhost".equals(host) || (host != null && host.endsWith(".paired-app.localhost"));
        this.left = hosted ? left : 0;
        this.top = hosted ? top : 0;
        this.right = hosted ? right : 0;
        // Root padding already reserves the keyboard. Reserve only any uncovered bar.
        this.bottom = hosted ? Math.max(0, bottom - keyboard) : 0;
    }
}
