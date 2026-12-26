package app.sol.review;

import android.app.Activity;
import android.app.Instrumentation;
import android.content.Context;
import android.content.Intent;
import android.os.Bundle;
import java.lang.reflect.Method;
import org.json.JSONObject;

/** Only installed in the disposable emulator, signed by its test keystore. */
public class Upgrade extends Instrumentation {
    private String digest, app, known, publicPackage;
    private boolean pin, edgeTest;
    private Activity activity;

    public void onCreate(Bundle args) {
        super.onCreate(args);
        digest = args.getString("digest");
        app = args.getString("app", "sol");
        known = args.getString("known");
        publicPackage = args.getString("publicPackage");
        pin = args.containsKey("pin");
        edgeTest = args.containsKey("edges");
        start();
    }

    private Method method(String name, String operation, Class<?>... params) throws Exception {
        Method m = activity.getClassLoader().loadClass("app.sol." + name).getDeclaredMethod(operation, params);
        m.setAccessible(true);
        return m;
    }

    private JSONObject phase(String expected) throws Exception {
        Method state = method("NotesRecorder", "state", Context.class);
        for (int i = 0; i < 40; i++) {
            JSONObject value = new JSONObject((String) state.invoke(null, activity));
            if (expected.equals(value.getString("phase"))) return value;
            Thread.sleep(250);
        }
        throw new AssertionError("Expected recorder phase " + expected);
    }

    // Render the installed launcher activity icon with Android's own mask.
    // Home uses a 256 square, a radius-16 dot and a radius-82 ring, width 12.
    private String launcherMark(Intent launch) throws Exception {
        android.graphics.drawable.Drawable icon = activity.getPackageManager().getActivityIcon(launch);
        android.graphics.Bitmap pixels = android.graphics.Bitmap.createBitmap(256, 256, android.graphics.Bitmap.Config.ARGB_8888);
        icon.setBounds(0, 0, 256, 256);
        icon.draw(new android.graphics.Canvas(pixels));
        StringBuilder preview = new StringBuilder();
        for (int y = 0; y < 256; y++) {
            if (y % 8 == 4) preview.append('\n');
            for (int x = 0; x < 256; x++) {
                double radius = Math.hypot(x - 127.5, y - 127.5);
                int color = pixels.getPixel(x, y);
                boolean gold = android.graphics.Color.red(color) > 150;
                if (x % 8 == 4 && y % 8 == 4) preview.append(gold ? '#' : '.');
                // Ignore the outer mask and antialiasing at each edge.
                if (radius > 104 || Math.abs(radius - 16) < 2 || Math.abs(radius - 76) < 2
                        || Math.abs(radius - 88) < 2) continue;
                if (gold != (radius < 16 || (radius > 76 && radius < 88)))
                    throw new AssertionError("Launcher mark at " + x + "," + y);
            }
        }
        return preview.toString();
    }

