package places

import (
	"slices"
	"testing"
)

func TestUnixLocations(t *testing.T) {
	for k, want := range map[string]string{"file:///tmp/a%20b+%E6%96%87": "/tmp/a b+文", "file://localhost/Users/m": "/Users/m", "~/下载": "/home/u/下载", "/tmp/x%2B": "/tmp/x%2B", "file://remote/share": "", "file:///tmp/%00x": "", "file:///tmp/%zz": "", "file:///bad?x": "", "content://vendor/x": "", "file:relative": ""} {
		got, ok := UnixAddress(k, "/home/u")
		if ok != (want != "") || got != want {
			t.Fatalf("%q: %q %t", k, got, ok)
		}
	}
	x := XDG("XDG_DOWNLOAD_DIR=\"$HOME/下载\"\nXDG_DESKTOP_DIR=\"$HOME/\"\nXDG_PICTURES_DIR=\"$(false)\"\nXDG_VIDEOS_DIR=\"/mnt/D/Videos\"\n", "/home/u")
	if len(x) != 3 || x["DOWNLOAD"] != "/home/u/下载" || x["DESKTOP"] != "" || x["VIDEOS"] != "/mnt/D/Videos" {
		t.Fatal(x)
	}
	got := LinuxMounts("1 2 3:4 / /media/u/My\\040Disk rw - vfat /dev/sdc rw\n2 1 2:2 / /mnt/x rw - proc proc rw\n2 1 2:2 / /mnt/cloud rw - fuse.sshfs cloud rw\n1 2 0:0 / /mnt/cloud rw - fuse.sshfs x rw\nbroken")
	if !slices.Equal(got, []string{"/", "/media/u/My Disk", "/mnt/cloud"}) {
		t.Fatal(got)
	}
}
