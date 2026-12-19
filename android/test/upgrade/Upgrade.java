package app.sol.review;
import android.app.*;
import android.content.*;
import android.os.Bundle;
public class Upgrade extends Instrumentation {
 String digest; public void onCreate(Bundle args){digest=args.getString("digest");super.onCreate(args); start();}
 public void onStart(){
  try{
   Activity a=startActivitySync(new Intent().setClassName("app.sol","app.sol.MainActivity").addFlags(Intent.FLAG_ACTIVITY_NEW_TASK));
   Class<?> c=a.getClassLoader().loadClass("app.sol.UpdateInstaller");
   java.lang.reflect.Method open=c.getDeclaredMethod("open",Activity.class,String.class,String.class); open.setAccessible(true);
   open.invoke(null,a,"sol",digest);
   Thread.sleep(10000);
   finish(0,new Bundle());
  } catch(Exception e){throw new RuntimeException(e);}
 }
}
