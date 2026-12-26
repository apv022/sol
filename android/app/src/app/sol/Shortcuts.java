package app.sol;

import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.ShortcutInfo;
import android.content.pm.ShortcutManager;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.graphics.Canvas;
import android.graphics.Color;
import android.graphics.Paint;
import android.graphics.Typeface;
import android.graphics.drawable.Icon;
import android.net.Uri;
import android.util.Log;
import android.util.Base64;

import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;

import java.io.File;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.util.ArrayList;

import java.util.HashSet;
import java.util.List;
import java.util.Set;

/**
 * Sol's apps on the phone's launcher: the dynamic shortcuts on Sol's own icon (long-press, in device pin order) and pinned home-screen icons ("Add to home screen"). Both open
 * ShortcutActivity with sol-app://&lt;id&gt;, which shows the app in its own task (AppActivity).
 *
 * The app list comes from `libsol.so apps --json` and is kept in preferences, so names and the
 * list are known before the node serves. Local web icons come from the node, native ones from the
 * grant's signing identity via PackageManager, and paired ones from Home's authenticated
 * directory as fixed-size PNGs. Files are keyed like shortcut intents, including the host.
 * Shortcuts are only rewritten when the app list changed (the launcher rate-limits
 * updates from the background).
 */
final class Shortcuts {
    private static final String TAG = "Sol";
    private static final String PREFS = "shortcuts";

    private Shortcuts() { }

    /** An app id as the node uses them: lowercase letters, digits and dashes. */
    static boolean validId(String id) { return id != null && id.matches("[a-z0-9][a-z0-9-]{0,62}"); }

    /** The app id in sol-app://&lt;id&gt;, or null. */
    static String idOf(Uri u) {
        if (u == null || !"sol-app".equals(u.getScheme()) || u.getEncodedQuery() != null
                || u.getEncodedFragment() != null || u.getHost() == null
                || !u.getHost().equals(u.getEncodedAuthority())) return null;
        String id = u.getHost();
        return validId(id) && (u.getEncodedPath() == null || u.getEncodedPath().isEmpty() || hostOf(u) != null) ? id : null;
    }

    static boolean validHostKey(String key) {
        return key != null && key.matches("[0-9a-f]{16}");
    }

    static String hostOf(Uri u) {
        if (u == null) return null;
        String path = u.getEncodedPath();
        if (path == null || !path.startsWith("/") || !validHostKey(path.substring(1))) return null;
        return path.substring(1);
    }

    /** What a shortcut fires: the trampoline, which opens the app's own task. */
    private static Intent shortcutIntent(Context c, String id, String name) {
        return new Intent(Intent.ACTION_VIEW, Uri.parse("sol-app://" + id))
                .setClass(c, ShortcutActivity.class).putExtra(AppActivity.EXTRA_NAME, name);
    }

    // ---- the app list ----

    /** One installed app with a UI. */
    static final class App {
        final String id, name, key, host, pkg, cert;
        final boolean external;
        App(String id, String name, String host, String pkg, String cert) {
            this.pkg = pkg;
            this.cert = cert;
            boolean external = pkg != null;
            this.id = id;
            this.name = name;
            this.host = host;
            this.external = external;
            this.key = host != null ? "host:" + host + ":" + id : external ? "native:" + id : id;
        }
    }

    /** The apps with a UI as last listed by the node (from preferences, so it works offline). */
    static List<App> apps(Context c) {
        return apps(c, pins(c));
    }

    // Use the daemon registration, even if the package has just been removed.
    static boolean registeredPackage(Context c, String pkg) {
        if (pkg == null || pkg.isEmpty()) return false;
        try {
            JSONArray apps = new JSONArray(c.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getString("apps", "[]"));
            for (int i = 0; i < apps.length(); i++) {
                JSONObject a = apps.getJSONObject(i);
                if (a.optBoolean("external") && pkg.equals(a.optString("package"))) return true;
            }
        } catch (JSONException ignored) { }
        return false;
    }

