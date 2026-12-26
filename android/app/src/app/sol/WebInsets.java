package app.sol;

/** Layout only. The caller has already checked the top-level Sol origin. */
final class WebInsets {
    // Only paired pages without an explicit CSS contract need native control bounds.
    final boolean hosted, consume;
    final int left, top, right, bottom;

    WebInsets(String host, int left, int top, int right, int bottom, int keyboard, boolean css) {
        boolean paired = host != null && host.endsWith(".paired-app.localhost");
        hosted = paired && !css;
        consume = paired || "localhost".equals(host);
        this.left = hosted ? left : 0;
        this.top = hosted ? top : 0;
        this.right = hosted ? right : 0;
        // Root padding already reserves the keyboard. Reserve only any uncovered bar.
        this.bottom = hosted ? Math.max(0, bottom - keyboard) : 0;
    }
}
