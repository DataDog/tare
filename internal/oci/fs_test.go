package oci

import (
	"archive/tar"
	"io/fs"
	"syscall"
	"testing"
)

func TestFSStatReturnsMetadata(t *testing.T) {
	tl := newTestLayout(t)
	l := tl.build([]layerEntry{
		{Name: "file.txt", Content: []byte("data"), Mode: 0o644, UID: 1000, GID: 2000},
	})

	dest := t.TempDir()
	result, err := l.Extract(dest, "linux", "amd64")
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	defer result.Root.Close()

	fsys := NewFS(result, "/")

	info, err := fsys.Stat("/file.txt")
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}

	if info.Mode().Perm() != 0o644 {
		t.Errorf("mode = %o, want 644", info.Mode().Perm())
	}

	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("Sys() did not return *syscall.Stat_t")
	}
	if stat.Uid != 1000 || stat.Gid != 2000 {
		t.Errorf("uid/gid = %d/%d, want 1000/2000", stat.Uid, stat.Gid)
	}
}

func TestFSReadFile(t *testing.T) {
	tl := newTestLayout(t)
	l := tl.build([]layerEntry{
		{Name: "hello.txt", Content: []byte("hello from oci"), Mode: 0o644},
	})

	dest := t.TempDir()
	result, err := l.Extract(dest, "linux", "amd64")
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	defer result.Root.Close()

	fsys := NewFS(result, "/")

	data, err := fsys.ReadFile("/hello.txt")
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(data) != "hello from oci" {
		t.Errorf("content = %q, want %q", data, "hello from oci")
	}
}

func TestFSOpenReaderAt(t *testing.T) {
	tl := newTestLayout(t)
	content := []byte("0123456789abcdef")
	l := tl.build([]layerEntry{
		{Name: "data.bin", Content: content, Mode: 0o644},
	})

	dest := t.TempDir()
	result, err := l.Extract(dest, "linux", "amd64")
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	defer result.Root.Close()

	fsys := NewFS(result, "/")

	f, err := fsys.Open("/data.bin")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer f.Close()

	buf := make([]byte, 4)
	n, err := f.ReadAt(buf, 10)
	if err != nil {
		t.Fatalf("ReadAt: %v", err)
	}
	if n != 4 || string(buf) != "abcd" {
		t.Errorf("ReadAt(10) = %q, want %q", buf[:n], "abcd")
	}
}

func TestFSLstat(t *testing.T) {
	tl := newTestLayout(t)
	l := tl.build([]layerEntry{
		{Name: "target.txt", Content: []byte("real"), Mode: 0o644},
		{Name: "link.txt", Type: tar.TypeSymlink, Linkname: "target.txt"},
	})

	dest := t.TempDir()
	result, err := l.Extract(dest, "linux", "amd64")
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	defer result.Root.Close()

	fsys := NewFS(result, "/")

	info, err := fsys.Lstat("/link.txt")
	if err != nil {
		t.Fatalf("Lstat: %v", err)
	}
	if info.Mode()&fs.ModeSymlink == 0 {
		t.Error("Lstat should report symlink mode")
	}

	info, err = fsys.Stat("/link.txt")
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		t.Error("Stat should follow symlink")
	}
}

func TestFSWalkDirStatUsesMetadata(t *testing.T) {
	tl := newTestLayout(t)
	l := tl.build([]layerEntry{
		{Name: "file.txt", Content: []byte("data"), Mode: 0o644, UID: 42, GID: 42},
	})

	dest := t.TempDir()
	result, err := l.Extract(dest, "linux", "amd64")
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	defer result.Root.Close()

	fsys := NewFS(result, "/")
	walkFS := fsys.FS()

	// Stat through the walk FS should return metadata.
	info, err := walkFS.(fs.StatFS).Stat("/file.txt")
	if err != nil {
		t.Fatalf("walkFS.Stat: %v", err)
	}

	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("walkFS.Stat Sys() did not return *syscall.Stat_t")
	}
	if stat.Uid != 42 {
		t.Errorf("walkFS.Stat uid = %d, want 42", stat.Uid)
	}
}