    static boolean installed(Context c, String pkg, String cert) {
        try {
            return pkg != null && !pkg.equals(c.getPackageName()) && matchesPackage(c, pkg, cert)
                    && c.getPackageManager().getLaunchIntentForPackage(pkg) != null;
        } catch (RuntimeException unavailable) { return false; }
    }

    private static List<App> apps(Context c, MenuPins pins) {
        List<App> out = new ArrayList<>();
        String raw = c.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getString("apps", "[]");
        try {
            JSONArray a = new JSONArray(raw);
            for (int i = 0; i < a.length(); i++) {
                JSONObject o = a.getJSONObject(i);
                String id = o.optString("id");
                boolean external = o.optBoolean("external");
                if (external && !installed(c, o.optString("package"), o.optString("cert"))) continue;
                if (!validId(id) || !(o.optBoolean("ui", false) || external)) continue;
                String name = o.optString("name", "").trim();
                out.add(new App(id, name.isEmpty() ? id : name, null, external ? o.optString("package") : null, o.optString("cert")));
            }
        } catch (JSONException ignored) { }
        try {
            JSONArray hosted = new JSONArray(c.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getString("hosted", "[]"));
            Set<String> seen = new HashSet<>();
            for (int i = 0; i < hosted.length(); i++) {
                JSONObject o = hosted.getJSONObject(i);
                String id = o.getString("id"), host = o.getString("host"), name = o.getString("name").trim();
                if (validId(id) && validHostKey(host) && !name.isEmpty() && seen.add(host + ":" + id))
                    out.add(new App(id, name.substring(0, Math.min(80, name.length())), host, null, null));
            }
        } catch (JSONException ignored) { }
        out.sort((x, y) -> pins.compare(x.key, x.name, y.key, y.name));
        return out;
    }

    private static java.util.Map<String,String> iconVersions(String json) throws JSONException {
        java.util.Map<String,String> versions = new java.util.HashMap<>();
        JSONArray rows = new JSONArray(json);
        for (int i = 0; i < rows.length(); i++) {
            JSONObject row = rows.getJSONObject(i);
            String id = row.getString("id"), host = row.getString("host");
            if (validId(id) && validHostKey(host) && row.optBoolean("hasIcon"))
                versions.put("host:" + host + ":" + id, row.optString("version"));
        }
        return versions;
    }

    // Only Home publishes live paired-directory rows. Keep the launcher ID stable,
    // but never reuse a previous release's pixels if a fresh fetch fails.
    static void syncHosted(Context c, String json) {
        if (json == null || json.length() > 262144) return;
        SharedPreferences sp = c.getSharedPreferences(PREFS, Context.MODE_PRIVATE);
        synchronized (ICON_LOCK) {
            String previous = sp.getString("hosted", "[]");
            if (json.equals(previous)) return;
            try {
                java.util.Map<String,String> next = iconVersions(json), old = iconVersions(previous);
                File[] icons = iconDir(c).listFiles();
                if (icons != null) for (File icon : icons) {
                    String name = icon.getName();
                    if (!name.startsWith("host:") || !name.endsWith(".png")) continue;
                    String key = name.substring(0, name.length() - 4);
                    if (!next.containsKey(key) || !next.get(key).equals(old.get(key))) icon.delete();
                }
            } catch (JSONException e) { return; }
            sp.edit().putString("hosted", json).remove("sig").apply();
        }
        refreshAsync(c);
    }

    private static MenuPins pins(Context c) {
        return new MenuPins(c.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getString("pins", ""));
    }

