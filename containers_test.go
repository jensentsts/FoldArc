package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func makeTestISO(joliet bool) []byte {
	const block = 2048
	data := make([]byte, 24*block)
	rec := func(b []byte, sector, size uint32, flag byte, name []byte) int {
		n := (34 + len(name)) &^ 1
		b[0] = byte(n)
		binary.LittleEndian.PutUint32(b[2:], sector)
		binary.LittleEndian.PutUint32(b[10:], size)
		b[18], b[19], b[20] = 126, 9, 8
		b[25] = flag
		b[32] = byte(len(name))
		copy(b[33:], name)
		return n
	}
	desc := data[16*block:]
	desc[0] = 1
	copy(desc[1:], "CD001")
	binary.LittleEndian.PutUint16(desc[128:], block)
	rec(desc[156:], 20, block, 2, []byte{0})
	name := []byte("PHOTO.TXT;1")
	if joliet {
		copy(desc[block:2*block], desc[:block])
		desc[block] = 2
		copy(desc[block+88:], "%/E")
		name = []byte{0x56, 0xfe, 0, '.', 0, 't', 0, 'x', 0, 't'}
	}
	root := data[20*block:]
	n := rec(root, 20, block, 2, []byte{0})
	n += rec(root[n:], 21, 3, 128, name)
	rec(root[n:], 22, 2, 0, name)
	copy(data[21*block:], "hel")
	copy(data[22*block:], "lo")
	return data
}
func cpioRecord(name, value string) string {
	var buf bytes.Buffer
	buf.WriteString("070702")
	sum := 0
	for i := range value {
		sum += int(value[i])
	}
	for _, n := range []int{1, 0100644, 0, 0, 1, 0, len(value), 0, 0, 0, 0, len(name) + 1, sum} {
		fmt.Fprintf(&buf, "%08x", n)
	}
	buf.WriteString(name + "\x00")
	for buf.Len()%4 != 0 {
		buf.WriteByte(0)
	}
	buf.WriteString(value)
	for buf.Len()%4 != 0 {
		buf.WriteByte(0)
	}
	return buf.String()
}
func TestReadContainers(t *testing.T) {
	ar := fmt.Sprintf("!<arch>\n%-16s%-12d%-6d%-6d%-8s%-10d`\nhello\n", "file.txt/", 0, 0, 0, "100644", 5)
	cpio := cpioRecord("./file.txt", "hello") + cpioRecord("TRAILER!!!", "")
	ctx := context.Background()
	for _, tc := range []struct {
		file, entry string
		src         []byte
	}{
		{"base.iso", "PHOTO.TXT", makeTestISO(false)}, {"joliet.iso", "图.txt", makeTestISO(true)},
		{"pkg.deb", "file.txt", []byte(ar)}, {"data.cpio", "file.txt", []byte(cpio)},
	} {
		t.Run(tc.file, func(t *testing.T) {
			dir := t.TempDir()
			name := filepath.Join(dir, tc.file)
			must(t, os.WriteFile(name, tc.src, 0600))
			b, err := openBook(ctx, name, "")
			must(t, err)
			defer b.Close()
			if len(b.items) != 1 || b.items[0].name != tc.entry || b.total != 5 || b.formatForUpdate() != "" {
				t.Fatal("container index", b.items)
			}
			must(t, b.unpack(ctx, filepath.Join(dir, "out"), nil, false, nil))
			checkBytes(t, filepath.Join(dir, "out", tc.entry), []byte("hello"))
		})
	}
	broken := makeTestISO(false)
	broken[20*2048] = 1
	bad := filepath.Join(t.TempDir(), "invalid.iso")
	must(t, os.WriteFile(bad, broken, 0600))
	if b, err := openBook(ctx, bad, ""); err == nil {
		b.Close()
		t.Fatal("invalid ISO record")
	}
	udf := make([]byte, 32*2048)
	copy(udf[17*2048+1:], "NSR03")
	must(t, os.WriteFile(bad, udf, 0600))
	b, err := openBook(ctx, bad, "")
	must(t, err)
	defer b.Close()
	a := newApp()
	a.b = b
	a.list()
	if !a.v.IsISO || a.v.HasArchive || !a.v.MountOnly || len(b.items) > 0 {
		t.Fatal("mount only UDF")
	}
	crc := filepath.Join(t.TempDir(), "broken.cpio")
	must(t, os.WriteFile(crc, []byte(strings.Replace(cpio, "hello", "jello", 1)), 0600))
	b, err = openBook(ctx, crc, "")
	must(t, err)
	defer b.Close()
	if b.unpack(ctx, "", nil, false, nil) == nil {
		t.Fatal("ignored bad checksum")
	}
}
func TestDiscOperations(t *testing.T) {
	const file = "test ' $myArchive.iso"
	for _, platform := range []string{"windows", "darwin", "linux"} {
		var calls []string
		run := func(exe string, args ...string) (string, error) {
			calls = append(calls, strings.Join(args, " "))
			switch platform {
			case "windows":
				return "Z", nil
			case "darwin":
				return "/dev/disk43\tCD_ROM_Mode_1\t/Volumes/Hello world", nil
			default:
				if args[0] == "loop-setup" {
					return "Mapped file as /dev/loop31.", nil
				}
				return "Mounted /dev/loop31 at /media/demo", nil
			}
		}
		d, err := discOperation(platform, file, disc{}, run)
		must(t, err)
		if d.device == "" || d.folder == "" {
			t.Fatal(platform, d)
		}
		switch platform {
		case "windows":
			if strings.Contains(calls[0], file) || !strings.Contains(calls[0], "-Access ReadOnly") || d.folder != "Z:\\" {
				t.Fatal(calls, d)
			}
			removed, x := discOperation(platform, file, d, run)
			if x != nil || removed.device != "" || !strings.Contains(calls[1], "Dismount-DiskImage") {
				t.Fatal(calls)
			}
		case "darwin":
			if !strings.Contains(calls[0], "-readonly") || d.folder != "/Volumes/Hello world" {
				t.Fatal(calls, d)
			}
		case "linux":
			if !strings.Contains(calls[0], "--read-only") || !strings.HasSuffix(calls[1], "-o ro") {
				t.Fatal(calls)
			}
		}
	}
}