func TestFSStatInodes(t *testing.T) {
	tl := newTestLayout(t)
	l := tl.build([]layerEntry{
		{Name: "a", Content: []byte("a"), Mode: 0o644},
		{Name: "b", Content: []byte("b"), Mode: 0o644},
		{Name: "a-hardlink", Type: tar.TypeLink, Linkname: "a"},
		{Name: "a-symlink", Type: tar.TypeSymlink, Linkname: "a"},
	})

	result, err := l.Extract(t.TempDir(), "linux", "amd64")
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	defer result.Root.Close()

	fsys := NewFS(result, "/")
	inode := func(name string) uint64 {
		t.Helper()
		info, err := fsys.Stat(name)
		if err != nil {
			t.Fatalf("Stat(%s): %v", name, err)
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			t.Fatalf("Stat(%s).Sys() did not return *syscall.Stat_t", name)
		}
		return stat.Ino
	}

	a, b := inode("/a"), inode("/b")
	if a == 0 || b == 0 {
		t.Errorf("inodes = %d, %d, want non-zero", a, b)
	}
	if a == b {
		t.Errorf("distinct files share inode %d", a)
	}
	if got := inode("/a-hardlink"); got != a {
		t.Errorf("hardlink inode = %d, want %d", got, a)
	}
	if got := inode("/a-symlink"); got != a {
		t.Errorf("symlink target inode = %d, want %d", got, a)
	}
}

// Paths that go through a symlinked directory must report the image's modes,
// not the on-disk ones.
func TestFSMetadataThroughSymlinkedDir(t *testing.T) {
	tl := newTestLayout(t)
	l := tl.build([]layerEntry{
		{Name: "usr/bin/", Type: tar.TypeDir, Mode: 0o755},
		{Name: "usr/bin/tool", Content: []byte("x"), Mode: 0o555, UID: 1000},
		{Name: "bin", Type: tar.TypeSymlink, Linkname: "usr/bin"},
		{Name: "absbin", Type: tar.TypeSymlink, Linkname: "/usr/bin"},
	})
	result, err := l.Extract(t.TempDir(), "linux", "amd64")
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	defer result.Root.Close()
	fsys := NewFS(result, "/")

	for _, p := range []string{"/usr/bin/tool", "/bin/tool", "/absbin/tool"} {
		for name, stat := range map[string]func(string) (fs.FileInfo, error){"Stat": fsys.Stat, "Lstat": fsys.Lstat} {
			info, err := stat(p)
			if err != nil {
				t.Errorf("%s(%s): %v", name, p, err)
				continue
			}
			if got := info.Mode().Perm(); got != 0o555 {
				t.Errorf("%s(%s) mode = %o, want 555", name, p, got)
			}
			if uid := info.Sys().(*syscall.Stat_t).Uid; uid != 1000 {
				t.Errorf("%s(%s) uid = %d, want 1000", name, p, uid)
			}
		}
	}
}

func TestFSLstatTrailingSlash(t *testing.T) {
	tl := newTestLayout(t)
	l := tl.build([]layerEntry{
		{Name: "real/", Type: tar.TypeDir, Mode: 0o750},
		{Name: "link", Type: tar.TypeSymlink, Linkname: "/real"},
	})
	result, err := l.Extract(t.TempDir(), "linux", "amd64")
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	defer result.Root.Close()
	fsys := NewFS(result, "/")

	for _, p := range []string{"/real/", "/link/"} {
		info, err := fsys.Lstat(p)
		if err != nil {
			t.Errorf("Lstat(%s): %v", p, err)
			continue
		}
		if !info.IsDir() || info.Mode().Perm() != 0o750 {
			t.Errorf("Lstat(%s) mode = %v, want drwxr-x---", p, info.Mode())
		}
	}
	info, err := fsys.Lstat("/link")
	if err != nil || info.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("Lstat(/link) = %v, %v; want a symlink", info, err)
	}
}