    // Exercise the same PM renderer, PNG validation and exact-host cache used
    // by ShortcutInfo on a real Android runtime. No launcher placement needed.
    private void shortcutImages(String pkg) throws Exception {
        String cert = (String) method("ConnectActivity", "certOf", android.content.pm.PackageManager.class,
                String.class).invoke(null, activity.getPackageManager(), pkg);
        Method nativeIcon = method("Shortcuts", "packageIcon", Context.class, String.class, String.class);
        if (nativeIcon.invoke(null, activity, pkg, "wrong") != null) throw new AssertionError("wrong signer");
        String png = (String) nativeIcon.invoke(null, activity, pkg, cert);
        if (png == null || png.isEmpty()) throw new AssertionError("missing package icon");
        Method save = method("Shortcuts", "savePNG", Context.class, String.class, String.class);
        Method read = method("Shortcuts", "icon", Context.class, String.class, String.class);
        String oak = "host:0123456789abcdef:reader", birch = "host:fedcba9876543210:reader";
        android.graphics.Bitmap image = android.graphics.Bitmap.createBitmap(192, 192, android.graphics.Bitmap.Config.ARGB_8888);
        save.invoke(null, activity, birch, png);
        for (int color : new int[]{0xff123456, 0xff6789ab}) {
            image.eraseColor(color);
            java.io.ByteArrayOutputStream out = new java.io.ByteArrayOutputStream();
            image.compress(android.graphics.Bitmap.CompressFormat.PNG, 100, out);
            String data = android.util.Base64.encodeToString(out.toByteArray(), android.util.Base64.NO_WRAP);
            save.invoke(null, activity, oak, data);
            save.invoke(null, activity, oak, "bad");
            android.graphics.Bitmap got = (android.graphics.Bitmap) read.invoke(null, activity, oak, "Reader");
            if (!got.sameAs(image)) throw new AssertionError("lost hosted PNG");
            if (got.sameAs((android.graphics.Bitmap) read.invoke(null, activity, birch, "Reader")))
                throw new AssertionError("mixed two hosts");
        }
        JSONObject row = new JSONObject().put("id", "reader").put("name", "Reader")
                .put("host", "0123456789abcdef").put("version", "1").put("hasIcon", true);
        android.content.SharedPreferences prefs = activity.getSharedPreferences("shortcuts", Context.MODE_PRIVATE);
        prefs.edit().putString("hosted", new org.json.JSONArray().put(row).toString()).commit();
        Method sync = method("Shortcuts", "syncHosted", Context.class, String.class);
        row.put("version", "2");
        sync.invoke(null, activity, new org.json.JSONArray().put(row).put(row).toString());
        java.io.File dir = new java.io.File(activity.getFilesDir(), "icons");
        if (new java.io.File(dir, oak + ".png").exists() || new java.io.File(dir, birch + ".png").exists())
            throw new AssertionError("stale icon after upgrade or revocation");
        java.util.List<?> choices = (java.util.List<?>)method("Shortcuts", "apps", Context.class).invoke(null, activity);
        int hosted = 0;
        for (Object choice : choices) {
            java.lang.reflect.Field field = choice.getClass().getDeclaredField("key");
            field.setAccessible(true);
            if (oak.equals(field.get(choice))) hosted++;
        }
        if (hosted != 1) throw new AssertionError("duplicate hosted shortcut");
        sync.invoke(null, activity, "[]");
    }

    // Use the disposable Launcher's real confirmation UI and Android callback.
    private void confirmPin() throws Exception {
        String host = "0123456789abcdef", key = "host:" + host + ":reader";
        JSONObject row = new JSONObject().put("id", "reader").put("name", "Reader").put("host", host);
        activity.getSharedPreferences("shortcuts", Context.MODE_PRIVATE).edit()
                .putString("hosted", new org.json.JSONArray().put(row).toString()).commit();
        Method request = method("Shortcuts", "pinHosted", Activity.class, String.class, String.class);
        Method callback = method("PinConfirmation", "callback", Context.class, String.class, int.class);
        int lookup = android.app.PendingIntent.FLAG_NO_CREATE;
        if (!Boolean.TRUE.equals(request.invoke(null, activity, "reader", host)))
            throw new AssertionError("Launcher refused pin request");
        if (callback.invoke(null, activity, key, lookup) == null) throw new AssertionError("Missing callback");
        android.content.pm.ShortcutManager sm = activity.getSystemService(android.content.pm.ShortcutManager.class);
        for (int i = 0; i < 180; i++) {
            Thread.sleep(250);
            if (callback.invoke(null, activity, key, lookup) != null) continue;
            for (android.content.pm.ShortcutInfo shortcut : sm.getPinnedShortcuts()) {
                if (key.equals(shortcut.getId()) && shortcut.isEnabled() &&
                        ("sol-app://reader/" + host).equals(shortcut.getIntent().getDataString())) {
                    Bundle out = new Bundle();
                    out.putString("pin", "confirmed exact host");
                    finish(Activity.RESULT_OK, out);
                    return;
                }
            }
        }
        throw new AssertionError("Missing Android confirmation or wrong destination");
    }

