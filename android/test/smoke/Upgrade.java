package app.sol.review;
import android.app.Activity;
import android.app.Instrumentation;
import android.content.Intent;
import android.os.Bundle;
import android.view.View;
import android.webkit.WebView;
import java.lang.reflect.*;
public class Upgrade extends Instrumentation {
    Activity a;
    Object sw;
    WebView w;
    String mode,commit;
    public void onCreate(Bundle args) { super.onCreate(args);mode=args.getString("media");commit=args.getString("commit");start(); }
    private Object field(Object x,String name) throws Exception {
        Field f=x.getClass().getDeclaredField(name); f.setAccessible(true); return f.get(x);
    }
    private void open() {
        try {
            sw=field(a,"sw");
            Method m=sw.getClass().getDeclaredMethod("build");m.setAccessible(true);m.invoke(sw);
            w=(WebView)field(sw,"web");
            ((View)field(a,"setup")).setVisibility(View.GONE);
            w.setVisibility(View.VISIBLE);
            w.loadUrl("http://localhost:7777/#/apps");
        }catch(Exception e){throw new RuntimeException(e);}
    }
    String result;
    private synchronized void got(String v){result=v;notifyAll();}
    private synchronized String eval(String expr)throws Exception {
        result=null;a.runOnUiThread(()->w.evaluateJavascript(expr,this::got));
        if(result==null)wait(35000);
        return result;
    }
    void report(String state) throws Exception {
        String data=eval("JSON.stringify([location.host,document.title,innerWidth,innerHeight,document.documentElement.style.getPropertyValue('--sol-inset-top'),document.querySelectorAll('header nav ul a').length])");
        Bundle out=new Bundle();
        out.putString("view",state+" "+data+" web "+w.getLeft()+","+w.getTop()+" "+w.getWidth()+"x"+w.getHeight()+" insets "+field(sw,"insTop")+","+field(sw,"insBottom")+" window "+((View)w.getParent()).getHeight());
        sendStatus(0,out);
    }
    void await(String condition) throws Exception {
        for(int i=0;i<80;i++){
            if("true".equals(eval("!!("+condition+")")))return;
            Thread.sleep(300);
            if(i==15)report("waiting");
        }
        report("failed");
        throw new Exception("Missing "+condition);
    }
    void tap(String selector)throws Exception{
        String e="document.querySelector('"+selector+"')";
        await(e);
        String value=eval("(function(e){e.scrollIntoView({block:'center'});var r=e.getBoundingClientRect(),x=r.left+r.width/2,y=r.top+r.height/2;if(!e.contains(document.elementFromPoint(x,y)))return null;return [x*devicePixelRatio,y*devicePixelRatio]})("+e+")");
        org.json.JSONArray xy=new org.json.JSONArray(value);
        int[] loc=new int[2];
        runOnMainSync(()->w.getLocationOnScreen(loc));
        float x=loc[0]+(float)xy.getDouble(0), y=loc[1]+(float)xy.getDouble(1);
        long now=android.os.SystemClock.uptimeMillis();
        sendPointerSync(android.view.MotionEvent.obtain(now,now,0,x,y,0));
        sendPointerSync(android.view.MotionEvent.obtain(now,now+35,1,x,y,0));
        Thread.sleep(750);
    }
    void check(String name)throws Exception{
        report(name);
        int top=(int)field(sw,"insTop"),bottom=(int)field(sw,"insBottom");
        if(top<=0||w.getTop()!=top||w.getBottom()>((View)w.getParent()).getHeight()-bottom)throw new Exception("insets");
        await("document.documentElement.scrollWidth<=innerWidth");
    }
    public void onStart() {
        try {
            if(mode!=null){
                android.content.Context c=getTargetContext();
                Method m=c.getClassLoader().loadClass("app.sol.PhotoMedia").getDeclaredMethod("access",android.content.Context.class);
                m.setAccessible(true);
                int access=(int)m.invoke(null,c);
                if(access!=("selected".equals(mode)?4:0))throw new Exception("access "+access);
            }else{
                a=startActivitySync(new Intent().setClassName("app.sol","app.sol.MainActivity").addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
                runOnMainSync(this::open);
                Thread.sleep(3500); report("drawer");
                tap("[data-instance=git] a.btn");
                await("location.host.includes('.paired-app.localhost:') && document.querySelector('a[href=\"/orchard\"]')");
                check("git");
                for(String h:new String[]{"new","admin","tokens"}) {
                    tap("a[href=\"/-/"+h+"\"]");
                    await("location.pathname=='/-/"+h+"' && document.readyState=='complete'");
                    check(h);
                }
                tap("a[href=\"/\"]");
                tap("a[href=\"/orchard\"]");
                tap("a[href=\"/orchard/commit/"+commit+"\"]");
                await("document.body.innerText.includes('Synthetic commit')");
                a.runOnUiThread(()->a.setRequestedOrientation(0)); Thread.sleep(3000);check("rotated");
                a.runOnUiThread(()->w.loadUrl("http://localhost:7777/"));Thread.sleep(3000);report("home");
                if(w.getTop()!=0)throw new Exception("double inset");
            }
            Bundle out=new Bundle();out.putString("passed",mode==null?"viewport":mode);sendStatus(0,out);
            finish(Activity.RESULT_OK,new Bundle());
        } catch(Throwable e){Bundle out=new Bundle();out.putString("failure",e.toString());finish(Activity.RESULT_CANCELED,out);}
    }
}