    // The page may request the editor, but only native controls choose an installed ID.
    static void edit(Activity a) {
        MenuPins pins = pins(a);
        List<App> rows = apps(a);
        Set<String> packages = new HashSet<>();
        rows.removeIf(row -> row.external && !packages.add(row.pkg));
        String[] labels = new String[rows.size()];
        for (int i = 0; i < rows.size(); i++) {
            App row = rows.get(i);
            labels[i] = (pins.pinned(row.key) ? "Pinned · " : "") + row.name + " (" + row.id + ")";
        }
        new android.app.AlertDialog.Builder(a).setTitle("Long-press shortcuts")
            .setItems(labels, (dialog, index) -> {
                App row = rows.get(index);
                android.content.DialogInterface.OnClickListener save = (d, which) -> {
                    pins.change(row.key, which == android.content.DialogInterface.BUTTON_POSITIVE);
                    a.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().putString("pins", pins.save()).apply();
                    refreshAsync(a);
                    edit(a);
                };
                android.app.AlertDialog.Builder b = new android.app.AlertDialog.Builder(a).setTitle(row.name)
                        .setPositiveButton("Pin first", save).setNegativeButton("Cancel", null);
                if (pins.pinned(row.key)) b.setNeutralButton("Unpin", save);
                b.show();
            }).setPositiveButton("Done", null).show();
    }

    /** The app's display name, or null when it is not an installed app with a UI. */
    static String appName(Context c, String id) {
        for (App a : apps(c)) if (a.host == null && a.id.equals(id)) return a.name;
        return null;
    }

    /**
     * Re-reads the app list from the node and brings the launcher's shortcuts in line with it.
     * Runs `libsol.so apps --json`, so call it off the UI thread (refreshAsync).
     */
    static synchronized void refresh(Context c) {
        String[] r = NodeService.cli(c, "apps", "--json");
        if (!r[0].equals("0")) return;
        String json = r[1].substring(Math.max(0, r[1].indexOf('[')));
        try { new JSONArray(json); } catch (JSONException e) { return; }
        SharedPreferences sp = c.getSharedPreferences(PREFS, Context.MODE_PRIVATE);
        sp.edit().putString("apps", json).apply();
        MenuPins pins = pins(c);
        List<App> apps = apps(c, pins);
        StringBuilder sig = new StringBuilder("routes-v3;");
        for (App a : apps) {
            if (a.external) {
                String png = packageIcon(c, a.pkg, a.cert);
                if (png != null) savePNG(c, a.key, png);
                else new File(iconDir(c), a.key + ".png").delete();
            } else if (a.host == null && !fetchIcon(c, a.id)) new File(iconDir(c), a.key + ".png").delete();
            sig.append(a.key).append('=').append(a.name).append('/').append(ShortcutIcon.fingerprint(new File(iconDir(c), a.key + ".png"))).append(';');
        }
        String signature = pins.signature(sig.toString());
        if (signature.equals(sp.getString("sig", null))) return;
        ShortcutManager sm = c.getSystemService(ShortcutManager.class);
        if (sm == null) return;
        List<ShortcutInfo> menu = new ArrayList<>();
        Set<String> ids = new HashSet<>();
        Set<String> packages = new HashSet<>();
        int max = sm.getMaxShortcutCountPerActivity();
        for (App a : apps) {
            ids.add(a.key);
            // Keep both grant IDs alive for previously pinned shortcuts.
            if (a.external && !packages.add(a.pkg)) continue;
            if (menu.size() < max) menu.add(info(c, a, menu.size()));
        }
        try {
            if (!sm.setDynamicShortcuts(menu)) return;
            // Pinned icons follow renames; an app that is gone greys its icon out, and comes back
            // when it is installed again.
            List<ShortcutInfo> update = new ArrayList<>();
            List<String> gone = new ArrayList<>();
            for (ShortcutInfo s : sm.getPinnedShortcuts()) {
                String id = s.getId();
                if (ids.contains(id)) {
                    int rank = 0;
                    while (!apps.get(rank).key.equals(id)) rank++;
                    update.add(info(c, apps.get(rank), rank));
                } else gone.add(id); // re-enabled only after fresh discovery
            }
            if (!update.isEmpty()) {
                List<String> back = new ArrayList<>();
                for (ShortcutInfo s : update) back.add(s.getId());
                sm.enableShortcuts(back);
                if (!sm.updateShortcuts(update)) return;
            }
            if (!gone.isEmpty()) sm.disableShortcuts(gone, "Open Sol to check this app and its host");
            sp.edit().putString("sig", signature).apply();
        } catch (RuntimeException e) { // IllegalStateException when rate-limited: try next time
            Log.w(TAG, "shortcuts: " + e.getMessage());
        }
    }

