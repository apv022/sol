package app.sol;

import android.app.PendingIntent;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ShortcutInfo;
import android.content.pm.ShortcutManager;
import android.widget.Toast;

/** A private, one-shot callback. Accepting a request does not mean Android placed the icon. */
public final class PinConfirmation extends BroadcastReceiver {
    static PendingIntent callback(Context context, String key, int flags) {
        Intent intent = new Intent(context, PinConfirmation.class).setAction(key);
        return PendingIntent.getBroadcast(context, 0, intent,
                flags | PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_ONE_SHOT);
    }

    @Override public void onReceive(Context context, Intent intent) {
        ShortcutManager manager = context.getSystemService(ShortcutManager.class);
        if (manager == null) return;
        for (ShortcutInfo pin : manager.getPinnedShortcuts()) {
            if (pin.isEnabled() && pin.getId().equals(intent.getAction())) {
                Toast.makeText(context, "Added to Android home screen", Toast.LENGTH_SHORT).show();
                return;
            }
        }
    }
}