// The release runners create a small image with hdiutil. Only mount that
// explicit fixture, never an archive supplied to a normal go test run.
func TestSystemDisc(t *testing.T) {
	file := os.Getenv("FOLDARC_TEST_ISO")
	if file == "" {
		t.Skip("requires a generated CI image")
	}
	t.Run("reference", func(t *testing.T) { testSystemDisc(t, file) })
	t.Run("foldarc-split", func(t *testing.T) {
		dir := t.TempDir()
		readme := filepath.Join(dir, "readme.txt")
		pad := filepath.Join(dir, "pad.bin")
		must(t, os.WriteFile(readme, []byte("FoldArc"), 0600))
		must(t, os.WriteFile(pad, make([]byte, 1<<20), 0600))
		out := filepath.Join(dir, "foldarc.iso")
		must(t, packVolumes(context.Background(), []string{readme, pad}, out, "normal", "", 128<<10, nil))
		testSystemDisc(t, out+".001")
	})
}
func testSystemDisc(t *testing.T, file string) {
	a := newApp()
	b, err := openBook(context.Background(), file, "")
	must(t, err)
	a.cfg.Reveal = false
	a.b = b
	a.list()
	defer a.shutdown()
	if !a.v.IsISO || a.v.MountOnly || len(b.items) == 0 {
		t.Fatal("image did not index")
	}
	attempt := func(eject bool) {
		a.manageDisc(eject)
		for a.v.Busy {
			select {
			case fn := <-a.update:
				fn()
			case <-time.After(70 * time.Second):
				t.Fatal("disk operation timed out")
			}
		}
		if a.v.Failed || a.v.Mounted == eject {
			t.Fatal(a.v.Status)
		}
	}
	attempt(false)
	defer attempt(true)
	if a.v.Result == "" {
		t.Fatal("missing mount point")
	}
	checkBytes(t, filepath.Join(a.v.Result, "readme.txt"), []byte("FoldArc"))
}
