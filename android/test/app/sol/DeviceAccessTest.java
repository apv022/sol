package app.sol;

public class DeviceAccessTest {
    public static void main(String[] args) {
        for (String app : new String[]{"notes", "files", "reader"}) {
            String base = "http://" + app + ".localhost:7777";
            if (!DeviceAccess.eligible(app, app, true, false, true, true)
                    || !DeviceAccess.microphone(base+"/",base,7777,new String[]{"audio"},"audio")
                    || SharePolicy.request(base+"/", "/raw?path=item",7777,app)==null) throw new AssertionError(app);
            if (DeviceAccess.eligible(app,app,true,false,false,true)
                    || DeviceAccess.current(app,base+"/",7777,1,2,1,1)
                    || DeviceAccess.current(app,base+"/",7777,1,1,1,2)
                    || DeviceAccess.eligible(app,app,true,true,true,true)
                    || DeviceAccess.eligible(app,app,true,false,true,false)
                    || DeviceAccess.eligible(app,"other",true,false,true,true)
                    || DeviceAccess.microphone(base+"/",base,7777,new String[]{"audio","camera"},"audio")
                    || DeviceAccess.microphone(base+"/","http://other.localhost:7777",7777,new String[]{"audio"},"audio"))
                throw new AssertionError("permission bypass");
            for (String url : new String[]{"http://other.localhost:7777/raw?path=a", "http://evil@"+app+".localhost:7777/raw?path=a",
                    "https://example.com/raw?path=a","/_sol/actions","/raw?path=a&path=b","/raw?path=a#x"})
                if (SharePolicy.request(base+"/",url,7777,app)!=null) throw new AssertionError(url);
        }
        for (String url : new String[]{"http://service.host.localhost:7777/", "http://notes.123.paired-app.localhost:7777/",
                "http://localhost:7777/", "http://files.localhost:7777@evil/", "https://reader.localhost:7777/"})
            if (DeviceAccess.app(url,7777)!=null) throw new AssertionError(url);
        System.out.println("DeviceAccess OK");
    }
}
