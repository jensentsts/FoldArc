"""Verify the native FileManager1 request on a private dbus-run-session bus."""
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import threading
from urllib.parse import unquote, urlsplit

import dbus
import dbus.service
from dbus.mainloop.glib import DBusGMainLoop
from gi.repository import GLib


SERVICE = "org.freedesktop.FileManager1"


class Receiver(dbus.service.Object):
    @dbus.service.method(SERVICE, in_signature="ass", out_signature="")
    def ShowItems(self, uris, startup_id):
        self.received.append(([str(uri) for uri in uris], str(startup_id)))


def main(command):
    if not os.environ.get("DBUS_SESSION_BUS_ADDRESS"):
        raise SystemExit("Use dbus-run-session")
    DBusGMainLoop(set_as_default=True)
    bus = dbus.SessionBus()
    name = dbus.service.BusName(SERVICE, bus=bus, do_not_queue=True)
    receiver = Receiver(name, "/org/freedesktop/FileManager1")
    receiver.received = []
    loop = GLib.MainLoop()
    thread = threading.Thread(target=loop.run, daemon=True)
    thread.start()
    try:
        with tempfile.TemporaryDirectory() as directory:
            item = Path(directory) / "文 件' #?%$;[].txt"
            item.write_text("FoldArc")
            env = dict(os.environ, FOLDARC_TEST_SHOW_ITEM=str(item))
            subprocess.run(command, check=True, env=env, timeout=90)
            (([uri], startup),) = receiver.received
            target = urlsplit(uri)
            assert target.scheme == "file" and not target.netloc
            assert not (target.query or target.fragment or startup)
            assert unquote(target.path) == str(item)
            print("FileManager1.ShowItems round trip passed")
    finally:
        loop.quit()
        thread.join(2)


if __name__ == "__main__":
    main(sys.argv[1:])
