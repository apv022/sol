package app.sol;

import android.app.job.*;
import android.content.*;
import android.database.Cursor;
import android.net.*;
import android.webkit.CookieManager;
import java.io.*;
import java.net.HttpURLConnection;
import java.net.URL;
import java.security.MessageDigest;
import java.util.*;
import java.util.concurrent.Executors;
import java.util.concurrent.ExecutorService;
import org.json.JSONObject;

/** Reconstruct the queue from the selected MediaStore album and durable receipts. No source writes. */
public final class PhotoJob extends JobService {
    private static final int PERIODIC = 713, NOW = 714, CHANGES = 715;
    private static final ExecutorService worker = Executors.newSingleThreadExecutor();
    private final Map<Integer,JobParameters> active = new java.util.concurrent.ConcurrentHashMap<>();

    static boolean builtin(Context c) {
        return ClientAccess.declared(c, "photos", "media-backup", true);
    }

    static SharedPreferences prefs(Context c) {
        return c.getSharedPreferences("photos", MODE_PRIVATE);
    }

    static String status(Context c) {
        SharedPreferences p = prefs(c);
        String album = p.getString("album", "");
        String message = p.getString("message", "Off");
        if (!album.isEmpty()) {
            if (PhotoMedia.access(c)==0 || !PhotoMedia.originals(c)) message="Paused · Check access";
            message = "Album " + new java.io.File(album).getName() + " · " + PhotoMedia.accessText(c) + " · " + message;
        }
        try {
            return new JSONObject().put("on", !album.isEmpty()).put("wifi", p.getBoolean("wifi", true))
                .put("done", p.getInt("done", 0)).put("queued", p.getInt("queued", 0))
                .put("message", message).toString();
        } catch (Exception e) { return "{}"; }
    }

    static void off(Context c) {
        prefs(c).edit().remove("album").putBoolean("wifi",true).putString("message","Off").putInt("queued",0).apply();
        JobScheduler scheduler = c.getSystemService(JobScheduler.class);
        scheduler.cancel(PERIODIC);
        scheduler.cancel(NOW);
        scheduler.cancel(CHANGES);
    }

    static void select(Context c, String album, boolean wifi) {
        if (PhotoMedia.access(c)==0 || album.isEmpty()) return;
        SharedPreferences p = prefs(c);
        off(c);
        p.edit().putString("album",album).putString("device",p.getString("device","Android-"+UUID.randomUUID()))
            .putBoolean("wifi",wifi).putString("message","Scheduled").apply();
        schedule(c);
    }

    static void schedule(Context c) {
        if (!prefs(c).contains("album")) return;
        JobScheduler s = c.getSystemService(JobScheduler.class);
        ComponentName service = new ComponentName(c, PhotoJob.class);
        if (s.getPendingJob(PERIODIC) == null &&
            s.schedule(new JobInfo.Builder(PERIODIC,service).setPeriodic(900000L).setPersisted(true).build()) == JobScheduler.RESULT_FAILURE)
            prefs(c).edit().putString("message","Could not schedule backup").apply();
        watch(c);
        if (s.getPendingJob(NOW) == null)
            s.schedule(new JobInfo.Builder(NOW,service).setMinimumLatency(0).build());
    }

    // MediaStore changes wake an album scan. Android does not persist content triggers,
    // so the persisted periodic scan covers reboots and changes while re-arming.
    private static void watch(Context c) {
        JobScheduler s = c.getSystemService(JobScheduler.class);
        if (!prefs(c).contains("album") || s.getPendingJob(CHANGES) != null) return;
        JobInfo.Builder b = new JobInfo.Builder(CHANGES, new ComponentName(c, PhotoJob.class));
        for (Uri uri : new Uri[]{android.provider.MediaStore.Images.Media.EXTERNAL_CONTENT_URI,
                android.provider.MediaStore.Video.Media.EXTERNAL_CONTENT_URI}) {
            b.addTriggerContentUri(new JobInfo.TriggerContentUri(uri,JobInfo.TriggerContentUri.FLAG_NOTIFY_FOR_DESCENDANTS));
        }
        s.schedule(b.setTriggerContentUpdateDelay(5000).setTriggerContentMaxDelay(30000).build());
    }

    @Override public boolean onStartJob(JobParameters params) {
        active.put(params.getJobId(),params);
        worker.execute(() -> {
            boolean retry = false;
            try { runBackup(params); }
            catch (SecurityException ex) { message(params,"Access denied. Check Android media permissions."); }
            catch (Exception ex) { message(params,"Backup interrupted. Will retry when Sol is available."); retry=true; }
            if (active.remove(params.getJobId(),params)) {
                jobFinished(params,retry);
                if (!retry) new android.os.Handler(getMainLooper()).postDelayed(() -> watch(this),1000);
            }
        });
        return true;
    }

    @Override public boolean onStopJob(JobParameters p) {
        active.remove(p.getJobId(),p);
        return prefs(this).contains("album");
    }

    private void message(JobParameters job, String text) {
        if (active.get(job.getJobId())==job && prefs(this).contains("album"))
            prefs(this).edit().putString("message",text).apply();
    }