    /** Retry a late pin edit or rate-limited launcher write after reopening. */
    static void retryPins(Context c) {
        String signature = c.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getString("sig", "");
        if (!signature.startsWith(pins(c).signature(""))) refreshAsync(c);
    }

    /** refresh on a background thread. */
    static void refreshAsync(Context c) {
        Context app = c.getApplicationContext();
        new Thread(() -> refresh(app), "sol-shortcuts").start();
    }

    /** Removes every shortcut (Sol was removed from the phone). */
    static void clear(Context c) {
        ShortcutManager sm = c.getSystemService(ShortcutManager.class);
        if (sm == null) return;
        try {
            sm.removeAllDynamicShortcuts();
            List<String> pinned = new ArrayList<>();
            for (ShortcutInfo s : sm.getPinnedShortcuts()) pinned.add(s.getId());
            if (!pinned.isEmpty()) sm.disableShortcuts(pinned, "Set up Sol again to use this");
        } catch (RuntimeException ignored) { }
        c.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().clear().apply();
    }

    /** Deletes the cached icons. */
    static void clearIcons(Context c) {
        File[] fs = iconDir(c).listFiles();
        if (fs != null) for (File f : fs) f.delete();
    }

    private static ShortcutInfo info(Context c, App app, int rank) {
        Intent intent = shortcutIntent(c, app.id, app.name);
        if (app.host != null) intent.setData(Uri.parse("sol-app://" + app.id + "/" + app.host));
        if (app.external) intent.putExtra("external", true);
        Bitmap image = icon(c, app.key, app.name);
        return new ShortcutInfo.Builder(c, app.key)
                .setShortLabel(app.name).setLongLabel(app.name)
                .setIcon(app.host != null || app.external ? Icon.createWithBitmap(image) : Icon.createWithAdaptiveBitmap(image))
                .setIntent(intent).setRank(rank).build();
    }

    /** Keep the original host:<device>:<id> pin and sol-app://<id>/<device> intent. */
    static boolean pinHosted(Activity a, String id, String host) {
        return validHostKey(host) && pin(a, id, host);
    }

    /** Ask the launcher for confirmation, using only an inventory entry, never a page label. */
    static boolean pin(Activity a, String id, String host) {
        ShortcutManager sm = a.getSystemService(ShortcutManager.class);
        if (sm == null || !sm.isRequestPinShortcutSupported()) return false;
        for (App row : apps(a)) {
            if (!row.id.equals(id) || !java.util.Objects.equals(row.host, host)) continue;
            if (row.external) {
                if (!matchesPackage(a, row.pkg, row.cert)) return false;
                String png = packageIcon(a, row.pkg, row.cert);
                if (png != null) savePNG(a, row.key, png);
            }
            try {
                // Android reuses the published icon for an existing dynamic ID.
                // Update it before requesting the preview, even during initial discovery.
                ShortcutInfo request = info(a, row, 0);
                for (ShortcutInfo existing : sm.getDynamicShortcuts()) {
                    if (row.key.equals(existing.getId())) {
                        request = info(a, row, existing.getRank());
                        if (!sm.updateShortcuts(java.util.Collections.singletonList(request))) return false;
                        break;
                    }
                }
                return sm.requestPinShortcut(request, PinConfirmation.callback(a, row.key,
                        android.app.PendingIntent.FLAG_CANCEL_CURRENT).getIntentSender());
            }
            catch (RuntimeException e) { return false; }
        }
        return false;
    }

