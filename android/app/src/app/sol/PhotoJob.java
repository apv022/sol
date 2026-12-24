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

    static Set<String> sources(Context c) {
        SharedPreferences p=prefs(c);
        Set<String> keys=p.getStringSet("sources",null);
        if (keys!=null) return new HashSet<>(keys);
        String legacy=p.getString("album","");
        return legacy.isEmpty() ? Collections.emptySet() : Collections.singleton(legacy);
    }

    private static boolean granted(Context c, Set<String> keys) {
        int access=PhotoMedia.access(c);
        return access!=0 && PhotoMedia.originals(c) && (!keys.contains(PhotoPolicy.ALL) || (access&3)==3);
    }

    static String status(Context c) {
        SharedPreferences p = prefs(c);
        Set<String> keys=sources(c);
        List<String> names=new ArrayList<>();
        for (String key:keys) names.add(PhotoPolicy.ALL.equals(key) ?
            "All photos and videos (except hidden and cache folders)" : PhotoPolicy.label(key));
        names.sort(String.CASE_INSENSITIVE_ORDER);
        String message=p.getString("message","Off");
        if (!keys.isEmpty()) {
            if (!granted(c,keys)) message="Paused · Check access";
            message += " · Permission: " + PhotoMedia.accessText(c);
        }
        try {
            return new JSONObject().put("on", !keys.isEmpty()).put("wifi", p.getBoolean("wifi", true))
                .put("sources",String.join(", ",names))
                .put("done", p.getInt("done", 0)).put("queued", p.getInt("queued", 0))
                .put("message", message).toString();
        } catch (Exception e) { return "{}"; }
    }

    static void off(Context c) {
        prefs(c).edit().remove("album").remove("sources").putBoolean("wifi",true)
            .putString("message","Off").putInt("queued",0).apply();
        JobScheduler scheduler = c.getSystemService(JobScheduler.class);
        scheduler.cancel(PERIODIC);
        scheduler.cancel(NOW);
        scheduler.cancel(CHANGES);
    }

    static void select(Context c, Set<String> keys, boolean wifi) {
        if (keys.isEmpty() || !granted(c,keys)) return;
        // A single edit retains the previous receipts and never temporarily disables Camera.
        prefs(c).edit().remove("album").putStringSet("sources",new HashSet<>(keys))
            .putBoolean("wifi",wifi).putString("message","Scheduled").apply();
        c.getSystemService(JobScheduler.class).cancel(NOW);
        schedule(c);
    }

    static void schedule(Context c) {
        if (sources(c).isEmpty()) return;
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
        if (sources(c).isEmpty() || s.getPendingJob(CHANGES) != null) return;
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
        return !sources(this).isEmpty();
    }

    private void message(JobParameters job, String text) {
        if (active.get(job.getJobId())==job && !sources(this).isEmpty())
            prefs(this).edit().putString("message",text).apply();
    }

    private boolean allowed(JobParameters job, Set<String> keys) {
        ConnectivityManager cm = getSystemService(ConnectivityManager.class);
        NetworkCapabilities caps = cm.getNetworkCapabilities(cm.getActiveNetwork());
        boolean wifi = caps!=null && caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI);
        SharedPreferences p = prefs(this);
        return PhotoPolicy.allowed(active.get(job.getJobId())==job && keys.equals(sources(this)),
            granted(this,keys),p.getBoolean("wifi",true),wifi);
    }

    private JSONObject action(String name,JSONObject args) throws Exception {
        String[] r=CalendarSync.doAction(this,name,args);
        if (!"0".equals(r[0])) throw new IOException();
        return new JSONObject(r[1]);
    }

    private void runBackup(JobParameters job) throws Exception {
        SharedPreferences p=prefs(this);
        Set<String> keys=sources(this);
        if (keys.isEmpty() || active.get(job.getJobId())!=job) return;
        if (!granted(this,keys)) throw new SecurityException();
        if (!NodeService.isReady() || !builtin(this)) throw new IOException();
        try (Cursor rows=PhotoMedia.query(this)) {
            if (rows==null) throw new IOException();
            int queued=0;
            while (rows.moveToNext()) {
                if (active.get(job.getJobId())!=job) return;
                if (pending(rows,p,keys)) queued++;
            }
            p.edit().putInt("queued",queued).apply();
            if (queued==0) { message(job,"On · Up to date"); return; }
            // One Files walk per scan, including old Android trees and Nextcloud imports.
            Map<String,String> known=new HashMap<>();
            JSONObject timeline=action("photos.list",new JSONObject());
            if (timeline.optInt("backup_format")!=2) {
                message(job,"Paused · Update Photos to continue backup");
                return;
            }
            org.json.JSONArray items=timeline.getJSONArray("items");
            for (int i=0;i<items.length();i++) {
                JSONObject e=items.getJSONObject(i);
                known.put(e.getString("blob"),e.getString("path"));
            }
            rows.moveToPosition(-1);
            int errors=0;
            while (rows.moveToNext()) {
                if (!pending(rows,p,keys)) continue;
                if (!allowed(job,keys)) { message(job,"Waiting for Wi-Fi or access"); return; }
                if (!NodeService.isReady()) throw new IOException();
                String id=receipt(rows);
                boolean legacy=p.contains(id);
                try {
                    backup(job,keys,rows,known,legacy);
                    if (!allowed(job,keys)) return;
                    if (!p.edit().putBoolean(id,true).putBoolean(sourceKey(rows),true)
                        .putInt("queued",--queued).putInt("done",p.getInt("done",0)+(legacy?0:1)).commit())
                        throw new IOException();
                } catch (SharedDestination ex) {
                    message(job,"Paused · The destination is shared in Files.");
                    return;
                } catch (IOException ex) { errors++; }
            }
            if (errors!=0) throw new IOException();
            message(job,"On · Up to date");
        }
    }

    private static boolean pending(Cursor r, SharedPreferences p, Set<String> keys) {
        return PhotoPolicy.selected(keys,PhotoMedia.album(r)) && PhotoPolicy.accepts(r.getString(1),r.getString(2))
            && !p.contains(sourceKey(r));
    }

    // Revisit only recognizable, potentially undated screenshots once. The
    // original ok: receipt still forces metadata-only repair by exact hash.
    private static String sourceKey(Cursor r) {
        return PhotoPolicy.sourceKey(receipt(r),r.getLong(7),r.getString(1));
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

    // Hash before PUT. A retry or a second album may already have this exact original.
    private String digest(JobParameters job,Set<String> keys,Uri doc,long size) throws Exception {
        MessageDigest sha=MessageDigest.getInstance("SHA-256");
        byte[] buf=new byte[65536];
        long read=0;
        try (InputStream in=getContentResolver().openInputStream(PhotoMedia.original(doc))) {
            if (in==null) throw new IOException();
            for (int n;(n=in.read(buf))!=-1;) {
                if ((read % (1<<20))<buf.length && !allowed(job,keys)) throw new IOException();
                sha.update(buf,0,n);
                read+=n;
            }
        }
        if (read!=size) throw new IOException();
        return String.format(Locale.ROOT,"sha256:%064x",new java.math.BigInteger(1,sha.digest()));
    }

    private void backup(JobParameters job,Set<String> keys,Cursor row,Map<String,String> known,boolean legacy) throws Exception {
        Uri doc=PhotoMedia.uri(row);
        String album=PhotoMedia.album(row),name=row.getString(1);
        long size=row.getLong(3),modified=row.getLong(4);
        if (size<=0 || !PhotoMedia.unchanged(this,doc,album,size,modified)) throw new IOException();
        String hash=digest(job,keys,doc,size);
        String path=known.get(hash);
        // Legacy receipts never trigger another upload, even if the user deleted the backup.
        if (legacy && path==null) return;
        String capture=PhotoPolicy.capture(PhotoMedia.capture(this,row,doc),name);
        if (path==null) {
            path=PhotoPolicy.path(capture,name,hash,0);
            checkDestination(path);
            if (!allowed(job,keys) || !builtin(this)) throw new IOException();
            message(job,"Saving originals");
            upload(job,keys,doc,size,hash);
            if (!PhotoMedia.unchanged(this,doc,album,size,modified)) throw new IOException();
            for (int i=0; i<100; i++) {
                path=PhotoPolicy.path(capture,name,hash,i);
                checkDestination(path);
                if (!allowed(job,keys) || !builtin(this)) throw new IOException();
                JSONObject args=new JSONObject().put("path",path);
                String[] r=CalendarSync.doAction(this,"files.write",new JSONObject().put("path",path)
                    .put("blob",hash).put("exclusive",true));
                // A lost reply can mean success. Only retry the suffix on a proven collision.
                JSONObject actual="0".equals(r[0]) ? new JSONObject(r[1]) : action("files.stat",args);
                if (hash.equals(actual.optString("blob"))) break;
                if (i==99) throw new IOException();
            }
            known.put(hash,path);
        }
        if (!allowed(job,keys) || !builtin(this) || !PhotoMedia.unchanged(this,doc,album,size,modified))
            throw new IOException();
        action("photos.record_source",new JSONObject().put("path",path).put("blob",hash)
            .put("album",PhotoPolicy.label(album)).put("captured",capture));
    }

    private void upload(JobParameters job,Set<String> keys,Uri doc,long size,String expected) throws Exception {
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
            long sent=0;
            byte[] buf=new byte[65536];
            try(InputStream in=getContentResolver().openInputStream(PhotoMedia.original(doc)); OutputStream out=c.getOutputStream()) {
                if(in==null) throw new IOException();
                for(int n;(n=in.read(buf))!=-1;) {
                    if ((sent % (1<<20))<buf.length && !allowed(job,keys)) throw new IOException();
                    out.write(buf,0,n);
                    sent+=n;
                }
            }
            if(sent!=size || c.getResponseCode()!=200) throw new IOException();
            try(BufferedReader in=new BufferedReader(new InputStreamReader(c.getInputStream(),"UTF-8"))) {
                JSONObject blob=new JSONObject(in.readLine());
                hash=blob.getString("hash");
                if(!hash.equals(expected)||blob.getLong("size")!=size) throw new IOException();
            }
        } finally { c.disconnect(); }
    }
}
