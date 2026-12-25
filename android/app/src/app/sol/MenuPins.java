package app.sol;

import java.util.ArrayList;
import java.util.List;

/** Sol's device-local long-press order is independent of home screen placement. */
final class MenuPins {
    private final List<String> order = new ArrayList<>();

    MenuPins(String saved) {
        for (String id : saved.split(",")) if (id.matches("(host:[0-9a-f]{16}:|native:)?[a-z][a-z0-9-]{1,31}") && !order.contains(id)) order.add(id);
    }

    String save() { return String.join(",", order); }
    String signature(String inventory) { return "pins=" + save() + ";" + inventory; }
    boolean pinned(String id) { return order.contains(id); }
    void change(String id, boolean first) {
        order.remove(id);
        if (first) order.add(0, id);
    }

    int compare(String a, String name, String b, String other) {
        int i = order.indexOf(a), j = order.indexOf(b);
        if (i != j) return i < 0 ? 1 : j < 0 ? -1 : Integer.compare(i, j);
        int byName = name.compareToIgnoreCase(other);
        return byName != 0 ? byName : a.compareTo(b);
    }
}
