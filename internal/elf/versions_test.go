package elf

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/DataDog/tare/internal/elf/elftest"
	"github.com/DataDog/tare/internal/rootfs"
)

const (
	testLoader = "/lib/ld-linux-aarch64.so.1"
	testMusl   = "/lib/ld-musl-aarch64.so.1"
)

func buildRootFS(t *testing.T, files map[string]elftest.File) rootfs.FS {
	t.Helper()
	dir := t.TempDir()
	for path, f := range files {
		full := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, elftest.Build(t, f), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return rootfs.New(root, "/")
}

func needs(lib string, versions ...string) []elftest.Need {
	return []elftest.Need{{Lib: lib, Versions: versions}}
}

func TestDepsSymbolVersions(t *testing.T) {
	loader := elftest.File{Defines: []string{"GLIBC_2.17"}}
	libc := elftest.File{Defines: []string{"GLIBC_2.17", "GLIBC_2.31"}}

	tests := []struct {
		name  string
		files map[string]elftest.File
		want  []Dep
	}{
		{
			name: "all versions defined",
			files: map[string]elftest.File{
				"/app":           {Interp: testLoader, Needed: []string{"libc.so.6"}, Needs: needs("libc.so.6", "GLIBC_2.17", "GLIBC_2.31")},
				"/lib/libc.so.6": libc,
				testLoader:       loader,
			},
			want: []Dep{{Name: "libc.so.6", Resolved: "/lib/libc.so.6", Status: DepOK}},
		},
		{
			name: "program needs a newer libc",
			files: map[string]elftest.File{
				"/app":           {Interp: testLoader, Needed: []string{"libc.so.6"}, Needs: needs("libc.so.6", "GLIBC_2.17", "GLIBC_2.34", "GLIBC_2.36")},
				"/lib/libc.so.6": libc,
				testLoader:       loader,
			},
			want: []Dep{{
				Name: "libc.so.6", Resolved: "/lib/libc.so.6", Status: DepVersionMismatch,
				MissingVersions: []MissingVersion{{"GLIBC_2.34", "/app"}, {"GLIBC_2.36", "/app"}},
			}},
		},
		{
			name: "library needs a newer libc",
			files: map[string]elftest.File{
				"/app":                {Interp: testLoader, Needed: []string{"libstdc++.so.6", "libc.so.6"}, Needs: needs("libc.so.6", "GLIBC_2.17")},
				"/lib/libstdc++.so.6": {Needed: []string{"libc.so.6"}, Needs: needs("libc.so.6", "GLIBC_2.38")},
				"/lib/libc.so.6":      libc,
				testLoader:            loader,
			},
			want: []Dep{
				{
					Name: "libc.so.6", Resolved: "/lib/libc.so.6", Status: DepVersionMismatch,
					MissingVersions: []MissingVersion{{"GLIBC_2.38", "/lib/libstdc++.so.6"}},
				},
				{Name: "libstdc++.so.6", Resolved: "/lib/libstdc++.so.6", Status: DepOK},
			},
		},
		{
			name: "libc needs a newer loader",
			files: map[string]elftest.File{
				"/app":           {Interp: testLoader, Needed: []string{"libc.so.6"}},
				"/lib/libc.so.6": {Needed: []string{"ld-linux-aarch64.so.1"}, Needs: needs("ld-linux-aarch64.so.1", "GLIBC_2.35")},
				testLoader:       loader,
			},
			want: []Dep{
				{
					Name: "ld-linux-aarch64.so.1", Resolved: testLoader, Status: DepVersionMismatch,
					MissingVersions: []MissingVersion{{"GLIBC_2.35", "/lib/libc.so.6"}},
				},
				{Name: "libc.so.6", Resolved: "/lib/libc.so.6", Status: DepOK},
			},
		},
		{
			name: "weak requirement",
			files: map[string]elftest.File{
				"/app": {Interp: testLoader, Needed: []string{"libc.so.6"}, Needs: []elftest.Need{
					{Lib: "libc.so.6", Versions: []string{"GLIBC_2.38"}, Weak: true},
				}},
				"/lib/libc.so.6": libc,
				testLoader:       loader,
			},
			want: []Dep{{Name: "libc.so.6", Resolved: "/lib/libc.so.6", Status: DepOK}},
		},
		{
			name: "library defines no versions",
			files: map[string]elftest.File{
				"/app":             {Interp: testLoader, Needed: []string{"libfoo.so.1"}, Needs: needs("libfoo.so.1", "FOO_2")},
				"/lib/libfoo.so.1": {},
				testLoader:         loader,
			},
			want: []Dep{{Name: "libfoo.so.1", Resolved: "/lib/libfoo.so.1", Status: DepOK}},
		},
		{
			name: "missing library is reported once, as missing",
			files: map[string]elftest.File{
				"/app":     {Interp: testLoader, Needed: []string{"libfoo.so.1"}, Needs: needs("libfoo.so.1", "FOO_2")},
				testLoader: loader,
			},
			want: []Dep{{Name: "libfoo.so.1", Status: DepMissing}},
		},
		{
			name: "musl program",
			files: map[string]elftest.File{
				"/app":             {Interp: testMusl, Needed: []string{"libfoo.so.1"}, Needs: needs("libfoo.so.1", "FOO_2")},
				"/lib/libfoo.so.1": {Defines: []string{"FOO_1"}},
				testMusl:           {},
			},
			want: []Dep{{Name: "libfoo.so.1", Resolved: "/lib/libfoo.so.1", Status: DepOK}},
		},
		{
			name: "musl library",
			files: map[string]elftest.File{
				"/app":                        {Needed: []string{"libfoo.so.1", "libc.musl-aarch64.so.1"}, Needs: needs("libfoo.so.1", "FOO_2")},
				"/lib/libfoo.so.1":            {Defines: []string{"FOO_1"}},
				"/lib/libc.musl-aarch64.so.1": {},
			},
			want: []Dep{
				{Name: "libc.musl-aarch64.so.1", Resolved: "/lib/libc.musl-aarch64.so.1", Status: DepOK},
				{Name: "libfoo.so.1", Resolved: "/lib/libfoo.so.1", Status: DepOK},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Deps(buildRootFS(t, tt.files), "/app", "")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Deps, tt.want) {
				t.Errorf("Deps =\n  %+v\nwant\n  %+v", got.Deps, tt.want)
			}
		})
	}
}