    private void take(Intent launch) throws Exception {
        // Service lifecycle only. The page capability and consent gates have independent tests.
        String mic = android.Manifest.permission.RECORD_AUDIO;
        activity.runOnUiThread(() -> activity.requestPermissions(new String[]{mic}, 4242));
        for (int i = 0; i < 120 && activity.checkSelfPermission(mic) != 0; i++) Thread.sleep(250);
        if (activity.checkSelfPermission(mic) != 0) throw new AssertionError("No OS approval");
        Thread.sleep(1000);
        Object result = method("NotesRecorder", "start", Context.class, int.class, String.class)
                .invoke(null, activity, 128000, "{}");
        if (!"".equals(result)) throw new AssertionError(result);
        String id = phase("recording").getString("id");
        runOnMainSync(() -> { if (!activity.moveTaskToBack(true)) throw new AssertionError("Cannot background"); });
        Thread.sleep(5000);
        if (activity.hasWindowFocus()) throw new AssertionError("Still visible");
        if (!id.equals(phase("recording").getString("id"))) throw new AssertionError("Take changed");
        activity.startActivity(launch);
        Thread.sleep(2000);
        if (!Boolean.TRUE.equals(method("NotesRecorder", "stop").invoke(null))) throw new AssertionError("Stop");
        JSONObject done = phase("finished");
        if (!id.equals(done.getString("id")) || done.getLong("duration") < 4000 || done.getLong("bytes") <= 0)
            throw new AssertionError("Recording lost");
        Bundle out = new Bundle();
        out.putString("launcher", launcherMark(launch));
        out.putString("take", "returned with " + done.getLong("duration") + "ms");
        finish(Activity.RESULT_OK, out);
    }