    static boolean pinned(Context c, String id, String host) {
        ShortcutManager manager = c.getSystemService(ShortcutManager.class);
        if (manager == null) return false;
        List<App> installed = apps(c);
        for (App row : installed) {
            if (!row.id.equals(id) || !java.util.Objects.equals(row.host, host)) continue;
            Set<String> keys = new HashSet<>();
            keys.add(row.key);
            if (row.external) for (App alias : installed) {
                if (row.pkg.equals(alias.pkg) && row.cert.equals(alias.cert)) keys.add(alias.key);
            }
            for (ShortcutInfo pin : manager.getPinnedShortcuts()) {
                if (pin.isEnabled() && keys.contains(pin.getId())) return true;
            }
        }
        return false;
    }

    // ---- icons ----

    private static File iconDir(Context c) { return new File(c.getFilesDir(), "icons"); }

    static boolean matchesPackage(Context c, String pkg, String cert) {
        try {
            return cert != null && cert.equals(ConnectActivity.certOf(c.getPackageManager(), pkg));
        } catch (Exception e) { return false; }
    }

    static String homeIcon(Context c, String id, String pkg, String cert) {
        if (!validId(id)) return null;
        for (App row : apps(c)) {
            if (!row.external || !row.id.equals(id) || !row.pkg.equals(pkg) || !row.cert.equals(cert)) continue;
            String png = packageIcon(c, pkg, cert);
            if (png != null && savePNG(c, row.key, png)) iconsChanged(c);
            return png;
        }
        // On first launch the CLI snapshot can lag Home. Use the daemon's
        // saved icon in the meantime and ask for a new inventory.
        iconsChanged(c);
        return null;
    }

    static String packageIcon(Context c, String pkg, String cert) {
        if (!matchesPackage(c, pkg, cert)) return null;
        return ConnectActivity.iconPng(c.getPackageManager(), pkg);
    }

    // Writes are atomic so a simultaneous pin never sees partial bytes.
    private static final Object ICON_LOCK = new Object();
    private static boolean savePNG(Context c, String key, String encoded) {
        synchronized (ICON_LOCK) { return writePNG(c, key, encoded); }
    }

    private static boolean writePNG(Context c, String key, String encoded) {
        if (encoded == null || encoded.length() > 350000) return false;
        File dir = iconDir(c);
        File file = new File(dir, key + ".png");
        File tmp = new File(dir, key + ".part");
        try {
            byte[] bytes = Base64.decode(encoded, Base64.NO_WRAP);
            if (!ShortcutIcon.validPNG(bytes)) return false;
            Bitmap bitmap = BitmapFactory.decodeByteArray(bytes, 0, bytes.length);
            if (bitmap == null) return false;
            bitmap.recycle();
            dir.mkdirs();
            try (FileOutputStream out = new FileOutputStream(tmp)) { out.write(bytes); }
            return !ShortcutIcon.fingerprint(file).equals(ShortcutIcon.fingerprint(tmp)) && tmp.renameTo(file);
        } catch (java.io.IOException | IllegalArgumentException e) {
            return false;
        } finally { tmp.delete(); }
    }

    // A directory can deliver many icons together. Batch launcher updates
    // without blocking the bridge on localhost requests in refresh().
    private static final android.os.Handler iconHandler = new android.os.Handler(android.os.Looper.getMainLooper());
    private static Runnable pendingIcons;

    static void iconsChanged(Context c) {
        Context app = c.getApplicationContext();
        synchronized (ICON_LOCK) {
            if (pendingIcons != null) iconHandler.removeCallbacks(pendingIcons);
            pendingIcons = () -> refreshAsync(app);
            iconHandler.postDelayed(pendingIcons, 500);
        }
    }