// libb.so and libdeep.so would each find a different libz.so.1. libb.so is a
// direct dependency, so it's loaded before libdeep.so and its copy wins.
func TestDepsLoadOrder(t *testing.T) {
	fsys := buildRootFS(t, map[string]elftest.File{
		"/app":            {Needed: []string{"liba.so", "libb.so"}},
		"/lib/liba.so":    {Needed: []string{"libdeep.so"}},
		"/lib/libdeep.so": {Needed: []string{"libz.so.1"}, Runpath: "/deep"},
		"/lib/libb.so":    {Needed: []string{"libz.so.1"}, Runpath: "/b"},
		"/deep/libz.so.1": {},
		"/b/libz.so.1":    {},
	})

	// Repeat to catch dependence on map iteration order.
	for range 50 {
		got, err := Deps(fsys, "/app", "")
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range got.Deps {
			if d.Name == "libz.so.1" && d.Resolved != "/b/libz.so.1" {
				t.Fatalf("libz.so.1 resolved to %s, want /b/libz.so.1 (breadth-first)", d.Resolved)
			}
		}
	}
}

// $ORIGIN is the directory of the real file, not of a symlink to it.
func TestDepsOriginThroughSymlink(t *testing.T) {
	dir := t.TempDir()
	for name, f := range map[string]elftest.File{
		"opt/v1/bin/app":       {Needed: []string{"libfoo.so"}, Runpath: "$ORIGIN/../lib"},
		"opt/v1/lib/libfoo.so": {},
	} {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, elftest.Build(t, f), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/opt/v1/bin", filepath.Join(dir, "current")); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	got, err := Deps(rootfs.New(root, "/"), "/current/app", "")
	if err != nil {
		t.Fatal(err)
	}
	want := []Dep{{Name: "libfoo.so", Resolved: "/opt/v1/lib/libfoo.so", Status: DepOK}}
	if !reflect.DeepEqual(got.Deps, want) {
		t.Errorf("Deps = %+v, want %+v", got.Deps, want)
	}
}
