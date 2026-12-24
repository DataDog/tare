// Package elf provides ELF binary analysis for shared library dependency
// resolution and binary metadata extraction.
package elf

import (
	"debug/elf"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/DataDog/tare/internal/rootfs"
)

// DepStatus indicates whether a dependency was resolved.
type DepStatus string

const (
	DepOK      DepStatus = "ok"
	DepMissing DepStatus = "missing"

	// DepVersionMismatch means the library was found, but doesn't define
	// a symbol version that the binary or one of its libraries requires.
	DepVersionMismatch DepStatus = "version_mismatch"
)

// Dep represents a single shared library dependency.
type Dep struct {
	Name            string           `json:"name"`
	Resolved        string           `json:"resolved,omitempty"`
	Status          DepStatus        `json:"status"`
	MissingVersions []MissingVersion `json:"missing_versions,omitempty"`
}

// MissingVersion is a symbol version that a library should define but doesn't.
type MissingVersion struct {
	Version    string `json:"version"`
	RequiredBy string `json:"required_by"`
}

// Interp represents the ELF interpreter (dynamic linker).
type Interp struct {
	Path   string    `json:"path"`
	Status DepStatus `json:"status"`
}

// DepsResult contains the dependency resolution results for a single binary.
type DepsResult struct {
	Interp *Interp `json:"interpreter,omitempty"`
	Deps   []Dep   `json:"dependencies"`
}

