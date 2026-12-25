package app.sol;

import java.util.Arrays;
import java.util.List;

public final class MenuPinsTest {
    private static String reopen(String saved) {
        MenuPins p = new MenuPins(saved);
        List<String> apps = Arrays.asList("reader", "notes", "camera");
        apps.sort((x,y) -> p.compare(x, x, y, y));
        return String.join(",", apps);
    }

    public static void main(String[] args) {
        MenuPins p = new MenuPins("reader,notes");
        String cached = reopen(p.save());
        String oldKey = p.signature("same app list, names and icon bytes");
        p.change("notes", true);
        if (oldKey.equals(new MenuPins(p.save()).signature("same app list, names and icon bytes"))) throw new AssertionError("stale cache");
        if (!cached.equals("reader,notes,camera") || !reopen(p.save()).equals("notes,reader,camera"))
            throw new AssertionError("pin-only reorder");
        p.change("reader", false);
        if (!reopen(p.save()).equals("notes,camera,reader") || !reopen("gone,notes,notes,host:foo").equals("notes,camera,reader")
                || new MenuPins("").compare("alpha","same","beta","Same") >= 0) throw new AssertionError();
        String host = "host:0123456789abcdef:thoth";
        p = new MenuPins("host:bad:thoth,thoth,native:reader," + host);
        p.change(host, true);
        if (!new MenuPins(p.save()).save().equals(host + ",thoth,native:reader"))
            throw new AssertionError("same app on different devices");
        System.out.println("MenuPins OK");
    }
}