    static void setHostedIcon(Context c, String id, String host, String png) {
        if (!validId(id) || !validHostKey(host)) return;
        for (App row : apps(c)) {
            if (!id.equals(row.id) || !host.equals(row.host)) continue;
            if (savePNG(c, row.key, png)) iconsChanged(c);
            return;
        }
    }

    private static Bitmap decode(File file) {
        if (file.length() > 1 << 20) return null;
        BitmapFactory.Options bounds = new BitmapFactory.Options();
        bounds.inJustDecodeBounds = true;
        BitmapFactory.decodeFile(file.getPath(), bounds);
        if (bounds.outWidth < 1 || bounds.outWidth > 512 || bounds.outHeight < 1 || bounds.outHeight > 512) return null;
        return BitmapFactory.decodeFile(file.getPath());
    }

    /** The app's icon: the node's PNG as last fetched, else a drawn one. Never null. */
    static Bitmap icon(Context c, String id, String name) {
        File f = new File(iconDir(c), id + ".png");
        if (f.exists()) {
            Bitmap b = decode(f);
            if (b != null) return b;
        }
        return fallback(id, name);
    }

    /**
     * Fetches http://&lt;id&gt;.localhost:7777/_sol/icon-192.png into the cache (replacing it
     * only with a PNG that decodes). Blocking; false when the node had none.
     */
    static boolean fetchIcon(Context c, String id) {
        if (!validId(id)) return false;
        try {
            HttpURLConnection h = (HttpURLConnection) new URL("http://127.0.0.1:" + NodeService.PORT
                    + "/_sol/icon-192.png").openConnection();
            h.setRequestProperty("Host", id + "." + SolWeb.ORIGIN_SUFFIX + ":" + NodeService.PORT);
            h.setInstanceFollowRedirects(false);
            h.setConnectTimeout(3000);
            h.setReadTimeout(5000);
            try {
                if (h.getResponseCode() != 200) return false;
                String type = h.getContentType();
                if (type != null && !type.startsWith("image/")) return false;
                File dir = iconDir(c);
                dir.mkdirs();
                File tmp = new File(dir, id + ".png.part");
                try (InputStream in = h.getInputStream(); OutputStream out = new FileOutputStream(tmp)) {
                    byte[] buf = new byte[8192];
                    long total = 0;
                    for (int n; (n = in.read(buf)) > 0; ) {
                        total += n;
                        if (total > 1 << 20) throw new java.io.IOException("icon too large");
                        out.write(buf, 0, n);
                    }
                }
                if (decode(tmp) == null || !tmp.renameTo(new File(dir, id + ".png"))) {
                    tmp.delete();
                    return false;
                }
                return true;
            } finally {
                h.disconnect();
            }
        } catch (java.io.IOException e) {
            return false;
        }
    }

    /** A full-bleed square in a colour derived from the id, with the name's first letter. */
    static Bitmap fallback(String id, String name) {
        int size = 192;
        Bitmap b = Bitmap.createBitmap(size, size, Bitmap.Config.ARGB_8888);
        Canvas cv = new Canvas(b);
        float hue = (id.hashCode() & 0x7fffffff) % 360;
        cv.drawColor(Color.HSVToColor(new float[]{hue, 0.55f, 0.72f}));
        String letter = (name == null || name.trim().isEmpty() ? id : name.trim()).substring(0, 1).toUpperCase(java.util.Locale.ROOT);
        Paint p = new Paint(Paint.ANTI_ALIAS_FLAG);
        p.setColor(Color.WHITE);
        p.setTypeface(Typeface.create(Typeface.DEFAULT, Typeface.BOLD));
        p.setTextSize(size * 0.36f); // inside the adaptive icon's safe zone
        p.setTextAlign(Paint.Align.CENTER);
        Paint.FontMetrics m = p.getFontMetrics();
        cv.drawText(letter, size / 2f, size / 2f - (m.ascent + m.descent) / 2f, p);
        return b;
    }
}