    // Disconnected fixture, no node or account. Use the real SolWeb window,
    // actual Home styles and synthetic pages, then sample Android screenshots.
    private void edges() throws Exception {
        java.lang.reflect.Field field = activity.getClass().getDeclaredField("sw");
        field.setAccessible(true);
        Object sw = field.get(activity);
        Method build = method("SolWeb", "build");
        java.lang.reflect.Field view = sw.getClass().getDeclaredField("web");
        view.setAccessible(true);
        runOnMainSync(() -> {
            try { build.invoke(sw); } catch (Exception e) { throw new RuntimeException(e); }
        });
        android.webkit.WebView web = (android.webkit.WebView) view.get(sw);
        runOnMainSync(() -> {
            web.bringToFront();
            web.setVisibility(android.view.View.VISIBLE);
            web.requestApplyInsets();
        });
        String css;
        try (java.io.InputStream in = getContext().getAssets().open("edge.css");
             java.util.Scanner source = new java.util.Scanner(in, "UTF-8").useDelimiter("\\A")) {
            css = source.next();
        }
        StringBuilder log = new StringBuilder();
        String[] pages = {"apps", "home", "paired", "apps"};
        for (int i = 0; i < pages.length; i++) {
            String page = pages[i];
            boolean hosted = page.equals("paired"), home = page.equals("home");
            String url = "http://" + (hosted ? "reader.0123456789abcdef.paired-app." : "") + "localhost:7777/test" + i;
            String html = "<!doctype html><html data-theme='" + (home ? "dark" : "light") + "'>"
                    + "<meta name='viewport' content='width=device-width,initial-scale=1,viewport-fit=cover'>"
                    + "<style>" + css + "</style><body>" + (hosted
                    ? "<style>body{margin:0;background:rgb(31,53,91)}</style>Reader"
                    : "<div class='wp wallpaper' data-wallpaper='dusk'></div><div class='shell' data-route='" + page
                    + "'><main><div style='height:200vh'>Example</div></main><nav class='tabbar glass'><a>Apps</a></nav></div>");
            runOnMainSync(() -> web.loadDataWithBaseURL(url, html, "text/html", "UTF-8", url));
            String[] state = {""};
            for (int attempt = 0; attempt < 60; attempt++) {
                Thread.sleep(150);
                java.util.concurrent.CountDownLatch done = new java.util.concurrent.CountDownLatch(1);
                runOnMainSync(() -> web.evaluateJavascript(
                        "(()=>{if(location.href!=='" + url + "')return false;"
                        + (hosted ? "return !!document.body;" :
                          "let m=document.querySelector('main');if(!m)return false;m.scrollTop=150;"
                          + "let t=m.getBoundingClientRect().top,b=document.querySelector('nav a').getBoundingClientRect().bottom;"
                          + "return [t,innerHeight-b,m.scrollTop];") + "})()", value -> { state[0] = value; done.countDown(); }));
                done.await(2, java.util.concurrent.TimeUnit.SECONDS);
                if (hosted ? "true".equals(state[0]) : state[0].startsWith("[") && !state[0].startsWith("[0,")) break;
            }
            Thread.sleep(600);
            int[] bounds = new int[4];
            runOnMainSync(() -> {
                android.graphics.Insets bars = web.getRootWindowInsets().getInsets(android.view.WindowInsets.Type.systemBars());
                bounds[0] = bars.top;
                bounds[1] = bars.bottom;
                bounds[2] = web.getTop();
                bounds[3] = ((android.view.View)web.getParent()).getHeight() - web.getBottom();
            });
            log.append(page).append(java.util.Arrays.toString(bounds)).append(state[0]);
            if (bounds[0] <= 0 || bounds[1] <= 0 || bounds[2] != (hosted ? bounds[0] : 0)
                    || bounds[3] != (hosted ? bounds[1] : 0)) throw new IllegalStateException(log.toString());
            if (!hosted) {
                org.json.JSONArray layout = new org.json.JSONArray(state[0]);
                float density = activity.getResources().getDisplayMetrics().density;
                if (Math.abs(layout.getDouble(0)*density - bounds[0]) > 3
                        || Math.abs(layout.getDouble(1)*density - bounds[1]) > 3 || layout.getInt(2) < 100)
                    throw new IllegalStateException(log.toString());
            }
            android.graphics.Bitmap shot = getUiAutomation().takeScreenshot();
            int x = shot.getWidth() / 3;
            int top = shot.getPixel(x, bounds[0] - 3), bottom = shot.getPixel(x, shot.getHeight() - 4);
            shot.recycle();
            log.append(String.format(" %08x/%08x ", top, bottom));
            System.out.println("Android edge pixels " + log);
            if (hosted ? top != 0xff1f355b || bottom != top
                    : home ? android.graphics.Color.blue(top) < 12 || android.graphics.Color.blue(bottom) < 8
                    : android.graphics.Color.red(top) < 215 || android.graphics.Color.red(bottom) < 200)
                throw new IllegalStateException(log.toString());
        }
        Bundle out = new Bundle();
        out.putString("edges", "passed " + log);
        finish(Activity.RESULT_OK, out);
    }

    // Test the same platform package parser and CONNECT parser that guard the
    // real installer. Every control has a valid signature and the target version.
    private JSONObject readerRegistration(String pkg) throws Exception {
        android.content.pm.PackageManager pm = activity.getPackageManager();
        String cert = (String) method("ConnectActivity", "certOf", android.content.pm.PackageManager.class,
                String.class).invoke(null, pm, pkg);
        Method installed = method("Shortcuts", "installed", Context.class, String.class, String.class);
        if (!(boolean)installed.invoke(null, activity, pkg, cert)
                || (boolean)installed.invoke(null, activity, pkg, "wrong")) throw new AssertionError("launcher identity");
        Method verify = method("UpdateInstaller", "upgrade", android.content.pm.PackageManager.class,
                String.class, String.class, java.io.File.class);
        for (String file : new String[] {"reader-2.apk", "wrong-cert.apk", "ares-2.apk"}) {
            java.io.File apk = new java.io.File(activity.getFilesDir(), file);
            boolean accepted = (boolean) verify.invoke(null, pm, pkg, "0.1.2", apk);
            if (accepted != file.equals("reader-2.apk")) throw new AssertionError("package check " + file);
        }
        String publisher = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa";
        JSONObject src = new JSONObject().put("method", "github-channel").put("format", "apk")
                .put("repository", "example/reader").put("package", pkg).put("cert", cert).put("publisher", publisher);
        String json = new JSONObject().put("id", "reader").put("updates", src).toString();
        Method parse = method("ConnectActivity", "manifestOf", Intent.class, String.class, String.class);
        parse.invoke(null, new Intent().putExtra("manifest", json), pkg, cert);
        for (String bad : new String[] {json.replace("updates", "Updates"), json.replace("publisher", "Publisher"),
                json.replace(cert, "wrong"), json.replace(pkg, "app.sol"), json + "{}",
                json.replace("\"publisher\"", "\"publisher\":\"bad\",\"publisher\""),
                json.replace("\"updates\"", "\"updates\":{},\"updates\"")}) {
            try {
                parse.invoke(null, new Intent().putExtra("manifest", bad), pkg, cert);
                throw new AssertionError("ambiguous update accepted");
            } catch (java.lang.reflect.InvocationTargetException expected) {
                if (!(expected.getCause() instanceof org.json.JSONException || expected.getCause() instanceof java.io.IOException))
                    throw expected;
            }
        }
        return new JSONObject().put("external", true).put("package", pkg).put("cert", cert).put("id", "reader");
    }

