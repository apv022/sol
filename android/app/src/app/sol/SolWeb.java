package app.sol;

import android.app.Activity;
import android.content.ContentValues;
import android.content.Intent;
import android.graphics.Color;
import android.net.Uri;
import android.os.Build;
import android.os.Environment;
import android.provider.MediaStore;
import android.view.View;
import android.view.WindowInsets;
import android.webkit.CookieManager;
import android.webkit.PermissionRequest;
import android.webkit.URLUtil;
import android.webkit.ValueCallback;
import android.webkit.WebChromeClient;
import android.webkit.WebResourceRequest;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.FrameLayout;
import android.widget.Toast;

import java.io.File;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;

/**
 * One activity's window onto Sol's web UIs: an edge-to-edge window and a WebView signed in to
 * the node, shared by MainActivity (the Sol app) and AppActivity (one app in its own task).
 *
 * The launcher is http://localhost:7777/ and each app is http://&lt;app&gt;.localhost:7777/
 * (Chromium resolves *.localhost to loopback itself). The page draws under transparent system
 * bars and is told their size as --sol-inset-* CSS properties (WebView does not supply them to
 * the kit as env()). Paired pages get a native safe viewport instead. Pages reach the shell through
 * window.SolAndroid (Bridge), which answers only while the top page is Home or an app installed
 * here (PagePolicy). The WebView never shows other sites: they open in the browser. CookieManager is process-wide, so
 * every window shares the one Sol session and each app origin's cookie.
 */
final class SolWeb {
    static final String ORIGIN_SUFFIX = "localhost";
    static final String HOME = "http://localhost:" + NodeService.PORT + "/";
    private static final int REQ_PHOTOS = 9;
    private boolean photoWifi = true;
    private int photoEpoch = -1, photoPage = -1;

    private void choosePhotoAlbum() {
        int epoch = photoEpoch, page = photoPage;
        java.util.function.BooleanSupplier valid = () -> current("photos", epoch, page)
            && appUrl("photos").equals(pageUrl);
        if (valid.getAsBoolean()) PhotoMedia.choose(act, photoWifi, valid);
    }
    private final android.content.SharedPreferences.OnSharedPreferenceChangeListener photoChange =
        (prefs,key) -> photoChanged();

    private void photoChanged() {
        if (web != null && appUrl("photos").equals(web.getUrl()))
            web.evaluateJavascript("window.dispatchEvent(new Event('sol-photos'))",null);
    }

    static final int REQ_FILE = 1;
    /** The calendar permissions request (calendarSync(true)); activities forward the result to permissionsResult. */
    static final int REQ_CALENDAR = 3;
    /** The Nearby devices (or, below Android 13, location) request (wifiDirect(true)). */
    static final int REQ_WIFI_DIRECT = 4;
    /** The Bluetooth permissions request (ble(true)). */
    static final int REQ_BLE = 5;
    static final int REQ_VPN = 7;
    /** Notes' native recorder asking for the microphone (and, Android 13+, notifications) before a take. */
    static final int REQ_REC = 8;

    private final Activity act;
    private final FrameLayout root;
    /** Runs after the insets change (MainActivity keeps its native setup screens clear of the bars). */
    Runnable onInsets;
    /** Settings' "Remove Sol from this phone" (only the Sol app offers it); null ignores it. */
    Runnable onReset;

    WebView web;
    private ValueCallback<Uri[]> chooser;
    private static final int REQ_MIC = 6;
    private PermissionRequest microphone;
    private boolean microphonePrompt;
    private String afterLogin;
    /** The URL of the top-level page, kept for the bridge (which runs off the UI thread). */
    private volatile String pageUrl;
    // Populated only by the private Android shortcut activity, never by a URL fragment.
    final java.util.concurrent.atomic.AtomicReference<String> shortcut = new java.util.concurrent.atomic.AtomicReference<>();
    /** App sign-ins that failed in a row: stop sending the page round in circles. */
    private int openFailures;
    /** Notes' recorder: state changes reach the Notes page here (registered by build). */
    private NotesRecorder.Listener recorder;
    /** Whether the Notes page says it is visible (its visibilitychange; see Bridge.recVisible). */
    private volatile boolean notesVisible;
    /** A take Notes asked for while Android asks for the microphone: {bitrate, ctx}. */
    private int recBitrate;
    private String recCtx;

    SolWeb(Activity act, FrameLayout root) {
        this.act = act;
        this.root = root;
    }

    // ---- window ----

    /** The system bar insets (status, navigation, cutout) and the keyboard's, in physical px. */
    int insTop, insBottom, insLeft, insRight, insIme;

    private boolean hostedViewport, consumeInsets, pairedCSS;
    private Boolean lightStatus, lightNavigation;
    private int barBottom;

