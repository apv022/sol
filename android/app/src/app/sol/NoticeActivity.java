package app.sol;

import android.app.Activity;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.os.Bundle;
import org.json.JSONObject;

/** Private tap target. Never interpret a notice payload as an Intent or URI. */
public final class NoticeActivity extends Activity {
    @Override protected void onCreate(Bundle state) {
        super.onCreate(state);
        String id = getIntent().getStringExtra("notice");
        new Thread(() -> {
            Intent target = resolve(id);
            runOnUiThread(() -> {
                if (isFinishing() || isDestroyed()) return;
                try {
                    if (target != null) startActivity(target);
                    else inbox();
                } catch (RuntimeException unavailable) { inbox(); }
                finish();
            });
        }, "sol-notice").start();
    }

    private void inbox() {
        startActivity(new Intent(this, MainActivity.class).putExtra(MainActivity.EXTRA_URL, SolWeb.HOME + "#/inbox"));
    }

    private Intent resolve(String id) {
        if (id == null || !id.matches("in-[0-9a-f]{16}")) return null;
        try {
            String[] r = NodeService.cli(this, "inbox", "--android-target=" + id);
            if (!"0".equals(r[0])) return null;
            JSONObject t = new JSONObject(r[1]);
            String app = t.getString("app");
            if (!Shortcuts.validId(app)) return null;
            if (!t.has("package")) return AppActivity.intent(this, app, t.getString("name"));
            PackageManager pm = getPackageManager();
            String pkg = t.getString("package");
            Intent launcher = pm.getLaunchIntentForPackage(pkg);
            if (launcher == null || launcher.getComponent() == null ||
                    !NoticePolicy.bound(pkg, launcher.getComponent().getPackageName(),
                            t.getString("cert"), ConnectActivity.certOf(pm, pkg))) return null;
            Intent open = new Intent(Intent.ACTION_MAIN).setComponent(launcher.getComponent())
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                    .putExtra("sol.app", app).putExtra("sol.device", t.getString("device"))
                    .putExtra("sol.thread", t.getString("thread"));
            if (t.optBoolean("legacy")) open.putExtra("chat", t.getString("thread"));
            return open;
        } catch (Exception unavailable) { return null; }
    }
}