    private boolean allowed(JobParameters job, String album) {
        ConnectivityManager cm = getSystemService(ConnectivityManager.class);
        NetworkCapabilities caps = cm.getNetworkCapabilities(cm.getActiveNetwork());
        boolean wifi = caps!=null && caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI);
        SharedPreferences p = prefs(this);
        return PhotoPolicy.allowed(active.get(job.getJobId())==job && album.equals(p.getString("album","")),
            PhotoMedia.access(this)!=0 && PhotoMedia.originals(this),p.getBoolean("wifi",true),wifi);
    }

    private void runBackup(JobParameters job) throws Exception {
        SharedPreferences p = prefs(this);
        if (!p.contains("album") || active.get(job.getJobId()) != job) return;
        String album = p.getString("album","");
        if (album.isEmpty() || PhotoMedia.access(this)==0 || !PhotoMedia.originals(this)) throw new SecurityException();
        if (!NodeService.isReady() || !builtin(this)) throw new IOException();
        try (Cursor rows = PhotoMedia.query(this,album)) {
            if (rows==null) throw new IOException();
            int queued=0;
            while (rows.moveToNext()) {
                if (active.get(job.getJobId()) != job || !album.equals(p.getString("album",""))) return;
                if (pending(rows,p,album)) queued++;
            }
            p.edit().putInt("queued",queued).apply();
            rows.moveToPosition(-1);
            int errors=0;
            while (rows.moveToNext()) {
                if (!pending(rows,p,album)) continue;
                if (!allowed(job,album)) { message(job,"Waiting for Wi-Fi"); return; }
                if (!PhotoMedia.unchanged(this,PhotoMedia.uri(rows),album,rows.getLong(3),rows.getLong(4))) {
                    errors++;
                    continue;
                }
                if (!NodeService.isReady()) throw new IOException();
                Uri doc = PhotoMedia.uri(rows);
                message(job,"Uploading to Files");
                try {
                    backup(job,album,doc,rows.getString(1),rows.getLong(3),rows.getLong(4));
                    if (!album.equals(p.getString("album",""))) return;
                    p.edit().putBoolean(receipt(rows),true).putInt("queued",--queued)
                        .putInt("done",p.getInt("done",0)+1).commit();
                } catch (SharedDestination ex) {
                    message(job,"Paused · The destination is shared in Files.");
                    return;
                } catch (IOException ex) { errors++; }
            }
            if (errors != 0) throw new IOException();
            message(job,"On · Up to date");
        }
    }

    private static boolean pending(Cursor r, SharedPreferences p, String album) {
        return PhotoPolicy.inAlbum(album,PhotoMedia.album(r),r.getString(1),r.getString(2)) && !p.contains(receipt(r));
    }

    private static String receipt(Cursor r) {
        return "ok:"+PhotoMedia.album(r)+":"+r.getString(0)+":"+r.getLong(3)+":"+r.getLong(4);
    }

    private static final class SharedDestination extends IOException { }

    // Files owns sharing. Never silently add a camera original to an existing share.
    private void checkDestination(String path) throws Exception {
        String[] response = CalendarSync.doAction(this, "files.shared", new JSONObject());
        if (!"0".equals(response[0])) throw new IOException();
        org.json.JSONArray shared = new JSONObject(response[1]).getJSONArray("by_me");
        for (int i = 0; i < shared.length(); i++) {
            String folder = shared.getJSONObject(i).getString("path");
            if (folder.isEmpty() || path.startsWith(folder + "/")) throw new SharedDestination();
        }
    }

    private void backup(JobParameters job, String album, Uri doc, String name, long size, long modified) throws Exception {
        if (size<=0) throw new IOException();
        String host="photos.localhost:"+NodeService.PORT;
        String cookie=CookieManager.getInstance().getCookie("http://"+host+"/");
        if (cookie==null) throw new IOException();
        HttpURLConnection c=(HttpURLConnection)new URL("http://127.0.0.1:"+NodeService.PORT+"/_sol/v1/blobs").openConnection();
        String hash;
        try {
            c.setInstanceFollowRedirects(false);
            c.setRequestMethod("PUT");
            c.setRequestProperty("Host",host);
            c.setRequestProperty("Origin","http://"+host);
            c.setRequestProperty("Cookie",cookie);
            c.setRequestProperty("Content-Type","application/octet-stream");
            c.setConnectTimeout(10000);
            c.setReadTimeout(120000);
            c.setDoOutput(true);
            c.setFixedLengthStreamingMode(size);
            MessageDigest sha=MessageDigest.getInstance("SHA-256");
            long sent=0;
            byte[] buf=new byte[65536];
            try(InputStream in=getContentResolver().openInputStream(PhotoMedia.original(doc)); OutputStream out=c.getOutputStream()) {
                if(in==null) throw new IOException();
                for(int n;(n=in.read(buf))!=-1;) {
                    if ((sent % (1<<20))<buf.length && !allowed(job,album)) throw new IOException();
                    sha.update(buf,0,n);
                    out.write(buf,0,n);
                    sent+=n;
                }
            }
            if(sent!=size || c.getResponseCode()!=200) throw new IOException();
            try(BufferedReader in=new BufferedReader(new InputStreamReader(c.getInputStream(),"UTF-8"))) {
                JSONObject blob=new JSONObject(in.readLine());
                hash=blob.getString("hash");
                String expected=String.format(Locale.ROOT,"sha256:%064x",new java.math.BigInteger(1,sha.digest()));
                if(!hash.equals(expected)||blob.getLong("size")!=size) throw new IOException();
            }
        } finally { c.disconnect(); }
        if (!PhotoMedia.unchanged(this,doc,album,size,modified)) throw new IOException();
        String path=PhotoPolicy.path(prefs(this).getString("device",""),modified*1000L,name,hash);
        checkDestination(path);
        JSONObject args=new JSONObject().put("path",path);
        if(!builtin(this) || !allowed(job,album)) throw new IOException();
        String[] result=CalendarSync.doAction(this,"files.write",new JSONObject().put("path",path).put("blob",hash).put("exclusive",true));
        // The first commit may have succeeded before the process died or lost its reply.
        if(!"0".equals(result[0])) result=CalendarSync.doAction(this,"files.stat",args);
        if(!"0".equals(result[0])||!hash.equals(new JSONObject(result[1]).optString("blob"))) throw new IOException();
    }
}
