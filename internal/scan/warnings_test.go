package scan

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/DataDog/tare/internal/rootfs"
)

// Inject a deterministic ReadDir failure so the test works even when run
// by root (where chmod-based permission tests would not reliably fail).
type deniedRoot struct {
	*rootfs.Root
}

func (r deniedRoot) FS() fs.FS { return deniedWalkFS{FS: r.Root.FS()} }

type deniedWalkFS struct {
	fs.FS
}

func (f deniedWalkFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if name == "/app/locked" {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrPermission}
	}
	return fs.ReadDir(f.FS, name)
}

func TestRunPreservesDiscoveryWarnings(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "app", "locked"), 0o755); err != nil {
		t.Fatal(err)
	}
	root := deniedRoot{Root: openTestRoot(t, dir)}
	runtimeIgnore, err := ParseIgnorePattern("/etc/passwd")
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name      string
		noRuntime bool
		ignore    []IgnorePattern
		wantCount int
	}{
		{"with runtime checks", false, nil, 1 + len(runtimeFiles)},
		{"without runtime checks", true, nil, 1},
		{"with ignored runtime warning", false, []IgnorePattern{runtimeIgnore}, len(runtimeFiles)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report, err := Run([]string{"/app"}, Options{
				FS: root, NoRuntime: tt.noRuntime, Ignore: tt.ignore,
			})
			if err != nil {
				t.Fatal(err)
			}
			want := Warning{Path: "/app/locked", Message: "permission denied — contents not scanned"}
			found := false
			for _, w := range report.Warnings {
				if w == want {
					found = true
				}
				if len(tt.ignore) > 0 && w.Path == "/etc/passwd" {
					t.Errorf("ignored runtime warning still present: %+v", w)
				}
			}
			if !found {
				t.Errorf("missing discovery warning: %+v", report.Warnings)
			}
			if len(report.Warnings) != tt.wantCount || report.Summary.Warnings != tt.wantCount {
				t.Errorf("warnings = %d, summary = %d, want %d",
					len(report.Warnings), report.Summary.Warnings, tt.wantCount)
			}
		})
	}
}
