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
 * list are known before the node serves. An app's icon is the node's
 * http://&lt;id&gt;.localhost:7777/_sol/icon-192.png (public, a full-bleed square, so it makes a
 * good adaptive icon), cached under files/icons/; when the node does not serve one, or it is
 * unreachable, a square in a colour derived from the id with the name's first letter is drawn
 * instead. Shortcuts are only rewritten when the app list changed (the launcher rate-limits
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
        final String id, name, key, host;
        final boolean external;
        App(String id, String name, String host, boolean external) {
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

    private static List<App> apps(Context c, MenuPins pins) {
        List<App> out = new ArrayList<>();
        String raw = c.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getString("apps", "[]");
        try {
            JSONArray a = new JSONArray(raw);
            for (int i = 0; i < a.length(); i++) {
                JSONObject o = a.getJSONObject(i);
                String id = o.optString("id");
                boolean external = o.optBoolean("external") && !o.optString("package").isEmpty();
                if (!validId(id) || !(o.optBoolean("ui", false) || external)) continue;
                String name = o.optString("name", "").trim();
                out.add(new App(id, name.isEmpty() ? id : name, null, external));
            }
        } catch (JSONException ignored) { }
        try {
            JSONArray hosted = new JSONArray(c.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getString("hosted", "[]"));
            for (int i = 0; i < hosted.length(); i++) {
                JSONObject o = hosted.getJSONObject(i);
                String id = o.getString("id"), host = o.getString("host"), name = o.getString("name").trim();
                if (validId(id) && validHostKey(host) && !name.isEmpty())
                    out.add(new App(id, name.substring(0, Math.min(80, name.length())), host, false));
            }
        } catch (JSONException ignored) { }
        out.sort((x, y) -> pins.compare(x.key, x.name, y.key, y.name));
        return out;
    }

    // Only Home publishes live paired-directory rows. They are labels, never navigation URLs.
    static void syncHosted(Context c, String json) {
        if (json == null || json.length() > 262144) return;
        SharedPreferences sp = c.getSharedPreferences(PREFS, Context.MODE_PRIVATE);
        if (json.equals(sp.getString("hosted", "[]"))) return;
        try { new JSONArray(json); } catch (JSONException e) { return; }
        sp.edit().putString("hosted", json).remove("sig").apply();
        refreshAsync(c);
    }

    private static MenuPins pins(Context c) {
        return new MenuPins(c.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getString("pins", ""));
    }

    // The page may request the editor, but only native controls choose an installed ID.
    static void edit(Activity a) {
        MenuPins pins = pins(a);
        List<App> rows = apps(a);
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
        StringBuilder sig = new StringBuilder("routes-v2;");
        for (App a : apps) {
            if (a.host == null && !a.external) fetchIcon(c, a.id);
            sig.append(a.key).append('=').append(a.name).append('/').append(ShortcutIcon.fingerprint(new File(iconDir(c), a.id + ".png"))).append(';');
        }
        String signature = pins.signature(sig.toString());
        if (signature.equals(sp.getString("sig", null))) return;
        ShortcutManager sm = c.getSystemService(ShortcutManager.class);
        if (sm == null) return;
        List<ShortcutInfo> menu = new ArrayList<>();
        Set<String> ids = new HashSet<>();
        int max = sm.getMaxShortcutCountPerActivity();
        for (App a : apps) {
            ids.add(a.key);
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
                } else if (!id.startsWith("host:")) gone.add(id); // offline hosts can return
            }
            if (!update.isEmpty()) {
                List<String> back = new ArrayList<>();
                for (ShortcutInfo s : update) back.add(s.getId());
                sm.enableShortcuts(back);
                if (!sm.updateShortcuts(update)) return;
            }
            if (!gone.isEmpty()) sm.disableShortcuts(gone, "This app is no longer in Sol");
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
        Bitmap image = app.host == null ? icon(c, app.id, app.name) : fallback(app.key, app.name);
        return new ShortcutInfo.Builder(c, app.key)
                .setShortLabel(app.name).setLongLabel(app.name)
                .setIcon(Icon.createWithAdaptiveBitmap(image))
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
            try { return sm.requestPinShortcut(info(a, row, 0), null); }
            catch (RuntimeException e) { return false; }
        }
        return false;
    }

    // ---- icons ----

    private static File iconDir(Context c) { return new File(c.getFilesDir(), "icons"); }

    /** The app's icon: the node's PNG as last fetched, else a drawn one. Never null. */
    static Bitmap icon(Context c, String id, String name) {
        File f = new File(iconDir(c), id + ".png");
        if (f.exists()) {
            Bitmap b = BitmapFactory.decodeFile(f.getPath());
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
                if (BitmapFactory.decodeFile(tmp.getPath()) == null || !tmp.renameTo(new File(dir, id + ".png"))) {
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
