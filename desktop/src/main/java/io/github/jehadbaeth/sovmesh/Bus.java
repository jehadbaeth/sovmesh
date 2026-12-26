package io.github.jehadbaeth.sovmesh;

import java.util.List;
import java.util.Map;
import org.freedesktop.dbus.Struct;
import org.freedesktop.dbus.Tuple;
import org.freedesktop.dbus.annotations.DBusInterfaceName;
import org.freedesktop.dbus.annotations.Position;
import org.freedesktop.dbus.exceptions.DBusException;
import org.freedesktop.dbus.interfaces.DBusInterface;
import org.freedesktop.dbus.messages.DBusSignal;
import org.freedesktop.dbus.types.UInt32;
import org.freedesktop.dbus.types.Variant;

/** What Linux desktops expect of an icon near the clock. In Java, because the
 * D-Bus library reads the exact types from these declarations. */
public final class Bus {
    private Bus() {}

    /** Lets a second start of the app reach the first one. */
    @DBusInterfaceName("io.github.jehadbaeth.sovmesh.App")
    public interface App extends DBusInterface {
        void Open();
    }

    @DBusInterfaceName("org.freedesktop.Notifications")
    public interface Notifications extends DBusInterface {
        UInt32 Notify(String app, UInt32 replaces, String icon, String title, String text, List<String> actions, Map<String, Variant<?>> hints, int timeout);
    }

    @DBusInterfaceName("org.kde.StatusNotifierWatcher")
    public interface Watcher extends DBusInterface {
        void RegisterStatusNotifierItem(String service);
    }

    public static final class Picture extends Struct {
        @Position(0) public final int width;
        @Position(1) public final int height;
        @Position(2) public final byte[] argb;

        public Picture(int width, int height, byte[] argb) {
            this.width = width;
            this.height = height;
            this.argb = argb;
        }
    }

    public static final class ToolTip extends Struct {
        @Position(0) public final String icon;
        @Position(1) public final List<Picture> pictures;
        @Position(2) public final String title;
        @Position(3) public final String text;

        public ToolTip(String icon, List<Picture> pictures, String title, String text) {
            this.icon = icon;
            this.pictures = pictures;
            this.title = title;
            this.text = text;
        }
    }

    @DBusInterfaceName("org.kde.StatusNotifierItem")
    public interface Item extends DBusInterface {
        void Activate(int x, int y);
        void SecondaryActivate(int x, int y);
        void ContextMenu(int x, int y);
        void Scroll(int delta, String orientation);

        final class NewToolTip extends DBusSignal {
            public NewToolTip(String path) throws DBusException { super(path); }
        }
    }

    public static final class Node extends Struct {
        @Position(0) public final int id;
        @Position(1) public final Map<String, Variant<?>> properties;
        @Position(2) public final List<Variant<?>> children;

        public Node(int id, Map<String, Variant<?>> properties, List<Variant<?>> children) {
            this.id = id;
            this.properties = properties;
            this.children = children;
        }
    }

    public static final class Layout<A, B> extends Tuple {
        @Position(0) public final A revision;
        @Position(1) public final B root;

        public Layout(A revision, B root) {
            this.revision = revision;
            this.root = root;
        }
    }

    public static final class Properties extends Struct {
        @Position(0) public final int id;
        @Position(1) public final Map<String, Variant<?>> properties;

        public Properties(int id, Map<String, Variant<?>> properties) {
            this.id = id;
            this.properties = properties;
        }
    }

    @DBusInterfaceName("com.canonical.dbusmenu")
    public interface Menu extends DBusInterface {
        Layout<UInt32, Node> GetLayout(int parent, int depth, List<String> names);
        List<Properties> GetGroupProperties(List<Integer> ids, List<String> names);
        Variant<?> GetProperty(int id, String name);
        void Event(int id, String event, Variant<?> data, UInt32 time);
        boolean AboutToShow(int id);

        final class LayoutUpdated extends DBusSignal {
            public final UInt32 revision;
            public final int parent;

            public LayoutUpdated(String path, UInt32 revision, int parent) throws DBusException {
                super(path, revision, parent);
                this.revision = revision;
                this.parent = parent;
            }
        }
    }
}
