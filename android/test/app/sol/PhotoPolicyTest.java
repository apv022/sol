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
        String path=PhotoPolicy.path("device",123456789,"sample.jpg",a);
        if(!path.startsWith("Photos/device/1970/01/02/") || path.equals(PhotoPolicy.path("device",123456789,"sample.jpg",b))
          || !path.equals(PhotoPolicy.path("device",123456789,"sample.jpg",a))) throw new AssertionError("retry or collision");
        System.out.println("PhotoPolicy passed");
    }
}
