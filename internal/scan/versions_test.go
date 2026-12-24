package scan

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DataDog/tare/internal/elf/elftest"
	"github.com/DataDog/tare/internal/rootfs"
)

func TestRunVersionMismatch(t *testing.T) {
	t.Setenv("LD_LIBRARY_PATH", "")

	app := elftest.Build(t, elftest.File{
		Needed: []string{"libc.so.6"},
		Needs:  []elftest.Need{{Lib: "libc.so.6", Versions: []string{"GLIBC_2.38"}}},
	})
	libc := elftest.Build(t, elftest.File{Defines: []string{"GLIBC_2.31"}})

	var jar bytes.Buffer
	zw := zip.NewWriter(&jar)
	w, err := zw.Create("native/libapp.so")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(app); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	for path, data := range map[string][]byte{
		"app/app":       app,
		"app/app.jar":   jar.Bytes(),
		"lib/libc.so.6": libc,
	} {
		full := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	fsys := rootfs.New(root, "/")

	report, err := Run([]string{"/app"}, Options{FS: fsys, NoRuntime: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.Summary.Errors != 2 || report.Summary.OK != 0 {
		t.Errorf("summary = %+v, want 2 errors and 0 ok", report.Summary)
	}

	var out strings.Builder
	PrintReport(&out, report, "")
	jarEntryPath := jarEntry{JarPath: "/app/app.jar", EntryName: "native/libapp.so"}.displayPath()
	for _, want := range []string{
		"/app/app: FAIL (aarch64)\n",
		"  libc.so.6 => /lib/libc.so.6: version GLIBC_2.38 not found (required by /app/app)\n",
		"  libc.so.6 => /lib/libc.so.6: version GLIBC_2.38 not found (required by " + jarEntryPath + ")\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("report doesn't contain %q:\n%s", want, out.String())
		}
	}

	ignore, err := ParseIgnorePattern("libc.so.6")
	if err != nil {
		t.Fatal(err)
	}
	report, err = Run([]string{"/app"}, Options{FS: fsys, NoRuntime: true, Ignore: []IgnorePattern{ignore}})
	if err != nil {
		t.Fatal(err)
	}
	if report.Summary.Errors != 0 {
		t.Errorf("with libc.so.6 ignored: %d errors, want 0", report.Summary.Errors)
	}
}
