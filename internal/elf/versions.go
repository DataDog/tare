package elf

import (
	"debug/elf"
	"strings"

	"github.com/DataDog/tare/internal/rootfs"
)

// versionNeed is a symbol version that one ELF object requires from a library.
type versionNeed struct {
	lib        string
	version    string
	requiredBy string
}

// versionNeeds returns the symbol versions f requires. Weak requirements are
// left out because the dynamic linker doesn't fail on them.
func versionNeeds(f *elf.File, requiredBy string) []versionNeed {
	// An error means f has no version tables, so it requires nothing.
	libs, err := f.DynamicVersionNeeds()
	if err != nil {
		return nil
	}
	var needs []versionNeed
	for _, lib := range libs {
		for _, dep := range lib.Needs {
			if dep.Flags&elf.VER_FLG_WEAK != 0 {
				continue
			}
			needs = append(needs, versionNeed{lib: lib.Name, version: dep.Dep, requiredBy: requiredBy})
		}
	}
	return needs
}

// missingVersions returns the needs that aren't met, keyed by library name.
// locate returns the path a library resolved to, or "" if it's missing.
func missingVersions(fsys rootfs.FS, needs []versionNeed, locate func(lib string) string) map[string][]MissingVersion {
	missing := map[string][]MissingVersion{}
	defined := map[string]map[string]bool{}
	for _, need := range needs {
		versions, ok := defined[need.lib]
		if !ok {
			if path := locate(need.lib); path != "" {
				versions = definedVersions(fsys, path)
			}
			defined[need.lib] = versions
		}
		// The dynamic linker accepts a library that defines no versions.
		if len(versions) == 0 || versions[need.version] {
			continue
		}
		missing[need.lib] = append(missing[need.lib], MissingVersion{
			Version:    need.version,
			RequiredBy: need.requiredBy,
		})
	}
	return missing
}

// definedVersions returns the symbol versions defined by the library at path,
// or nil if it defines none or can't be read.
func definedVersions(fsys rootfs.FS, path string) map[string]bool {
	f, err := openELF(fsys, path)
	if err != nil {
		return nil
	}
	defer f.Close()

	versions, err := f.DynamicVersions()
	if err != nil {
		return nil
	}
	names := make(map[string]bool, len(versions))
	for _, v := range versions {
		names[v.Name] = true
	}
	return names
}

// usesMusl reports whether a binary is loaded by musl, which doesn't check
// symbol versions at startup. Shared libraries have no interpreter, so they
// are recognized by the libc they link against.
func usesMusl(interpName string, libs map[string]string) bool {
	if interpName != "" {
		return strings.HasPrefix(interpName, "ld-musl-")
	}
	for lib := range libs {
		if lib == "libc.so" || strings.HasPrefix(lib, "libc.musl-") {
			return true
		}
	}
	return false
}
