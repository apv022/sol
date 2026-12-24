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
    private String digest, app, known;
    private Activity activity;

    public void onCreate(Bundle args) {
        super.onCreate(args);
        digest = args.getString("digest");
        app = args.getString("app", "sol");
        known = args.getString("known");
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

    public void onStart() {
        try {
            Intent launch = new Intent().setClassName("app.sol","app.sol.MainActivity").addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
            activity = startActivitySync(launch);
            if (known != null) {
                // What Sol reads about an app that is not connected: known names its package.
                JSONObject versions = (JSONObject) method("UpdateInstaller", "versions",
                        android.content.pm.PackageManager.class, String.class, org.json.JSONArray.class)
                        .invoke(null, activity.getPackageManager(), activity.getPackageName(), new org.json.JSONArray());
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
