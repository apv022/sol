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
    // Apps the node recognises by package and signing certificate even while they are not
    // connected (androidCert in internal/daemon/latest.go). Each needs a line in the manifest's
    // <queries>, or Android hides it from us.
    private static final String[] KNOWN = {"io.solarae.ares"};

    // The external manifest version may be the registration default "1" or
    // stale after a Play/side-load update. Refresh only on a user action.
    static synchronized boolean snapshot(Activity activity) {
        PackageManager pm = activity.getPackageManager();
        org.json.JSONObject versions;
        try {
            String[] r = NodeService.cli(activity, "apps", "--json");
            if (!"0".equals(r[0])) return false;
            versions = versions(pm, activity.getPackageName(), new org.json.JSONArray(r[1]));
        } catch (Exception e) { return false; }
        android.util.AtomicFile file = new android.util.AtomicFile(
                new File(NodeService.dataDir(activity), "android-versions.json"));
        FileOutputStream out = null;
        try {
            out = file.startWrite();
            out.write(versions.toString().getBytes(java.nio.charset.StandardCharsets.UTF_8));
            file.finishWrite(out);
            return true;
        } catch (Exception e) {
            if (out != null) file.failWrite(out);
            return false;
        }
    }

    /** The installed version and signer of every connected app in apps and of the known ones. */
    static org.json.JSONObject versions(PackageManager pm, String self, org.json.JSONArray apps) throws Exception {
        java.util.Set<String> packages = new java.util.TreeSet<>(Arrays.asList(KNOWN));
        for (int i = 0; i < apps.length(); i++) {
            org.json.JSONObject app = apps.optJSONObject(i);
            if (app != null && app.optBoolean("external")) packages.add(app.optString("package"));
        }
        org.json.JSONObject versions = new org.json.JSONObject();
        for (String pkg : packages) {
            if (pkg.isEmpty() || pkg.equals(self)) continue;
            try {
                String name = pm.getPackageInfo(pkg, 0).versionName;
                if (name != null) versions.put(pkg, new org.json.JSONObject()
                        .put("version", name).put("cert", ConnectActivity.certOf(pm, pkg)));
            } catch (PackageManager.NameNotFoundException | IllegalArgumentException ignored) {
                // Not installed or unsupported signer. Never reuse an old entry.
            }
        }
        return versions;
    }

    @SuppressWarnings("deprecation")
    private static long code(PackageInfo info) {
        return Build.VERSION.SDK_INT >= 28 ? info.getLongVersionCode() : info.versionCode;
    }

    static boolean upgrade(PackageManager pm, String pkg, String version, File apk) throws Exception {
        PackageInfo installed = pm.getPackageInfo(pkg, ConnectActivity.signingFlags());
        PackageInfo next = pm.getPackageArchiveInfo(apk.getPath(), ConnectActivity.signingFlags());
        return next != null && pkg.equals(installed.packageName) &&
                ApkPolicy.upgrade(pkg, version, code(installed), ConnectActivity.signingHistory(installed),
                        next.packageName, next.versionName, code(next), ConnectActivity.signingHistory(next));
    }

    @SuppressWarnings("deprecation")
    static void open(Activity activity, String id, String hash) {
        try {
            File receipt = new File(NodeService.dataDir(activity), "android-install.json");
            byte[] approval = java.nio.file.Files.readAllBytes(receipt.toPath());
            org.json.JSONObject stage = new org.json.JSONObject(new String(approval, java.nio.charset.StandardCharsets.UTF_8));
            if (!id.equals(stage.getString("app")) || !hash.equals(stage.getString("hash"))) throw new SecurityException();
            String pkg = stage.getString("package");
            if (id.equals("sol") != pkg.equals(activity.getPackageName())) throw new SecurityException();
            if (!id.equals("sol") && !stage.getString("cert").equals(ConnectActivity.certOf(activity.getPackageManager(), pkg)))
                throw new SecurityException();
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
            PackageManager pm = activity.getPackageManager();
            if (!upgrade(pm, pkg, stage.getString("version"), apk)) throw new SecurityException();
            try (ZipFile archive = new ZipFile(apk)) {
                boolean nativeCode = archive.stream().anyMatch(e -> e.getName().startsWith("lib/"));
                if (nativeCode && Arrays.stream(Build.SUPPORTED_ABIS).noneMatch(abi ->
                        archive.stream().anyMatch(e -> e.getName().startsWith("lib/" + abi + "/"))))
                    throw new SecurityException();
            }
            // Resolve the OS installer only. Never hand the grant to an APK
            // viewer selected as a default by another app.
            Intent intent = new Intent(Intent.ACTION_INSTALL_PACKAGE)
                .setDataAndType(OpenProvider.uri(apk), "application/vnd.android.package-archive")
                .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
            android.content.pm.ResolveInfo target = pm.resolveActivity(intent,
                    PackageManager.MATCH_DEFAULT_ONLY | PackageManager.MATCH_SYSTEM_ONLY);
            if (target == null || target.activityInfo == null) throw new SecurityException();
            intent.setClassName(target.activityInfo.packageName, target.activityInfo.name);
            // A large copy can outlive a revocation or a newer offer.
            if (!Arrays.equals(approval, java.nio.file.Files.readAllBytes(receipt.toPath()))) throw new SecurityException();
            if (!id.equals("sol") && !stage.getString("cert").equals(ConnectActivity.certOf(pm, pkg)))
                throw new SecurityException();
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