    /** Home and CSS-aware pages draw under the bars. Reserve the keyboard once. */
    void edgeToEdge() {
        android.view.Window w = act.getWindow();
        if (Build.VERSION.SDK_INT >= 30) w.setDecorFitsSystemWindows(false);
        else root.setSystemUiVisibility(View.SYSTEM_UI_FLAG_LAYOUT_STABLE | View.SYSTEM_UI_FLAG_LAYOUT_FULLSCREEN
                | View.SYSTEM_UI_FLAG_LAYOUT_HIDE_NAVIGATION);
        if (Build.VERSION.SDK_INT >= 29) { // no grey scrim behind the bars: the page draws there
            w.setNavigationBarContrastEnforced(false);
            w.setStatusBarContrastEnforced(false);
        }
        if (Build.VERSION.SDK_INT >= 28) {
            android.view.WindowManager.LayoutParams a = w.getAttributes();
            a.layoutInDisplayCutoutMode = Build.VERSION.SDK_INT >= 30
                    ? android.view.WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_ALWAYS
                    : android.view.WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_SHORT_EDGES;
            w.setAttributes(a);
        }
        barIcons();
        root.setOnApplyWindowInsetsListener((v, ins) -> {
            int top, bottom, left, right, ime;
            if (Build.VERSION.SDK_INT >= 30) {
                android.graphics.Insets b = ins.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout());
                top = b.top; bottom = b.bottom; left = b.left; right = b.right;
                ime = ins.getInsets(WindowInsets.Type.ime()).bottom;
            } else {
                // Older DecorViews can consume stable insets before dispatch to the
                // content frame, even while it lays out under the status bar.
                WindowInsets bars = v.getRootWindowInsets();
                if (bars == null) bars = ins;
                top = bars.getStableInsetTop(); bottom = bars.getStableInsetBottom();
                left = bars.getStableInsetLeft(); right = bars.getStableInsetRight();
                if (Build.VERSION.SDK_INT >= 28 && bars.getDisplayCutout() != null) {
                    android.view.DisplayCutout cutout = bars.getDisplayCutout();
                    left = Math.max(left, cutout.getSafeInsetLeft());
                    right = Math.max(right, cutout.getSafeInsetRight());
                    top = Math.max(top, cutout.getSafeInsetTop());
                    bottom = Math.max(bottom, cutout.getSafeInsetBottom());
                }
                // With adjustResize the system inset grows by the keyboard; the stable one does not.
                ime = ins.getSystemWindowInsetBottom() > bottom ? ins.getSystemWindowInsetBottom() : 0;
            }
            insTop = top; insLeft = left; insRight = right; insIme = ime;
            barBottom = bottom;
            insBottom = ime > 0 ? 0 : bottom; // the keyboard covers the navigation bar
            v.setPadding(0, 0, 0, ime);
            if (onInsets != null) onInsets.run();
            pushInsets();
            // Do not let a newer WebView add env() padding inside the safe viewport.
            if (consumeInsets) {
                if (Build.VERSION.SDK_INT >= 30) return WindowInsets.CONSUMED;
                if (Build.VERSION.SDK_INT >= 28) ins = ins.consumeDisplayCutout();
                return ins.consumeSystemWindowInsets().consumeStableInsets();
            }
            return ins;
        });
    }

    /** Whether the system is in dark mode. */
    boolean night() {
        return (act.getResources().getConfiguration().uiMode & android.content.res.Configuration.UI_MODE_NIGHT_MASK)
                == android.content.res.Configuration.UI_MODE_NIGHT_YES;
    }

    /** Dark bar icons on a light theme, light icons on a dark one (the system's day/night mode). */
    void barIcons() {
        boolean status = lightStatus == null ? !night() : lightStatus;
        boolean nav = lightNavigation == null ? !night() : lightNavigation;
        if (Build.VERSION.SDK_INT >= 30) {
            android.view.WindowInsetsController c = act.getWindow().getInsetsController();
            int both = android.view.WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS
                    | android.view.WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS;
            if (c != null) c.setSystemBarsAppearance(
                    (status ? android.view.WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS : 0)
                    | (nav ? android.view.WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS : 0), both);
        } else {
            int f = root.getSystemUiVisibility() & ~(View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR | View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR);
            if (status) f |= View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR;
            if (nav) f |= View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR;
            root.setSystemUiVisibility(f);
        }
    }

    /** Day/night switched: the window background and the bar icons follow. */
    void configurationChanged() {
        barIcons();
        root.requestApplyInsets();
        if (web != null) web.post(() -> { if (web != null) pairedSurface(web.getUrl()); });
    }

    /** Recompute from absolute physical pixels, including on redirects and Back. */
    private void layoutPage(String url) {
        if (web == null || url == null) return;
        Uri uri = Uri.parse(url);
        WebInsets m = new WebInsets(isLocal(uri) ? uri.getHost() : null,
                insLeft, insTop, insRight, barBottom, insIme, pairedCSS);
        FrameLayout.LayoutParams lp = (FrameLayout.LayoutParams) web.getLayoutParams();
        if (lp.leftMargin != m.left || lp.topMargin != m.top || lp.rightMargin != m.right || lp.bottomMargin != m.bottom) {
            lp.setMargins(m.left, m.top, m.right, m.bottom);
            web.setLayoutParams(lp);
        }
        hostedViewport = m.hosted;
        if (consumeInsets != m.consume) {
            consumeInsets = m.consume;
            root.requestApplyInsets();
        }
    }

    // Older hosted sites position fixed controls relative to the viewport.
    // Continue their canvas behind the bars without moving those controls.
    // Only an explicit opt-in hands the whole viewport to a paired document.
    private void pairedSurface(String url) {
        if (url == null || web == null || !isLocal(Uri.parse(url))
                || !Uri.parse(url).getHost().endsWith(".paired-app.localhost")) return;
        int epoch = navigation;
        String js = "(function(){var b=getComputedStyle(document.body),h=getComputedStyle(document.documentElement);"
                + "var bg=b.backgroundColor==='rgba(0, 0, 0, 0)'?h.backgroundColor:b.backgroundColor;"
                + "var m=document.querySelector('meta[name=sol-insets]');"
                + "return [!!m&&m.content==='css',bg,h.colorScheme==='dark'];})()";
        web.evaluateJavascript(js, result -> {
            if (web == null || navigation != epoch || !url.equals(web.getUrl())
                    || result == null || result.length() > 128) return;
            try {
                org.json.JSONArray data = new org.json.JSONArray(result);
                int color = data.getBoolean(2) ? Color.BLACK : Color.WHITE;
                java.util.regex.Matcher rgb = java.util.regex.Pattern.compile(
                        "rgb[(]([0-9]{1,3}), ([0-9]{1,3}), ([0-9]{1,3})[)]").matcher(data.getString(1));
                if (rgb.matches()) color = Color.rgb(Integer.parseInt(rgb.group(1)),
                        Integer.parseInt(rgb.group(2)), Integer.parseInt(rgb.group(3)));
                root.setBackgroundColor(color);
                lightStatus = lightNavigation = Color.luminance(color) > 0.18f;
                barIcons();
                if (pairedCSS != data.getBoolean(0)) {
                    pairedCSS = data.getBoolean(0);
                    pushInsets();
                }
            } catch (org.json.JSONException ignored) { }
        });
    }

    /** Never add CSS insets inside a viewport already fitted by native margins. */
    void pushInsets() {
        if (web == null) return;
        String u = web.getUrl();
        layoutPage(u);
        if (hostedViewport || u == null || !isLocal(Uri.parse(u))) return;
        float d = act.getResources().getDisplayMetrics().density;
        String js = "(function(s){s.setProperty('--sol-inset-top','" + css(insTop, d) + "');"
                + "s.setProperty('--sol-inset-bottom','" + css(insBottom, d) + "');"
                + "s.setProperty('--sol-inset-left','" + css(insLeft, d) + "');"
                + "s.setProperty('--sol-inset-right','" + css(insRight, d) + "');})(document.documentElement.style)";
        web.evaluateJavascript(js, null);
    }

    private static String css(int px, float density) {
        return String.format(java.util.Locale.ROOT, "%.1fpx", px / density);
    }

    // ---- the web view ----

    /** Creates the WebView (hidden until show) behind anything already in root. */
    void build() {
        if (web != null) return;
        ClientAccess.register(this);
        PhotoJob.prefs(act).registerOnSharedPreferenceChangeListener(photoChange);
        web = new WebView(act);
        web.setBackgroundColor(Color.TRANSPARENT);
        web.setVisibility(View.INVISIBLE);
        WebSettings s = web.getSettings();
        s.setJavaScriptEnabled(true);
        s.setDomStorageEnabled(true);
        s.setMediaPlaybackRequiresUserGesture(false);
        s.setAllowFileAccess(false);
        s.setAllowContentAccess(false);
        // " SolAndroid/<version>" lets the node name this session "Sol app on Android".
        s.setUserAgentString(s.getUserAgentString() + " SolAndroid/" + versionName(act));
        web.addJavascriptInterface(new Bridge(), "SolAndroid");
        CookieManager.getInstance().setAcceptCookie(true);
        web.setWebViewClient(new WebViewClient() {
            @Override
            public boolean shouldOverrideUrlLoading(WebView v, WebResourceRequest r) {
                Uri u = r.getUrl();
                // The reserved home name is never fetched or handed to an external
                // browser here. A user-initiated top-level link opens the actual
                // local UI, keeping the authenticated localhost origin.
                if ("home.sol".equalsIgnoreCase(u.getHost())) {
                    if (HomeShortcut.allowed(u.toString(), r.getMethod(), r.isForMainFrame(), r.hasGesture())) {
                        v.loadUrl(HOME);
                    }
                    return true;
                }
                if (isLocal(u) && ORIGIN_SUFFIX.equals(u.getHost()) && "/_sol/open".equals(u.getPath())) {
                    openApp(u); // an app origin asks the root to sign this WebView in there
                    return true;
                }
                if (isLocal(u)) { // launcher and app origins stay in this WebView
                    // the next page's scripts can start before onPageStarted: end this page's say first
                    if (r.isForMainFrame() && !PagePolicy.own(u.toString(), NodeService.PORT)) pageUrl = null;
                    return false;
                }
                if (PagePolicy.leave(v.getUrl(), u.getScheme(), r.isForMainFrame(), r.hasGesture(), NodeService.PORT)) {
                    Intent out = new Intent(Intent.ACTION_VIEW, u).addCategory(Intent.CATEGORY_BROWSABLE);
                    try { act.startActivity(out); } catch (RuntimeException ignored) { }
                }
                return true;
            }

            @Override
            public void onPageStarted(WebView v, String url, android.graphics.Bitmap icon) {
                navigation++; recCtx = null; capturing = false; finishMicrophone(false);
                pageUrl = url;
                pairedCSS = false;
                lightStatus = lightNavigation = null;
                root.setBackgroundResource(R.color.win_bg);
                barIcons();
                layoutPage(url);
            }

            @Override
            public void doUpdateVisitedHistory(WebView v, String url, boolean reload) { pageUrl = url; }

            @Override
            public void onPageCommitVisible(WebView v, String url) { pushInsets(); pairedSurface(url); }

            @Override
            public void onPageFinished(WebView v, String url) {
                pushInsets();
                pairedSurface(url);
                // The login redirect has landed on /: now go where the user was headed (Files after a share).
                if (afterLogin != null && HOME.equals(url)) { String t = afterLogin; afterLogin = null; v.loadUrl(t); }
            }
        });
        web.setWebChromeClient(new WebChromeClient() {
            @Override
            public boolean onJsPrompt(WebView v, String url, String message, String data, android.webkit.JsPromptResult result) {
                // Unlike JavascriptInterface, WebChromeClient supplies the calling frame URL.
                if ("sol.anchor.v1".equals(message)) {
                    boolean ok = AnchorRequest.allowed(HOME, url, v.getUrl(), data);
                    result.confirm(ok ? "queued" : "denied");
                    if (ok) confirmAnchor(data, navigation);
                    return true;
                }
                if (!"sol.share-file.v1".equals(message)) return false;
                String id = DeviceAccess.app(url, NodeService.PORT);
                boolean accepted = false;
                if (id != null && id.equals(DeviceAccess.app(v.getUrl(), NodeService.PORT))
                        && data != null && data.length() < 16384) {
                    try {
                        org.json.JSONObject file = new org.json.JSONObject(data);
                        accepted = requestShare(id, file.getString("url"), file.optString("mime"), file.optString("name"));
                    } catch (org.json.JSONException invalid) { /* deny */ }
                }
                result.confirm(accepted ? "queued" : "denied");
                return true;
            }

            @Override
            public void onPermissionRequest(PermissionRequest request) {
                if (microphone != null || microphonePrompt || !canRecord(request)) {
                    request.deny();
                    return;
                }
                microphone = request;
                consent("microphone", "Record audio", false, () -> {
                    if (microphone != request) return;
                    if (!canRecord(request)) { finishMicrophone(false); return; }
                    if (act.checkSelfPermission(android.Manifest.permission.RECORD_AUDIO)
                            == android.content.pm.PackageManager.PERMISSION_GRANTED) {
                        finishMicrophone(true);
                        return;
                    }
                    microphonePrompt = true;
                    try { act.requestPermissions(new String[]{android.Manifest.permission.RECORD_AUDIO}, REQ_MIC); }
                    catch (RuntimeException e) { microphonePrompt = false; finishMicrophone(false); }
                }, () -> { if (microphone == request) finishMicrophone(false); });
            }

            @Override
            public void onPermissionRequestCanceled(PermissionRequest request) {
                if (microphone == request) microphone = null;
                // Keep the prompt reserved until Android returns its result.
            }

            @Override
            public boolean onShowFileChooser(WebView v, ValueCallback<Uri[]> cb, FileChooserParams p) {
                if (chooser != null) chooser.onReceiveValue(null);
                chooser = cb;
                try {
                    Intent i = p.createIntent();
                    if (p.getMode() == FileChooserParams.MODE_OPEN_MULTIPLE) i.putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true);
                    act.startActivityForResult(i, REQ_FILE);
                } catch (RuntimeException e) {
                    chooser = null;
                    return false;
                }
                return true;
            }
        });
        web.setDownloadListener((url, ua, cd, mime, len) -> {
            if (pageUrl == null) pageUrl = web.getUrl(); // the link was a file, the page stays
            if (!PagePolicy.save(web.getUrl(), url, NodeService.PORT)) return;
            if (explicitDownload(url, cd)) download(url, cd, mime);
            else openNative(url, mime, null); // an inline preview (a PDF in an iframe): view, do not save
        });
        root.addView(web, 0, new FrameLayout.LayoutParams(-1, -1));
        recorder = new NotesRecorder.Listener() {
            @Override public void changed(String json) { act.runOnUiThread(() -> recEvent("sol-recorder", json)); }
            @Override public boolean showing() { return notesVisible && NotesAudio.page(pageUrl, NodeService.PORT); }
        };
        NotesRecorder.listen(recorder);
    }

    /** Hands Notes' page a recorder event (only while the top page is Notes). */
    private void recEvent(String name, String json) {
        if (web == null || !NotesAudio.page(web.getUrl(), NodeService.PORT)) return;
        web.evaluateJavascript("window.dispatchEvent(new CustomEvent('" + name + "',{detail:" + json + "}))", null);
    }

    /**
     * Starts Notes' native take once the microphone is allowed: asks Android first when it is not
     * (with notifications on Android 13+, so the Stop button shows; refusing that only hides it).
     * Runs on the UI thread, from the Notes page's Record button.
     */
    private void recStart(int bitrate, String ctx) {
        if (web == null || !web.isShown() || act.isFinishing() || act.isDestroyed()
                || !NotesAudio.page(web.getUrl(), NodeService.PORT)) {
            recEvent("sol-recorder", "{\"phase\":\"idle\",\"error\":\"start\"}");
            return;
        }
        boolean mic = act.checkSelfPermission(android.Manifest.permission.RECORD_AUDIO) == android.content.pm.PackageManager.PERMISSION_GRANTED;
        boolean notes = Build.VERSION.SDK_INT < 33
                || act.checkSelfPermission(android.Manifest.permission.POST_NOTIFICATIONS) == android.content.pm.PackageManager.PERMISSION_GRANTED;
        if (mic && notes) {
            String err = NotesRecorder.start(act, bitrate, ctx);
            if (!err.isEmpty()) recEvent("sol-recorder", "{\"phase\":\"idle\",\"error\":\"" + err + "\"}");
            return;
        }
        recBitrate = bitrate;
        recCtx = ctx;
        String[] ask = Build.VERSION.SDK_INT >= 33
                ? new String[]{android.Manifest.permission.RECORD_AUDIO, android.Manifest.permission.POST_NOTIFICATIONS}
                : new String[]{android.Manifest.permission.RECORD_AUDIO};
        try {
            act.requestPermissions(ask, REQ_REC);
        } catch (RuntimeException e) {
            recCtx = null;
            recEvent("sol-recorder", "{\"phase\":\"idle\",\"error\":\"permission\"}");
        }
    }

    /** Removes and destroys the WebView (the Sol app's reset, or the activity going away). */
    void destroy() {
        if (web == null) return;
        // The take goes on (NotesRecorder owns it): this window only stops listening.
        if (recorder != null) NotesRecorder.unlisten(recorder);
        recorder = null;
        finishMicrophone(false);
        root.removeView(web);
        ClientAccess.unregister(this);
        PhotoJob.prefs(act).unregisterOnSharedPreferenceChangeListener(photoChange);
        web.destroy();
        web = null;
        pageUrl = null;
    }

    /** Whether the URL is this device's own UI: localhost or *.localhost on Sol's port. */
    static boolean isLocal(Uri u) {
        String h = u.getHost();
        return "http".equals(u.getScheme()) && h != null && u.getPort() == NodeService.PORT
                && (h.equals(ORIGIN_SUFFIX) || h.endsWith("." + ORIGIN_SUFFIX));
    }

    /**
     * Shows target once the node is serving. The WebView is logged into the Sol app with a
     * one-time login code from `libsol.so open --print`, which works on every Android version.
     * (The daemon's same-user auto-login reads /proc/net/tcp, which Android 10+ hides from apps,
     * so it cannot be relied on.) The session cookie outlives the process, so a restart whose
     * cookie the node still accepts just loads the page; a fresh code is fetched only when it does
     * not. An app origin is signed in from this session on first use (openApp).
     */
    void show(String target) {
        if (web == null) return;
        web.setVisibility(View.VISIBLE);
        String cookie = CookieManager.getInstance().getCookie(HOME);
        new Thread(() -> {
            if (sessionLive(cookie)) { // signed in from an earlier start: no new session
                act.runOnUiThread(() -> { if (web != null) web.loadUrl(target); });
                return;
            }
            String[] r = NodeService.cli(act, "open", "--print");
            String last = r[1].contains("\n") ? r[1].substring(r[1].lastIndexOf('\n') + 1) : r[1];
            String login = r[0].equals("0") && last.startsWith(HOME + "login?code=") ? last : null;
            act.runOnUiThread(() -> {
                if (web == null) return;
                if (login != null) { afterLogin = target.equals(HOME) ? null : target; web.loadUrl(login); }
                else web.loadUrl(target); // no code: fall back to same-user auto-login
            });
        }, "sol-login").start();
    }

    /** Whether the WebView's Sol session cookie is still accepted by the node (an admin read). */
    private static boolean sessionLive(String cookie) {
        if (cookie == null || !cookie.contains("sol_session=")) return false;
        try {
            HttpURLConnection c = (HttpURLConnection) new URL("http://127.0.0.1:" + NodeService.PORT + "/admin/v1/status").openConnection();
            c.setRequestProperty("Host", "localhost:" + NodeService.PORT);
            c.setRequestProperty("Origin", "http://localhost:" + NodeService.PORT);
            c.setRequestProperty("Cookie", cookie);
            try { return c.getResponseCode() == 200; } finally { c.disconnect(); }
        } catch (java.io.IOException e) {
            return false;
        }
    }

    /**
     * Signs the WebView in on an app origin (Files, Notes, a contact's app) and opens it there.
     *
     * The daemon's own flow is a redirect chain: the app origin sends an unsigned page load to
     * the root's /_sol/open, which mints a one-time code and redirects to /_sol/login?code= on
     * the app origin, which sets its sol_app cookie (SameSite=Strict). Chromium counts
     * files.localhost and localhost as different sites ("localhost" has no registrable domain),
     * so the WebView neither keeps nor sends a Strict cookie that arrived through that cross-site
     * chain, and the page redirects forever. The same two requests are made here instead, with
     * the root session's cookie, and the resulting sol_app cookie is stored for exactly that
     * origin, HttpOnly (Lax: the daemon's Origin / Sec-Fetch checks are the CSRF guard). The
     * code, the session and the cookie are never logged.
     */
    private void openApp(Uri open) {
        String rootCookie = CookieManager.getInstance().getCookie(HOME);
        new Thread(() -> {
            String target = null;
            try {
                String[] first = get(HOME.substring(0, HOME.length() - 1) + open.getEncodedPath()
                        + (open.getEncodedQuery() != null ? "?" + open.getEncodedQuery() : ""), rootCookie);
                Uri login = first[0] == null ? null : Uri.parse(first[0]);
                if (login != null && isLocal(login) && "/_sol/login".equals(login.getPath())) {
                    String origin = "http://" + login.getHost() + ":" + NodeService.PORT;
                    String[] second = get(login.toString(), null);
                    if (second[1] != null) {
                        CookieManager cm = CookieManager.getInstance();
                        cm.setCookie(origin, second[1] + "; Path=/; Max-Age=2592000; HttpOnly");
                        cm.flush();
                        String next = second[0] != null && second[0].startsWith("/") ? second[0] : "/";
                        target = origin + next;
                    }
                }
            } catch (java.io.IOException ignored) { }
            String go = target;
            act.runOnUiThread(() -> {
                if (web == null) return;
                if (go != null) { openFailures = 0; web.loadUrl(go); return; }
                // The root session is gone: sign in again and retry the app, but not forever.
                String to = open.getQueryParameter("to"), next = open.getQueryParameter("next");
                String retry = ++openFailures <= 2 && to != null && to.matches("[a-z0-9][a-z0-9.-]*")
                        ? "http://" + to + "." + ORIGIN_SUFFIX + ":" + NodeService.PORT
                                + (next != null && next.startsWith("/") && !next.startsWith("//") ? next : "/")
                        : HOME;
                show(retry);
            });
        }, "sol-open-app").start();
    }

    /** The web address of an installed app of this node. */
    static String appUrl(String id) { return "http://" + id + "." + ORIGIN_SUFFIX + ":" + NodeService.PORT + "/"; }

    /**
     * One GET to the node on loopback without following redirects; returns {Location,
     * "sol_app=..." from Set-Cookie}. The URL's host goes in the Host header (the node routes
     * on it), the connection itself is to 127.0.0.1.
     */
    private static String[] get(String url, String cookie) throws java.io.IOException {
        Uri u = Uri.parse(url);
        HttpURLConnection c = (HttpURLConnection) new URL("http://127.0.0.1:" + NodeService.PORT
                + u.getEncodedPath() + (u.getEncodedQuery() != null ? "?" + u.getEncodedQuery() : "")).openConnection();
        c.setInstanceFollowRedirects(false);
        c.setRequestProperty("Host", u.getHost() + ":" + NodeService.PORT);
        c.setRequestProperty("Sec-Fetch-Mode", "navigate");
        if (cookie != null) c.setRequestProperty("Cookie", cookie);
        try {
            c.getResponseCode();
            String app = null;
            java.util.List<String> set = c.getHeaderFields().get("Set-Cookie");
            if (set != null) for (String h : set) {
                String kv = h.split(";", 2)[0].trim();
                if (kv.startsWith("sol_app=")) app = kv;
            }
            return new String[]{c.getHeaderField("Location"), app};
        } finally {
            c.disconnect();
        }
    }

    /** Back closes the app switcher first, then traverses history or leaves the activity. */
    void back(Runnable atStart) {
        if (web == null || pageUrl == null || !isLocal(Uri.parse(pageUrl))) {
            backInHistory(atStart);
            return;
        }
        web.evaluateJavascript("(() => { const sheet = document.querySelector('sol-sheet[data-sol-switcher] dialog[open]'); "
                + "if (!sheet) return false; sheet.close(); return true; })()", handled -> {
            if (!act.isFinishing() && !act.isDestroyed() && !"true".equals(handled)) backInHistory(atStart);
        });
    }

    private void backInHistory(Runnable atStart) {
        if (web != null && web.canGoBack()) web.goBack();
        else atStart.run();
    }

    private boolean capturing;
    private int navigation;
    private boolean prompting;

    void revoke() {
        recCtx = null;
        finishMicrophone(false);
        if (capturing && web != null) web.reload();
        capturing = false;
    }

    private boolean current(String id, int epoch, int page) {
        return web != null && web.isShown()
                && !act.isFinishing() && !act.isDestroyed() && DeviceAccess.current(id, web.getUrl(), NodeService.PORT, epoch, ClientAccess.generation(), page, navigation);
    }

    private void consent(String feature, String action, boolean privateRecorder, Runnable yes, Runnable no) {
        String id = DeviceAccess.app(pageUrl, NodeService.PORT);
        int epoch = ClientAccess.generation(), page = navigation;
        if (prompting || !current(id, epoch, page)) { no.run(); return; }
        prompting = true;
        Runnable deny = () -> { prompting = false; no.run(); };
        new Thread(() -> {
            boolean ok = ClientAccess.declared(act, id, feature, privateRecorder);
            act.runOnUiThread(() -> {
                if (!ok || !current(id, epoch, page)) { deny.run(); return; }
                new android.app.AlertDialog.Builder(act).setTitle("Allow " + id + " on this device?")
                        .setMessage(action).setNegativeButton("Deny", (d, w) -> deny.run())
                        .setOnCancelListener(d -> deny.run())
                        .setPositiveButton("Allow once", (d, w) -> {
                            prompting = false;
                            if (!current(id, epoch, page)) { no.run(); return; }
                            // Removal or a declaration change while the dialog was open cancels the request.
                            new Thread(() -> {
                                boolean present = ClientAccess.declared(act, id, feature, privateRecorder);
                                act.runOnUiThread(() -> {
                                    if (present && current(id, epoch, page)) yes.run(); else no.run();
                                });
                            }, "sol-confirm").start();
                        }).show();
            });
        }, "sol-local-consent").start();
    }

    private boolean canRecord(PermissionRequest request) {
        return web != null && !act.isFinishing() && !act.isDestroyed() && web.isShown()
                && request.getOrigin() != null && DeviceAccess.microphone(web.getUrl(),
                request.getOrigin().toString(), NodeService.PORT, request.getResources(),
                PermissionRequest.RESOURCE_AUDIO_CAPTURE);
    }

    private void finishMicrophone(boolean allowed) {
        PermissionRequest request = microphone;
        microphone = null;
        if (request == null) return;
        if (allowed && canRecord(request)) {
            capturing = true;
            request.grant(new String[]{PermissionRequest.RESOURCE_AUDIO_CAPTURE});
        } else {
            request.deny();
        }
    }

    /** Activities forward Android permission results here. */
    void permissionsResult(int req, int[] grants) {
        if (req == REQ_PHOTOS) {
            choosePhotoAlbum();
            photoChanged();
            return;
        }
        boolean ok = grants.length > 0;
        for (int g : grants) ok &= g == android.content.pm.PackageManager.PERMISSION_GRANTED;
        if (req == REQ_MIC) {
            microphonePrompt = false;
            finishMicrophone(ok);
            return;
        }
        if (req == REQ_REC) {
            String ctx = recCtx;
            recCtx = null;
            if (ctx == null) return;
            // Only the microphone is needed; refused notifications just hide the Stop button there.
            boolean mic = act.checkSelfPermission(android.Manifest.permission.RECORD_AUDIO) == android.content.pm.PackageManager.PERMISSION_GRANTED;
            if (!mic) { recEvent("sol-recorder", "{\"phase\":\"idle\",\"error\":\"denied\"}"); return; }
            recStart(recBitrate, ctx);
            return;
        }
        if (req == REQ_WIFI_DIRECT) {
            if (ok) setWifiDirect(true);
            else wifiDirectChanged(false, "the Nearby devices permission was refused");
            return;
        }
        if (req == REQ_BLE) {
            if (ok) setBle(true);
            else bleChanged(false, "the Bluetooth permission was refused");
            return;
        }
        if (req != REQ_CALENDAR) return;
        if (ok) setCalendarSync(true);
        else calendarSyncChanged(false);
    }

    /**
     * Turns calendar sync on (asking for the calendar permissions first when needed) or off, then
     * tells the page with a "sol-calendar-sync" event (detail.on) on window.
     */
    void setCalendarSync(boolean on) {
        if (on && !CalendarSync.permitted(act)) {
            act.requestPermissions(CalendarSync.PERMISSIONS, REQ_CALENDAR);
            return;
        }
        android.content.Context app = act.getApplicationContext();
        new Thread(() -> {
            boolean now;
            if (on) now = CalendarSync.enable(app);
            else { CalendarSync.disable(app); now = false; }
            act.runOnUiThread(() -> calendarSyncChanged(now));
        }, "sol-calendar-switch").start();
    }

    /**
     * The Solnet system routing switch: on asks for the VPN consent first (once), then starts
     * SolnetVpn, which hands the interface to the node; off stops it, which turns system routing
     * off in the node (closing the interface). The outcome is a "sol-solnet-vpn" event.
     */
    void setSolnetVpn(boolean on) {
        SolnetVpn.listener = this::solnetVpnChanged;
        android.content.Context app = act.getApplicationContext();
        if (!on) {
            app.startService(new Intent(app, SolnetVpn.class).setAction(SolnetVpn.ACTION_STOP));
            return;
        }
        Intent consent = android.net.VpnService.prepare(act);
        if (consent != null) {
            act.startActivityForResult(consent, REQ_VPN);
            return;
        }
        app.startService(new Intent(app, SolnetVpn.class).setAction(SolnetVpn.ACTION_START));
    }

    // Only the shell can provide local exit consent. Never forward arbitrary action arguments.
    private void confirmAnchor(String request, int generation) {
        android.content.Context app = act.getApplicationContext();
        boolean on = request.startsWith("on:");
        String id = on ? request.substring(3) : "";
        new Thread(() -> {
            String label = "";
            if (on) {
                String[] list = NodeService.cli2(app,"do","sol.devices.list","--json");
                try {
                    org.json.JSONArray devices = new org.json.JSONArray(list[1]);
                    for (int i=0; i<devices.length(); i++) {
                        org.json.JSONObject device = devices.getJSONObject(i);
                        if (id.equals(device.optString("id")) && device.optBoolean("anchor")
                                && device.optBoolean("online") && !device.optBoolean("this"))
                            label = device.getString("name");
                    }
                } catch (org.json.JSONException ignored) { }
                if (!"0".equals(list[0]) || label.isEmpty()) {
                    solnetVpnChanged(false,"Anchor is unavailable");
                    return;
                }
            }
            String name = label;
            act.runOnUiThread(() -> {
                if (web==null || navigation!=generation || !AnchorRequest.devices(HOME,web.getUrl())) return;
                new android.app.AlertDialog.Builder(act)
                    .setTitle(on ? "Route internet through " + name + "?" : "Turn off Internet via Anchor?")
                    .setMessage(on ? "Other apps’ public IPv4, IPv6 and DNS will go through " + name + " (" + id.substring(0, 8) + "). "
                        + "Only private subnets explicitly shared by its owner are included. "
                        + "If it disconnects, traffic is blocked while Sol’s VPN is running. Sol itself uses the underlying network. Android can stop the VPN."
                        : "Apps will use this network directly again.")
                    .setNegativeButton("Cancel",null)
                    .setPositiveButton(on ? "Route through Anchor" : "Turn off",(dialog,which) -> {
                        if (web==null || navigation!=generation || !AnchorRequest.devices(HOME,web.getUrl())) return;
                        // Preparing an already authorized VPN can displace another VPN.
                        // A canceled confirmation must never have that side effect.
                        if (on && android.net.VpnService.prepare(act)!=null) {
                            solnetVpnChanged(false,"Allow Sol’s VPN using System routing first.");
                            return;
                        }
                        new Thread(() -> {
                            String[] result = on
                                ? NodeService.cli2(app,"do","sol.solnet.exit","--operation","on","--device",id,"--json")
                                : NodeService.cli2(app,"do","sol.solnet.exit","--operation","off","--json");
                            solnetVpnChanged(on,"0".equals(result[0]) ? "" : AnchorRequest.error(result[1]));
                        }, "anchor-route").start();
                    }).show();
            });
        },"anchor-consent").start();
    }

    /** Tells the page how the Solnet VPN switch went. */
    void solnetVpnChanged(boolean on, String error) {
        act.runOnUiThread(() -> {
            if (web == null) return;
            String u = web.getUrl();
            if (u == null || !isLocal(Uri.parse(u))) return;
            web.evaluateJavascript("window.dispatchEvent(new CustomEvent('sol-solnet-vpn',{detail:{on:" + on
                    + ",error:" + org.json.JSONObject.quote(error == null ? "" : error) + "}}))", null);
        });
    }

    /**
     * The Wi-Fi Direct switch: on asks for the permission it needs first (Nearby devices on
     * Android 13+, location below), then runs `sol do sol.nearby --wifi_direct on|off`; the
     * outcome arrives as a "sol-wifi-direct" event on window (detail.on, detail.error).
     */
    void setWifiDirect(boolean on) {
        if (on && !WifiDirect.permitted(act)) {
            act.requestPermissions(new String[]{WifiDirect.PERMISSION}, REQ_WIFI_DIRECT);
            return;
        }
        if (on) WifiDirect.permissionGiven(act);
        android.content.Context app = act.getApplicationContext();
        new Thread(() -> {
            String[] r = NodeService.cli2(app, "do", "sol.nearby", "--wifi_direct", on ? "on" : "off", "--json");
            boolean ok = r[0].equals("0");
            act.runOnUiThread(() -> wifiDirectChanged(ok ? on : WifiDirect.wanted(app), ok ? "" : r[1]));
        }, "sol-wifi-direct-switch").start();
    }

    /**
     * The Bluetooth LE switch: on asks for the permissions it needs first (Nearby devices on
     * Android 12+, location below), then runs `sol do sol.nearby --ble on|off`; the outcome
     * arrives as a "sol-ble" event on window (detail.on, detail.error).
     */
    void setBle(boolean on) {
        if (on && !Ble.permitted(act)) {
            act.requestPermissions(Ble.PERMISSIONS, REQ_BLE);
            return;
        }
        if (on) Ble.permissionGiven(act);
        android.content.Context app = act.getApplicationContext();
        new Thread(() -> {
            String[] r = NodeService.cli2(app, "do", "sol.nearby", "--ble", on ? "on" : "off", "--json");
            boolean ok = r[0].equals("0");
            act.runOnUiThread(() -> bleChanged(ok ? on : Ble.wanted(app), ok ? "" : r[1]));
        }, "sol-ble-switch").start();
    }

    private void bleChanged(boolean on, String error) {
        if (web == null) return;
        String u = web.getUrl();
        if (u == null || !isLocal(Uri.parse(u))) return;
        web.evaluateJavascript("window.dispatchEvent(new CustomEvent('sol-ble',{detail:{on:" + on
                + ",error:" + org.json.JSONObject.quote(error == null ? "" : error) + "}}))", null);
    }

    private void wifiDirectChanged(boolean on, String error) {
        if (web == null) return;
        String u = web.getUrl();
        if (u == null || !isLocal(Uri.parse(u))) return;
        web.evaluateJavascript("window.dispatchEvent(new CustomEvent('sol-wifi-direct',{detail:{on:" + on
                + ",error:" + org.json.JSONObject.quote(error == null ? "" : error) + "}}))", null);
    }

    private void calendarSyncChanged(boolean on) {
        if (web == null) return;
        String u = web.getUrl();
        if (u == null || !isLocal(Uri.parse(u))) return;
        web.evaluateJavascript("window.dispatchEvent(new CustomEvent('sol-calendar-sync',{detail:{on:" + on + "}}))", null);
    }

    /** Hands a file picker's result to the page that asked. */
    void activityResult(int req, int res, Intent data) {
        if (req == REQ_VPN) {
            if (res == android.app.Activity.RESULT_OK) setSolnetVpn(true);
            else solnetVpnChanged(false, "the VPN permission was not given");
            return;
        }
        if (req == REQ_FILE && chooser != null) {
            chooser.onReceiveValue(chosenFiles(res, data));
            chooser = null;
        }
    }

    /**
     * The files a picker returned. Several files come back as ClipData, which the platform's
     * FileChooserParams.parseResult ignores (it reads only getData()), so an <input multiple>
     * received one file or none.
     */
    static Uri[] chosenFiles(int res, Intent data) {
        if (res != Activity.RESULT_OK || data == null) return null;
        android.content.ClipData clip = data.getClipData();
        if (clip != null && clip.getItemCount() > 0) {
            java.util.ArrayList<Uri> out = new java.util.ArrayList<>();
            for (int i = 0; i < clip.getItemCount(); i++) {
                Uri u = clip.getItemAt(i).getUri();
                if (u != null) out.add(u);
            }
            if (!out.isEmpty()) return out.toArray(new Uri[0]);
        }
        Uri one = data.getData();
        return one != null ? new Uri[] { one } : null;
    }

    static String versionName(android.content.Context c) {
        try {
            String v = c.getPackageManager().getPackageInfo(c.getPackageName(), 0).versionName;
            return v == null ? "0" : v;
        } catch (android.content.pm.PackageManager.NameNotFoundException e) {
            return "0";
        }
    }

    // ---- the page's bridge ----

    /**
     * window.SolAndroid: what a Sol page may ask of the shell. Every method answers only while the
     * top-level page is a local Sol origin (the launcher or an app on *.localhost:7777); the
     * WebView never shows other sites itself, but an embedded frame could call it.
     */
    private final class Bridge {
        /** Home or an app installed here: never a contact's page or another device's site. */
        private boolean local() { return PagePolicy.own(pageUrl, NodeService.PORT); }

        /** Sol Home: what changes the phone or the node is its alone. */
        private boolean home() { return PagePolicy.home(pageUrl, NodeService.PORT); }

        private boolean calendar() { return PagePolicy.homeOr("calendar", pageUrl, NodeService.PORT); }

        /** True inside the Android app: the page can hide what makes no sense here (Sign out). */
        @android.webkit.JavascriptInterface
        public boolean isApp() { return local(); }

        private boolean photos() {
            return appUrl("photos").equals(pageUrl) && PhotoJob.builtin(act);
        }

        @android.webkit.JavascriptInterface
        public String photoStatus() { return photos() ? PhotoJob.status(act) : "{}"; }

        @android.webkit.JavascriptInterface
        public void photoChoose(boolean wifi) {
            if (!photos()) return;
            act.runOnUiThread(() -> {
                if (!appUrl("photos").equals(pageUrl)) return;
                photoEpoch = ClientAccess.generation();
                photoPage = navigation;
                photoWifi = wifi;
                if ((PhotoMedia.access(act) & 3) == 3 && PhotoMedia.originals(act))
                    choosePhotoAlbum();
                else act.requestPermissions(PhotoMedia.permissions(),REQ_PHOTOS);
            });
        }

        @android.webkit.JavascriptInterface
        public void photoOff() { if (photos()) PhotoJob.off(act); }

        @android.webkit.JavascriptInterface
        public void photoWifi(boolean wifi) {
            if (!photos()) return;
            PhotoJob.prefs(act).edit().putBoolean("wifi", wifi).apply();
            PhotoJob.schedule(act);
        }

        // ---- Notes' recorder (NotesRecorder): only the Notes page may use any of these ----

        private boolean notes() { return NotesAudio.page(pageUrl, NodeService.PORT); }

        /** True when Notes can record with the native recorder (it keeps going with the screen off). */
        @android.webkit.JavascriptInterface
        public boolean recAvailable() { return notes(); }

        /**
         * Notes' Record button: starts a take at bitrate (128000 or 256000; anything else is 128000),
         * asking for the microphone first if needed. ctx is Notes' own note of where the take goes
         * (at most 4 KB), given back in the state. Answers at once whether the request was taken;
         * the outcome is a "sol-recorder" event (detail: the state, or {phase: idle, error}).
         */
        @android.webkit.JavascriptInterface
        public boolean recStart(int bitrate, String ctx) {
            if (!notes() || ctx == null || ctx.length() > 4096) return false;
            act.runOnUiThread(() -> consent("microphone", "Record a voice memo, including while the screen is off", true,
                    () -> SolWeb.this.recStart(bitrate, ctx),
                    () -> recEvent("sol-recorder", "{\"phase\":\"idle\",\"error\":\"denied\"}")));
            return true;
        }

        /** The microphone level of the take that is recording, 0..1 (for the live waveform), else 0. */
        @android.webkit.JavascriptInterface
        public double recLevel() { return notes() ? NotesRecorder.level() : 0; }

        /** Stops the take that is recording; it waits on the phone until Notes saves or discards it. */
        @android.webkit.JavascriptInterface
        public boolean recStop() { return notes() && NotesRecorder.stop(); }

        /** Throws away take id (recording or finished). */
        @android.webkit.JavascriptInterface
        public boolean recDiscard(String id) { return notes() && NotesRecorder.discard(act, id); }

        /** Notes has saved take id: the phone's copy goes. */
        @android.webkit.JavascriptInterface
        public boolean recAccept(String id) { return notes() && RecFiles.validId(id) && NotesRecorder.accept(act, id); }

        /** The recorder's state as JSON (a cut-off take is repaired and offered here first). */
        @android.webkit.JavascriptInterface
        public String recState() { return notes() ? NotesRecorder.state(act) : "{\"phase\":\"none\"}"; }

        /** Take id's loudness as n bars between 0 and 1 (JSON array), for its waveform. */
        @android.webkit.JavascriptInterface
        public String recBars(String id, int n) { return notes() && RecFiles.validId(id) ? NotesRecorder.bars(act, id, n) : "[]"; }

        /**
         * Uploads finished take id to Notes' blob store under name, streamed from the file. The
         * outcome is a "sol-recorder-upload" event (detail: {id, hash, size} or {id, error}).
         */
        @android.webkit.JavascriptInterface
        public boolean recUpload(String id, String name) {
            if (!notes() || !RecFiles.validId(id) || name == null || name.length() > 255) return false;
            String cookie = CookieManager.getInstance().getCookie("http://notes." + ORIGIN_SUFFIX + ":" + NodeService.PORT + "/");
            return NotesRecorder.upload(act, id, name, cookie, json -> act.runOnUiThread(() -> recEvent("sol-recorder-upload", json)));
        }

        /** Whether Sol may show notifications (else the recording's Stop button shows only in Notes). */
        @android.webkit.JavascriptInterface
        public boolean recNotifications() {
            return notes() && act.getSystemService(android.app.NotificationManager.class).areNotificationsEnabled();
        }

        /** The Notes page saying whether it is on screen (so a take stopped elsewhere is announced). */
        @android.webkit.JavascriptInterface
        public void recVisible(boolean on) { notesVisible = notes() && on; }

        /**
         * Opens a file of this node in the system viewer (a PDF reader, a video player): fetched
         * once into the app cache and handed over as a read-only content:// URI. url may be
         * relative to the page; it must resolve to a local Sol origin. mime and name may be empty.
         */
        @android.webkit.JavascriptInterface
        public boolean open(String url, String mime, String name) {
            String page = pageUrl;
            if (!local() || url == null) return false;
            Uri u;
            try { u = Uri.parse(new java.net.URL(new URL(page), url).toString()); }
            catch (java.net.MalformedURLException e) { return false; }
            if (!PagePolicy.sameOrigin(page, u.toString(), NodeService.PORT)) return false;
            act.runOnUiThread(() -> openNative(u.toString(), mime, name));
            return true;
        }

        /**
         * Files only: "Share to another app…". Fetches the one file url names (a same-origin
         * /raw?path=… URL of the Files app, see {@link SharePolicy#request}) into bounded app
         * cache and, once it is all there, opens the system chooser on a read-only content://
         * URI with a temporary read grant for that file alone. Answers at once whether the request
         * was taken (false: not the Files page, or not a URL it may ask for); progress and the
         * outcome arrive as "sol-share-app" events on window (detail.state: fetching, ready or
         * error, with done/total bytes or message). mime and name come from files.share_app.
         */
        @android.webkit.JavascriptInterface
        public boolean shareFile(String url, String mime, String name) {
            // Compatibility for the original Files client. New callers use the frame-aware SDK.
            return "files".equals(DeviceAccess.app(pageUrl, NodeService.PORT)) && requestShare("files", url, mime, name);
        }

        /**
         * Settings, "Remove Sol from this phone": after a native confirmation, erases the node's
         * data and SolDrive and returns to the welcome screen (Start new, Add to my Sol, Restore).
         */
        @android.webkit.JavascriptInterface
        public void reset() {
            Runnable r = onReset;
            if (home() && r != null) act.runOnUiThread(r);
        }

        /**
         * Puts an app of this node on the home screen: Android asks the person to confirm, then
         * the icon (named after the app, with its icon) opens the app full screen in its own task
         * (AppActivity). appId is the app's id (files), name its display name. False when refused
         * (not a local page, a bad id, or a launcher without pinned shortcuts).
         */
        /**
         * The "Show in phone's calendar apps" switch: true turns calendar sync on (Android asks for
         * the calendar permissions first, once), false turns it off and removes Sol's calendars
         * from the phone. Answers at once whether the request was taken; the outcome arrives as a
         * "sol-calendar-sync" event on window with detail.on.
         */
        @android.webkit.JavascriptInterface
        public boolean calendarSync(boolean on) {
            if (!calendar()) return false;
            act.runOnUiThread(() -> setCalendarSync(on));
            return true;
        }

        /**
         * The Wi-Fi Direct switch (nearby without any network, phone to phone): true asks for
         * the Nearby devices permission first, then turns it on; false turns it off. Answers at
         * once whether the request was taken; the outcome is a "sol-wifi-direct" event on window
         * (detail.on, detail.error).
         */
        /**
         * The Solnet "System routing" switch: true asks Android for the VPN permission once, then
         * starts the VPN (only my /48, the node's .sol resolver) and hands it to the node; false
         * turns it off. Answers at once whether the request was taken; the outcome is a
         * "sol-solnet-vpn" event on window (detail.on, detail.error).
         */
        @android.webkit.JavascriptInterface
        public boolean refreshUpdateVersions() {
            return home() && UpdateInstaller.snapshot(act);
        }

        @android.webkit.JavascriptInterface
        public boolean installUpdate(String id, String hash) {
            if (!home() || id == null || !id.matches("[a-z][a-z0-9-]{1,31}")
                    || hash == null || !hash.matches("[0-9a-f]{64}")) return false;
            new Thread(() -> UpdateInstaller.open(act, id, hash), "verified-install").start();
            return true;
        }

        @android.webkit.JavascriptInterface
        public boolean solnetVpn(boolean on) {
            if (!home()) return false;
            act.runOnUiThread(() -> setSolnetVpn(on));
            return true;
        }

        @android.webkit.JavascriptInterface
        public boolean wifiDirect(boolean on) {
            if (!home()) return false;
            act.runOnUiThread(() -> setWifiDirect(on));
            return true;
        }

        /** Whether Wi-Fi Direct is switched on (config.json; state: `sol do sol.nearby`). */
        @android.webkit.JavascriptInterface
        public boolean wifiDirectEnabled() { return home() && WifiDirect.wanted(act); }

        /** Whether the Nearby devices permission Wi-Fi Direct needs is granted. */
        @android.webkit.JavascriptInterface
        public boolean wifiDirectPermitted() { return home() && WifiDirect.permitted(act); }

        /**
         * The Bluetooth LE switch (find nearby devices with Wi-Fi off; small syncs with no network
         * at all): true asks for the Bluetooth permissions first, then turns it on; false turns it
         * off. Answers at once whether the request was taken; the outcome is a "sol-ble" event on
         * window (detail.on, detail.error).
         */
        @android.webkit.JavascriptInterface
        public boolean ble(boolean on) {
            if (!home()) return false;
            act.runOnUiThread(() -> setBle(on));
            return true;
        }

        /** Whether Bluetooth LE is switched on (config.json; state: `sol do sol.nearby`). */
        @android.webkit.JavascriptInterface
        public boolean bleEnabled() { return home() && Ble.wanted(act); }

        /** Whether the permissions Bluetooth LE needs are granted. */
        @android.webkit.JavascriptInterface
        public boolean blePermitted() { return home() && Ble.permitted(act); }

        /** Whether Sol's calendars are in the phone's calendar apps now. */
        @android.webkit.JavascriptInterface
        public boolean calendarSyncEnabled() { return calendar() && CalendarSync.wanted(act); }

        /**
         * Opens an Android app connected to Sol (the Apps grid's tile for an external app). The
         * page names it by its Sol app id only; the package comes from the node's own app list
         * (`sol apps --json`), never from the page, so a page can launch only apps the person
         * connected. Answers at once whether the request was taken; failures show a toast.
         */
        @android.webkit.JavascriptInterface
        public boolean openApp(String appId) {
            if (!local() || !Shortcuts.validId(appId)) return false;
            new Thread(() -> launchExternal(appId, null), "sol-open-app").start();
            return true;
        }

        /**
         * openApp at a person: the app gets their Sol person id as the string extra "peer"
         * (Raychat opens that conversation). Only the id travels, checked for its shape.
         */
        @android.webkit.JavascriptInterface
        public boolean openAppFor(String appId, String personId) {
            if (!local() || !Shortcuts.validId(appId) || !validPerson(personId)) return false;
            new Thread(() -> launchExternal(appId, personId), "sol-open-app").start();
            return true;
        }

        @android.webkit.JavascriptInterface
        public void lightBars(boolean status, boolean nav) {
            String source = pageUrl;
            if (!PagePolicy.own(source, NodeService.PORT)) return;
            act.runOnUiThread(() -> {
                if (web == null || !source.equals(web.getUrl())) return;
                lightStatus = status;
                lightNavigation = nav;
                barIcons();
            });
        }

        @android.webkit.JavascriptInterface
        public String takeShortcut() {
            return home() ? shortcut.getAndSet(null) : null;
        }

        @android.webkit.JavascriptInterface
        public boolean isInstalledApp(String pkg, String cert) {
            return home() && Shortcuts.installed(act, pkg, cert);
        }

        @android.webkit.JavascriptInterface
        public String packageIcon(String id, String pkg, String cert) {
            return home() ? Shortcuts.homeIcon(act, id, pkg, cert) : null;
        }

        @android.webkit.JavascriptInterface
        public boolean shortcutPinned(String id, String host) {
            if (!home() || !Shortcuts.validId(id) || host == null) return false;
            return Shortcuts.pinned(act, id, host.isEmpty() ? null : host);
        }

        @android.webkit.JavascriptInterface
        public void setHostedIcon(String id, String host, String png) {
            if (home()) Shortcuts.setHostedIcon(act, id, host, png);
        }

        @android.webkit.JavascriptInterface
        public void syncHostedShortcuts(String rows) {
            if (home()) Shortcuts.syncHosted(act, rows);
        }

        @android.webkit.JavascriptInterface
        public boolean pinHostedApp(String appId, String hostKey, String label) {
            if (!home() || !Shortcuts.validId(appId) || !Shortcuts.validHostKey(hostKey)) return false;
            return Shortcuts.pinHosted(act, appId, hostKey);
        }

        @android.webkit.JavascriptInterface
        public void revokeDeviceAccess() {
            act.runOnUiThread(() -> {
                if (web != null && web.getUrl() != null && web.getUrl().startsWith(HOME)) ClientAccess.revoke(act);
            });
        }

        @android.webkit.JavascriptInterface
        public void editShortcuts() {
            act.runOnUiThread(() -> {
                if (web != null && web.getUrl() != null && web.getUrl().startsWith(HOME)) Shortcuts.edit(act);
            });
        }

        @android.webkit.JavascriptInterface
        public boolean addToHomeScreen(String appId, String name) {
            if (!home() || !Shortcuts.validId(appId) || Shortcuts.appName(act, appId) == null) return false;
            return Shortcuts.pin(act, appId, null);
        }
    }

    // ---- connected apps ----

    /** A Sol person id as apps get it: lowercase base32 (identity.ID), bounded. */
    static boolean validPerson(String id) {
        return id != null && id.matches("[a-z2-7]{16,128}");
    }

    /**
     * Launches external app appId: its package from the node's app list, then its launcher
     * activity, with peer (a person id) as the "peer" extra when given.
     */
    private void launchExternal(String appId, String peer) {
        String pkg = null;
        String[] r = NodeService.cli(act, "apps", "--json");
        if ("0".equals(r[0])) {
            try {
                org.json.JSONArray apps = new org.json.JSONArray(r[1]);
                for (int i = 0; i < apps.length(); i++) {
                    org.json.JSONObject a = apps.getJSONObject(i);
                    if (appId.equals(a.optString("id")) && a.optBoolean("external") && !a.optString("package").isEmpty()) {
                        if (Shortcuts.matchesPackage(act, a.optString("package"), a.optString("cert")))
                            pkg = a.optString("package");
                    }
                }
            } catch (org.json.JSONException ignored) { }
        }
        final String p = pkg;
        act.runOnUiThread(() -> {
            Intent in = p == null ? null : act.getPackageManager().getLaunchIntentForPackage(p);
            if (in == null) {
                Toast.makeText(act, p == null ? "That app is not connected to Sol" : "That app is not installed on this phone", Toast.LENGTH_LONG).show();
                return;
            }
            if (peer != null) in.putExtra("peer", peer).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP);
            try { act.startActivity(in.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)); }
            catch (android.content.ActivityNotFoundException e) {
                Toast.makeText(act, "That app is not installed on this phone", Toast.LENGTH_LONG).show();
            }
        });
    }

    // ---- downloads ----

    /** Fetches a file from the node and saves it into Downloads. Done here, not by DownloadManager,
     *  because the node only answers on loopback and DownloadManager cannot resolve *.localhost. */
    private void download(String url, String disposition, String mime) {
        Uri u = Uri.parse(url);
        if (!isLocal(u)) return;
        String cookie = CookieManager.getInstance().getCookie(url);
        String name = fileName(url, disposition, mime);
        new Thread(() -> {
            try {
                HttpURLConnection c = (HttpURLConnection) new URL("http://127.0.0.1:" + NodeService.PORT
                        + u.getEncodedPath() + (u.getEncodedQuery() != null ? "?" + u.getEncodedQuery() : "")).openConnection();
                c.setRequestProperty("Host", u.getHost() + ":" + NodeService.PORT);
                if (cookie != null) c.setRequestProperty("Cookie", cookie);
                try (InputStream in = c.getInputStream(); OutputStream out = openDownload(name, mime)) {
                    in.transferTo(out);
                }
                act.runOnUiThread(() -> Toast.makeText(act, "Saved " + name + " to Downloads", Toast.LENGTH_SHORT).show());
            } catch (Exception e) {
                act.runOnUiThread(() -> Toast.makeText(act, "Download failed", Toast.LENGTH_SHORT).show());
            }
        }, "sol-download").start();
    }

    /**
     * Whether the WebView's download is one the user asked to save: Files marks those with
     * download=1 (and the node then sends Content-Disposition: attachment). Anything else reached
     * the download listener only because the WebView cannot render it inline (a PDF preview).
     */
    static boolean explicitDownload(String url, String disposition) {
        Uri u = Uri.parse(url);
        if ("1".equals(u.getQueryParameter("download"))) return true;
        return disposition != null && disposition.trim().toLowerCase(java.util.Locale.ROOT).startsWith("attachment");
    }

    /** The last native open per URL, so a preview that fires several times opens once. */
    private final java.util.Map<String, Long> recentOpens = new java.util.HashMap<>();

    /**
     * Opens a file of the node in the system viewer instead of saving it to Downloads: fetched
     * into cacheDir/open/ (reused when the URL, length and ETag match) and handed over by
     * OpenProvider as a read-only content:// URI. The same URL within 4 seconds opens once.
     */
    private void openNative(String url, String mime, String name) {
        Uri u = Uri.parse(url);
        if (!isLocal(u)) return;
        String page = pageUrl;
        long now = System.currentTimeMillis();
        Long last = recentOpens.get(url);
        if (last != null && now - last < 4000) return;
        recentOpens.put(url, now);
        String cookie = CookieManager.getInstance().getCookie(url);
        new Thread(() -> {
            try {
                HttpURLConnection c = (HttpURLConnection) new URL("http://127.0.0.1:" + NodeService.PORT
                        + u.getEncodedPath() + (u.getEncodedQuery() != null ? "?" + u.getEncodedQuery() : "")).openConnection();
                c.setRequestProperty("Host", u.getHost() + ":" + NodeService.PORT);
                if (cookie != null) c.setRequestProperty("Cookie", cookie);
                File f;
                String type;
                try {
                    if (c.getResponseCode() != 200) throw new java.io.IOException("status " + c.getResponseCode());
                    type = mime != null && !mime.isEmpty() && !mime.startsWith("application/octet-stream") ? mime
                            : c.getContentType() != null ? c.getContentType().split(";")[0].trim() : "application/octet-stream";
                    String n = name != null && !name.isEmpty() ? sanitize(name)
                            : fileName(url, c.getHeaderField("Content-Disposition"), type);
                    if (!PagePolicy.view(page, url, type, n, NodeService.PORT)) throw new java.io.IOException("not for this page");
                    String key = OpenProvider.key(url + "|" + c.getContentLengthLong() + "|" + c.getHeaderField("ETag")
                            + "|" + c.getHeaderField("Last-Modified"));
                    f = OpenProvider.file(act, key, n);
                    if (!f.exists() || (c.getContentLengthLong() >= 0 && f.length() != c.getContentLengthLong())) {
                        OpenProvider.prune(act);
                        f.getParentFile().mkdirs();
                        File tmp = new File(f.getPath() + ".part");
                        try (InputStream in = c.getInputStream(); OutputStream out = new FileOutputStream(tmp)) {
                            in.transferTo(out);
                        }
                        if (!tmp.renameTo(f)) throw new java.io.IOException("cannot store");
                    }
                    f.setLastModified(System.currentTimeMillis()); // kept by prune while in use
                    f.getParentFile().setLastModified(System.currentTimeMillis());
                } finally {
                    c.disconnect();
                }
                Uri content = OpenProvider.uri(f);
                act.runOnUiThread(() -> {
                    Intent v = new Intent(Intent.ACTION_VIEW).setDataAndType(content, type)
                            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
                    try { act.startActivity(v); }
                    catch (android.content.ActivityNotFoundException e) {
                        Toast.makeText(act, "No app on this phone can open this file", Toast.LENGTH_LONG).show();
                    }
                });
            } catch (Exception e) {
                act.runOnUiThread(() -> Toast.makeText(act, "Could not open the file", Toast.LENGTH_SHORT).show());
            }
        }, "sol-open").start();
    }

    private boolean requestShare(String app, String url, String mime, String name) {
        String req = SharePolicy.request(pageUrl, url, NodeService.PORT, app);
        if (req == null) return false;
        String type = SharePolicy.mime(mime), n = SharePolicy.fileName(name);
        act.runOnUiThread(() -> {
            if (web == null || !app.equals(DeviceAccess.app(web.getUrl(), NodeService.PORT))) return;
            consent("share-file", "Share " + n + " via the Android chooser?\n" + req, false,
                    () -> shareNative(app, req, type, n),
                    () -> shareEvent("error", 0, 0, "Sharing denied."));
        });
        return true;
    }

    private final java.util.concurrent.atomic.AtomicBoolean sharing = new java.util.concurrent.atomic.AtomicBoolean();

    /** Tells the Files page how "Share to another app…" is going (see Bridge.shareFile). */
    private void shareEvent(String state, long done, long total, String message) {
        act.runOnUiThread(() -> {
            if (web == null) return;
            String u = web.getUrl();
            if (u == null || !isLocal(Uri.parse(u))) return;
            web.evaluateJavascript("window.dispatchEvent(new CustomEvent('sol-share-app',{detail:{state:"
                    + org.json.JSONObject.quote(state) + ",done:" + done + ",total:" + total
                    + ",message:" + org.json.JSONObject.quote(message == null ? "" : message) + "}}))", null);
        });
    }

    /**
     * Fetches one file of the Files app into cacheDir/share/ (one copy at a time, at most
     * SharePolicy.MAX_BYTES), then, and only then, opens the chooser on it. req is a vetted
     * /raw path and query (SharePolicy.request). Nothing is opened on any failure.
     */
    private void shareNative(String app, String req, String type, String name) {
        int epoch = ClientAccess.generation(), page = navigation;
        String host = app + ".localhost";
        if (!sharing.compareAndSet(false, true)) { shareEvent("error", 0, 0, "Already preparing a file. Wait for it to finish."); return; }
        String cookie = CookieManager.getInstance().getCookie("http://" + host + ":" + NodeService.PORT + "/");
        new Thread(() -> {
            File tmp = null;
            File dir = null;
            try {
                HttpURLConnection c = (HttpURLConnection) new URL("http://127.0.0.1:" + NodeService.PORT + req).openConnection();
                c.setInstanceFollowRedirects(false);
                c.setRequestProperty("Host", host + ":" + NodeService.PORT);
                if (cookie != null) c.setRequestProperty("Cookie", cookie);
                c.setConnectTimeout(10000);
                c.setReadTimeout(60000);
                File f;
                try {
                    int status;
                    try { status = c.getResponseCode(); } catch (java.io.IOException e) { status = 0; }
                    if (status != 200) { shareEvent("error", 0, 0, SharePolicy.failure(status)); return; }
                    long total = c.getContentLengthLong();
                    if (!SharePolicy.fits(total)) { shareEvent("error", 0, total, "This file is too large to share (the limit is " + (SharePolicy.MAX_BYTES >> 20) + " MB)."); return; }
                    ShareProvider.prune(act, null); // one shared copy at a time
                    dir = new File(ShareProvider.dir(act), Long.toHexString(System.nanoTime()));
                    if (!dir.mkdirs()) throw new java.io.IOException("cannot store");
                    f = new File(dir, name);
                    tmp = new File(dir, name + ".part");
                    long done = 0, last = 0;
                    byte[] buf = new byte[64 * 1024];
                    shareEvent("fetching", 0, total, null);
                    try (InputStream in = c.getInputStream(); OutputStream out = new FileOutputStream(tmp)) {
                        for (int n; (n = in.read(buf)) > 0; ) {
                            done += n;
                            if (done > SharePolicy.MAX_BYTES) throw new java.io.IOException("too large");
                            out.write(buf, 0, n);
                            long now = System.currentTimeMillis();
                            if (now - last > 200) { last = now; shareEvent("fetching", done, total, null); }
                        }
                    }
                    if (total >= 0 && done != total) throw new java.io.IOException("short read");
                    if (!tmp.renameTo(f)) throw new java.io.IOException("cannot store");
                    tmp = null;
                } finally {
                    c.disconnect();
                }
                Uri content = ShareProvider.uri(f);
                Intent send = new Intent(Intent.ACTION_SEND).setType(type)
                        .putExtra(Intent.EXTRA_STREAM, content)
                        .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
                send.setClipData(android.content.ClipData.newRawUri(name, content)); // the chooser grants through the clip
                Intent chooser = Intent.createChooser(send, name).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
                act.runOnUiThread(() -> {
                    try {
                        if (!current(app, epoch, page)) { f.delete(); return; }
                        act.startActivity(chooser);
                        shareEvent("ready", 0, 0, null);
                    } catch (RuntimeException e) {
                        ShareProvider.prune(act, null);
                        shareEvent("error", 0, 0, "No app on this phone can take this file.");
                    }
                });
            } catch (Exception e) {
                if (tmp != null) tmp.delete();
                if (dir != null) dir.delete();
                shareEvent("error", 0, 0, "Could not prepare the file for sharing. Try again.");
            } finally {
                sharing.set(false);
            }
        }, "sol-share").start();
    }

    /**
     * The download's file name. Files sends only the RFC 6266 form
     * {@code filename*=UTF-8''<percent-encoded>} (it is the one that carries any name), which
     * URLUtil.guessFileName does not read: it would save every download as "raw.txt".
     */
    static String fileName(String url, String disposition, String mime) {
        if (disposition != null) {
            java.util.regex.Matcher m = java.util.regex.Pattern
                    .compile("filename\\*\\s*=\\s*UTF-8''([^;]+)", java.util.regex.Pattern.CASE_INSENSITIVE).matcher(disposition);
            if (m.find()) {
                try {
                    String n = sanitize(java.net.URLDecoder.decode(m.group(1).trim().replace("+", "%2B"), "UTF-8"));
                    if (!n.equals("shared")) return n;
                } catch (java.io.UnsupportedEncodingException | IllegalArgumentException ignored) { }
            }
        }
        return URLUtil.guessFileName(url, disposition, mime);
    }

    private OutputStream openDownload(String name, String mime) throws java.io.IOException {
        if (Build.VERSION.SDK_INT >= 29) {
            ContentValues v = new ContentValues();
            v.put(MediaStore.Downloads.DISPLAY_NAME, name);
            v.put(MediaStore.Downloads.MIME_TYPE, mime);
            v.put(MediaStore.Downloads.RELATIVE_PATH, Environment.DIRECTORY_DOWNLOADS);
            Uri row = act.getContentResolver().insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, v);
            return act.getContentResolver().openOutputStream(row);
        }
        File d = act.getExternalFilesDir(Environment.DIRECTORY_DOWNLOADS);
        d.mkdirs();
        return new FileOutputStream(new File(d, name));
    }

    /** A file name with no path parts, so a hostile sender cannot write outside its folder. */
    static String sanitize(String n) {
        n = n.replace('/', '_').replace('\\', '_');
        return n.isEmpty() || n.equals("..") || n.equals(".") ? "shared" : n;
    }
}
