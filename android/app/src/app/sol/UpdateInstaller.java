package app.sol;

import android.app.Activity;
import android.content.Intent;
import android.content.pm.PackageInfo;
import android.content.pm.PackageManager;
import android.os.Build;
import android.widget.Toast;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.security.MessageDigest;
import java.util.Arrays;
import java.util.zip.ZipFile;

/** Only a staged update for an existing package may reach Android's confirmation UI. */
final class UpdateInstaller {
    @SuppressWarnings("deprecation")
    static void open(Activity activity, String id, String hash) {
        try {
            File source = new File(NodeService.dataDir(activity), "channels/blobs/" + hash);
            File apk = OpenProvider.file(activity, OpenProvider.key(hash), id + ".apk");
            apk.getParentFile().mkdirs();
            MessageDigest digest = MessageDigest.getInstance("SHA-256");
            try (FileInputStream in = new FileInputStream(source);
                 FileOutputStream out = new FileOutputStream(apk)) {
                byte[] buf = new byte[65536];
                int n;
                while ((n = in.read(buf)) > 0) { digest.update(buf, 0, n); out.write(buf, 0, n); }
            }
            StringBuilder actual = new StringBuilder();
            for (byte b : digest.digest()) actual.append(String.format("%02x", b));
            if (!hash.equals(actual.toString())) throw new SecurityException();
            String pkg = "app." + id;
            PackageManager pm = activity.getPackageManager();
            PackageInfo installed = pm.getPackageInfo(pkg, PackageManager.GET_SIGNATURES);
            PackageInfo next = pm.getPackageArchiveInfo(apk.getPath(), PackageManager.GET_SIGNATURES);
            if (next == null || !pkg.equals(next.packageName) || next.versionCode <= installed.versionCode
                    || next.signatures == null || next.signatures.length == 0
                    || !Arrays.equals(next.signatures, installed.signatures)) throw new SecurityException();
            try (ZipFile archive = new ZipFile(apk)) {
                boolean nativeCode = archive.stream().anyMatch(e -> e.getName().startsWith("lib/"));
                if (nativeCode && Arrays.stream(Build.SUPPORTED_ABIS).noneMatch(abi ->
                        archive.stream().anyMatch(e -> e.getName().startsWith("lib/" + abi + "/"))))
                    throw new SecurityException();
            }
            Intent intent = new Intent(Intent.ACTION_VIEW)
                .setDataAndType(OpenProvider.uri(apk), "application/vnd.android.package-archive")
                .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
            activity.runOnUiThread(() -> {
                try { activity.startActivity(intent); }
                catch (RuntimeException e) { failure(activity); }
            });
        } catch (Exception e) { activity.runOnUiThread(() -> failure(activity)); }
    }

    private static void failure(Activity activity) {
        Toast.makeText(activity, "Could not verify or open this update. The existing app is unchanged.", Toast.LENGTH_LONG).show();
    }
}
