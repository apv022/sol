package app.sol;

public class PhotoPolicyTest {
    public static void main(String[] args) {
        if(!PhotoPolicy.accessText(4,true).contains("selected items only")
            || !PhotoPolicy.accessText(5,true).contains("selected videos only")
            || !PhotoPolicy.accessText(6,true).contains("selected photos only")
            || !PhotoPolicy.accessText(7,true).equals("All photos and videos")
            || !PhotoPolicy.accessText(0,true).equals("No media access")
            || !PhotoPolicy.accessText(3,false).contains("metadata access needed"))
            throw new AssertionError("access state");
        String camera="external_primary:DCIM/Camera/";
        if (!PhotoPolicy.inAlbum(camera,camera,"existing.jpg","image/jpeg")
            || !PhotoPolicy.inAlbum(camera,camera,"new.mp4","video/mp4")
            || PhotoPolicy.inAlbum(camera,"card:DCIM/Camera/","existing.jpg","image/jpeg")
            || PhotoPolicy.inAlbum(camera,camera+"Other/","new.jpg","image/jpeg")
            || PhotoPolicy.inAlbum(camera,"external_primary:Pictures/Camera/","new.jpg","image/jpeg")
            || PhotoPolicy.inAlbum("","","new.jpg","image/jpeg"))
            throw new AssertionError("album scope");
        for(int i=0;i<16;i++) {
            boolean got=PhotoPolicy.allowed((i&1)!=0,(i&2)!=0,(i&4)!=0,(i&8)!=0);
            if(got!=(i==3 || i==11 || i==15)) throw new AssertionError("network/grant " + i);
        }
        if(PhotoPolicy.accepts(".hidden.jpg","image/jpeg") || PhotoPolicy.accepts("alarm.mp4","audio/mp4")
            || !PhotoPolicy.accepts("CAM.JPG","image/jpeg") || !PhotoPolicy.accepts("Video.mov","video/quicktime"))
            throw new AssertionError("media types");
        String a="sha256:"+"a".repeat(64), b="sha256:"+"b".repeat(64);
        String date = PhotoPolicy.exif("2018:06:09 07:35:21","-07:00");
        if (!date.equals("2018-06-09T14:35:21.000Z") || !date.equals(PhotoPolicy.captured(1528554921000L))
            || !PhotoPolicy.exif("2018:06:09 07:35:21",null).equals("2018-06-09T07:35:21.000")
            || !PhotoPolicy.exif("2018:02:30 00:00:00",null).isEmpty() || !PhotoPolicy.captured(0).isEmpty())
            throw new AssertionError("capture time");
        String midnight="2026-12-23T00:01:02.000";
        for (String name : new String[]{"Screenshot_20261223-000102.png","Screenshot_20261223_000102_Chrome.jpg",
                "screenshot_2026-12-23-00-01-02-123_com.example.png"}) {
            String capture=PhotoPolicy.capture(PhotoPolicy.captured(0),name);
            String ext=name.substring(name.lastIndexOf('.'));
            if (!midnight.equals(capture) || !date.equals(PhotoPolicy.capture(date,name))
                || !PhotoPolicy.sourceKey("ok:1",0,name).equals("shot1:ok:1")
                || !PhotoPolicy.sourceKey("ok:1",1528554921000L,name).equals("source:ok:1")
                || !PhotoPolicy.path(capture,name,a,0).equals("Photos/2026-12-23T00-01-02.000--"+a.substring(7)+ext))
                throw new AssertionError(name);
        }
        for (String name : new String[]{"Screenshot_20260229-010101.png","Screenshot_20261223-240000.png",
                "Screenshot_20261223-0001023.png","IMG_20261223_000102.jpg","Undated--a.png"})
            if (!PhotoPolicy.screenshot(name).isEmpty()) throw new AssertionError(name);
        String path=PhotoPolicy.path(date,"sample.JPG",a,0);
        if(!path.equals("Photos/2018-06-09T14-35-21.000Z--"+a.substring(7)+".jpg")
            || path.equals(PhotoPolicy.path(date,"sample.jpg",b,0))
            || !path.equals(PhotoPolicy.path(date,"renamed.jpg",a,0))
            || !PhotoPolicy.path("","a.png",a,1).equals("Photos/Undated--"+a.substring(7)+"-1.png"))
            throw new AssertionError("retry or collision");
        String shots="external_primary:Pictures/Screenshots/";
        var both=java.util.Set.of(camera,shots);
        if (!PhotoPolicy.selected(both,camera) || !PhotoPolicy.selected(both,shots)
            || PhotoPolicy.selected(both,"card:Pictures/Screenshots/")
            || !PhotoPolicy.label(shots).equals("Screenshots")
            || !PhotoPolicy.selected(java.util.Set.of(PhotoPolicy.ALL),shots))
            throw new AssertionError("multiple albums");
        for (String hidden : new String[]{"Pictures/.hidden/","App-cache/","Android/data/a/","tmp/","Pictures/cache/"})
            if (PhotoPolicy.selected(java.util.Set.of(PhotoPolicy.ALL),"external_primary:"+hidden))
                throw new AssertionError(hidden);
        System.out.println("PhotoPolicy passed");
    }
}