// Deps resolves the shared library dependency tree for a binary.
// It recursively traces transitive dependencies. libraryPath is the value of
// LD_LIBRARY_PATH in the image that fsys belongs to.
func Deps(fsys rootfs.FS, path, libraryPath string) (*DepsResult, error) {
	f, err := openELF(fsys, path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	return DepsFromFile(fsys, f, path, path, libraryPath)
}

// DepsFromFile resolves dependencies from an already-opened ELF file.
// binaryPath is used for $ORIGIN expansion and as the starting point
// for recursive resolution of transitive dependencies on the filesystem.
// displayPath identifies the binary in MissingVersion.RequiredBy; it differs
// from binaryPath for binaries inside archives.
// libraryPath is the value of LD_LIBRARY_PATH in the image.
func DepsFromFile(fsys rootfs.FS, f *elf.File, binaryPath, displayPath, libraryPath string) (*DepsResult, error) {
	libs, err := f.DynString(elf.DT_NEEDED)
	if err != nil {
		return nil, fmt.Errorf("reading DT_NEEDED: %w", err)
	}
	if len(libs) == 0 {
		return &DepsResult{}, nil
	}

	result := &DepsResult{}

	// Interpreter.
	interp := getInterp(f)
	interpName := ""
	if interp != "" {
		interpName = filepath.Base(interp)
		status := DepOK
		if _, err := fsys.Stat(interp); err != nil {
			status = DepMissing
		}
		result.Interp = &Interp{Path: interp, Status: status}
	}

	// Resolve libraries breadth-first, as the dynamic linker does: the first
	// object to need a library decides which copy every other object gets.
	resolved := map[string]string{} // lib name -> resolved path (or "")
	var queue []string              // resolved libraries whose deps are unvisited
	enqueue := func(needed, searchPaths []string) {
		for _, lib := range needed {
			if _, ok := resolved[lib]; ok || lib == interpName {
				continue
			}
			path := resolveLib(fsys, lib, searchPaths)
			resolved[lib] = path
			if path != "" {
				queue = append(queue, path)
			}
		}
	}

	needs := versionNeeds(f, displayPath)
	enqueue(libs, collectSearchPaths(fsys, f, binaryPath, libraryPath))
	for len(queue) > 0 {
		path := queue[0]
		queue = queue[1:]

		ef, err := openELF(fsys, path)
		if err != nil {
			continue
		}
		needs = append(needs, versionNeeds(ef, path)...)
		if needed, err := ef.DynString(elf.DT_NEEDED); err == nil {
			enqueue(needed, collectSearchPaths(fsys, ef, path, libraryPath))
		}
		ef.Close()
	}

	var missing map[string][]MissingVersion
	if !usesMusl(interpName, resolved) {
		missing = missingVersions(fsys, needs, func(lib string) string {
			if lib == interpName {
				return interp
			}
			return resolved[lib]
		})
	}

	for name, path := range resolved {
		dep := Dep{Name: name, Status: DepOK, Resolved: path, MissingVersions: missing[name]}
		if path == "" {
			dep.Status = DepMissing
		} else if len(dep.MissingVersions) > 0 {
			dep.Status = DepVersionMismatch
		}
		result.Deps = append(result.Deps, dep)
	}
	// The interpreter is normally left out of Deps, but it's also a library
	// with versions of its own. List it when they don't match.
	if mv := missing[interpName]; len(mv) > 0 {
		result.Deps = append(result.Deps, Dep{
			Name:            interpName,
			Resolved:        interp,
			Status:          DepVersionMismatch,
			MissingVersions: mv,
		})
	}
	sort.Slice(result.Deps, func(i, j int) bool {
		return result.Deps[i].Name < result.Deps[j].Name
	})

	return result, nil
}

// HasErrors returns true if any dependency is missing or lacks a required
// symbol version.
func (r *DepsResult) HasErrors() bool {
	if r.Interp != nil && r.Interp.Status != DepOK {
		return true
	}
	for _, d := range r.Deps {
		if d.Status != DepOK {
			return true
		}
	}
	return false
}

// IsDynamic returns true if the binary has any dynamic dependencies.
func (r *DepsResult) IsDynamic() bool {
	return len(r.Deps) > 0 || r.Interp != nil
}

// openELF opens a file via the FS and parses it as ELF.
func openELF(fsys rootfs.FS, path string) (*elf.File, error) {
	f, err := fsys.Open(path)
	if err != nil {
		return nil, err
	}
	ef, err := elf.NewFile(f)
	if err != nil {
		f.Close()
		return nil, err
	}
	return ef, nil
}

// resolveLib searches for a library in the given paths.
func resolveLib(fsys rootfs.FS, name string, searchPaths []string) string {
	for _, dir := range searchPaths {
		candidate := filepath.Join(dir, name)
		if _, err := fsys.Stat(candidate); err == nil {
			return candidate
		}
	}
	return ""
}

// Default library search paths (standard Linux).
var defaultLibPaths = []string{
	"/lib",
	"/lib64",
	"/usr/lib",
	"/usr/lib64",
}

// collectSearchPaths returns library search paths from the ELF binary
// and the default system paths. elfPath is the path to the binary,
// used for $ORIGIN expansion.
func collectSearchPaths(fsys rootfs.FS, f *elf.File, elfPath, libraryPath string) []string {
	if resolved, err := fsys.Resolve(elfPath); err == nil {
		elfPath = resolved
	}
	origin := filepath.Dir(elfPath)
	var paths []string

	rpath, _ := f.DynString(elf.DT_RPATH)
	runpath, _ := f.DynString(elf.DT_RUNPATH)

	if len(runpath) == 0 {
		for _, p := range rpath {
			for _, dir := range strings.Split(p, ":") {
				paths = append(paths, expandOrigin(dir, origin))
			}
		}
	}

	if libraryPath != "" {
		paths = append(paths, strings.Split(libraryPath, ":")...)
	}

	for _, p := range runpath {
		for _, dir := range strings.Split(p, ":") {
			paths = append(paths, expandOrigin(dir, origin))
		}
	}

	paths = append(paths, archLibPaths(f)...)
	paths = append(paths, defaultLibPaths...)

	return paths
}

func expandOrigin(path string, origin string) string {
	path = strings.ReplaceAll(path, "$ORIGIN", origin)
	path = strings.ReplaceAll(path, "${ORIGIN}", origin)
	return path
}

func archLibPaths(f *elf.File) []string {
	switch f.Machine {
	case elf.EM_X86_64:
		return []string{"/lib/x86_64-linux-gnu", "/usr/lib/x86_64-linux-gnu"}
	case elf.EM_AARCH64:
		return []string{"/lib/aarch64-linux-gnu", "/usr/lib/aarch64-linux-gnu"}
	case elf.EM_386:
		return []string{"/lib/i386-linux-gnu", "/usr/lib/i386-linux-gnu"}
	default:
		return nil
	}
}

func getInterp(f *elf.File) string {
	for _, prog := range f.Progs {
		if prog.Type == elf.PT_INTERP {
			data := make([]byte, prog.Filesz)
			if _, err := prog.ReadAt(data, 0); err == nil {
				return strings.TrimRight(string(data), "\x00")
			}
		}
	}
	return ""
}
