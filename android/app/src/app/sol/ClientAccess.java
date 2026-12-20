package app.sol;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Context;
import org.json.JSONArray;
import org.json.JSONObject;
import java.util.Collections;
import java.util.Set;
import java.util.WeakHashMap;

/** Grants are single-use. A revoke invalidates pending OS prompts and unfinished exports. */
final class ClientAccess {
    private static final Set<SolWeb> windows = Collections.newSetFromMap(new WeakHashMap<>());
    private static int generation;

    static int generation() { return generation; }
    static void register(SolWeb w) { windows.add(w); }
    static void unregister(SolWeb w) { windows.remove(w); }

    // Ask the current daemon, not cached launcher preferences or the requesting page.
    static boolean declared(Context c, String id, String feature, boolean privateRecorder) {
        try {
            String[] r = NodeService.cli(c, "apps", "--json");
            if (!"0".equals(r[0])) return false;
            JSONArray apps = new JSONArray(r[1]);
            for (int i = 0; i < apps.length(); i++) {
                JSONObject a = apps.getJSONObject(i);
                if (!id.equals(a.getString("id"))) continue;
                // The foreground recorder owns Notes data. Generic audio uses WebView capture.
                if (privateRecorder && !("builtin:" + id).equals(a.optString("exec"))) return false;
                JSONArray features = a.optJSONArray("android");
                boolean match = false;
                for (int k = 0; features != null && k < features.length(); k++)
                    if (feature.equals(features.getString(k))) match = true;
                return DeviceAccess.eligible(id, a.getString("id"), a.optBoolean("ui"), a.optBoolean("external"),
                        match, a.optBoolean("running"));
            }
        } catch (Exception unavailable) { return false; }
        return false;
    }

    static void revoke(Activity a) {
        new AlertDialog.Builder(a).setTitle("Revoke device access?")
            .setMessage("Stop recording, turn off photo backup and cancel pending microphone and file requests in all Sol apps. Apps must ask again. Files already sent cannot be recalled.")
            .setNegativeButton("Cancel", null).setPositiveButton("Revoke", (d, w) -> {
                generation++;
                PhotoJob.off(a);
                NotesRecorder.stop();
                for (SolWeb page : new java.util.ArrayList<>(windows)) page.revoke();
            }).show();
    }
}