    public void onStart() {
        try {
            Intent launch = new Intent().setClassName("app.sol","app.sol.MainActivity").addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
            activity = startActivitySync(launch);
            if (publicPackage != null) {
                String pkg = publicPackage;
                if (!pkg.equals("io.solarae.ares") && !pkg.equals("app.raychat") && !pkg.equals("app.solcrypt")) throw new AssertionError("unexpected package");
                android.content.pm.PackageManager pm = activity.getPackageManager();
                android.content.pm.PackageInfo info = pm.getPackageInfo(pkg, 0);
                org.json.JSONArray apps = new org.json.JSONArray().put(new JSONObject().put("external", true).put("package", pkg));
                JSONObject versions = (JSONObject) method("UpdateInstaller", "versions", android.content.pm.PackageManager.class,
                        String.class, org.json.JSONArray.class).invoke(null, pm, activity.getPackageName(), apps);
                if (!versions.has(pkg)) throw new AssertionError("package unavailable");
                java.security.MessageDigest sha = java.security.MessageDigest.getInstance("SHA-256");
                try (java.io.InputStream in = new java.io.FileInputStream(info.applicationInfo.sourceDir)) {
                    byte[] buf = new byte[65536];
                    for (int n; (n = in.read(buf)) != -1;) sha.update(buf, 0, n);
                }
                StringBuilder hash = new StringBuilder();
                for (byte b : sha.digest()) hash.append(String.format("%02x", b));
                versions.getJSONObject(pkg).put("code", info.getLongVersionCode()).put("hash", hash.toString());
                Bundle out = new Bundle();
                out.putString("versions", versions.toString());
                finish(Activity.RESULT_OK, out);
                return;
            }
            if (edgeTest) {
                try { edges(); } catch (Exception e) {
                    Bundle failure = new Bundle();
                    failure.putString("failed", e.toString());
                    finish(Activity.RESULT_CANCELED, failure);
                }
                return;
            }
            if (pin) { confirmPin(); return; }
            if (known != null) {
                shortcutImages(known);
                org.json.JSONArray apps = new org.json.JSONArray();
                if ("org.example.reader".equals(known)) apps.put(readerRegistration(known));
                JSONObject versions = (JSONObject) method("UpdateInstaller", "versions",
                        android.content.pm.PackageManager.class, String.class, org.json.JSONArray.class)
                        .invoke(null, activity.getPackageManager(), activity.getPackageName(), apps);
                if (!versions.has(known)) throw new AssertionError("Sol does not see " + known);
                Bundle out = new Bundle();
                out.putString("versions", versions.toString());
                finish(Activity.RESULT_OK, out);
                return;
            }
            if (digest == null) {
                take(launch);
                return;
            }
            method("UpdateInstaller", "open", Activity.class, String.class, String.class)
                    .invoke(null, activity, app, digest);
            Thread.sleep(10000);
            finish(0, new Bundle());
        } catch (Exception e) { throw new RuntimeException(e); }
    }
}
