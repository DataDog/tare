// Package elftest builds minimal ELF files for tests, so that tests don't
// need a Linux toolchain or checked-in binaries.
package elftest

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"testing"
)

// Need lists the symbol versions required from one library.
type Need struct {
	Lib      string
	Versions []string
	Weak     bool
}

// File describes an arm64 ELF shared object or executable. It has only the
// headers and sections that dependency analysis reads, so it can't be run.
type File struct {
	Interp  string   // PT_INTERP
	Needed  []string // DT_NEEDED
	Runpath string   // DT_RUNPATH
	Needs   []Need   // SHT_GNU_VERNEED
	Defines []string // SHT_GNU_VERDEF
}

type section struct {
	name string
	typ  elf.SectionType
	link uint32
	info uint32
	ent  uint64
	data []byte
}

// Build returns the encoded ELF file.
func Build(t testing.TB, f File) []byte {
	t.Helper()

	strs := []byte{0}
	str := func(s string) uint32 {
		off := uint32(len(strs))
		strs = append(append(strs, s...), 0)
		return off
	}
	encode := func(vals ...any) []byte {
		var b bytes.Buffer
		for _, v := range vals {
			if err := binary.Write(&b, binary.LittleEndian, v); err != nil {
				t.Fatalf("encoding ELF: %v", err)
			}
		}
		return b.Bytes()
	}

	var dynamic []byte
	for _, lib := range f.Needed {
		dynamic = append(dynamic, encode(elf.Dyn64{Tag: int64(elf.DT_NEEDED), Val: uint64(str(lib))})...)
	}
	if f.Runpath != "" {
		dynamic = append(dynamic, encode(elf.Dyn64{Tag: int64(elf.DT_RUNPATH), Val: uint64(str(f.Runpath))})...)
	}
	dynamic = append(dynamic, encode(elf.Dyn64{Tag: int64(elf.DT_NULL)})...)

	// Verneed (16 bytes) followed by its Vernaux entries (16 bytes each).
	index := uint16(2)
	var verneed []byte
	for i, n := range f.Needs {
		next := uint32(16 + 16*len(n.Versions))
		if i == len(f.Needs)-1 {
			next = 0
		}
		verneed = append(verneed, encode(uint16(1), uint16(len(n.Versions)), str(n.Lib), uint32(16), next)...)
		for j, v := range n.Versions {
			var flags uint16
			if n.Weak {
				flags = uint16(elf.VER_FLG_WEAK)
			}
			auxNext := uint32(16)
			if j == len(n.Versions)-1 {
				auxNext = 0
			}
			verneed = append(verneed, encode(uint32(0), flags, index, str(v), auxNext)...)
			index++
		}
	}

	// Verdef (20 bytes) followed by one Verdaux entry (8 bytes).
	var verdef []byte
	for i, v := range f.Defines {
		next := uint32(28)
		if i == len(f.Defines)-1 {
			next = 0
		}
		verdef = append(verdef, encode(uint16(1), uint16(0), uint16(i+2), uint16(1), uint32(0), uint32(20), next, str(v), uint32(0))...)
	}

	const dynstr = 1 // section index
	sections := []section{
		{},
		{name: ".dynstr", typ: elf.SHT_STRTAB, data: strs},
		{name: ".dynsym", typ: elf.SHT_DYNSYM, link: dynstr, info: 1, ent: elf.Sym64Size,
			data: encode(elf.Sym64{}, elf.Sym64{Name: 0, Info: elf.ST_INFO(elf.STB_GLOBAL, elf.STT_FUNC)})},
		{name: ".dynamic", typ: elf.SHT_DYNAMIC, link: dynstr, ent: 16, data: dynamic},
	}
	if len(verneed)+len(verdef) > 0 {
		sections = append(sections, section{name: ".gnu.version", typ: elf.SHT_GNU_VERSYM, link: 2, ent: 2, data: encode(uint16(0), uint16(1))})
	}
	if len(verneed) > 0 {
		sections = append(sections, section{name: ".gnu.version_r", typ: elf.SHT_GNU_VERNEED, link: dynstr, info: uint32(len(f.Needs)), data: verneed})
	}
	if len(verdef) > 0 {
		sections = append(sections, section{name: ".gnu.version_d", typ: elf.SHT_GNU_VERDEF, link: dynstr, info: uint32(len(f.Defines)), data: verdef})
	}
	shstrs := []byte{0}
	names := make([]uint32, len(sections)+1)
	for i, s := range append(sections, section{name: ".shstrtab"}) {
		names[i] = uint32(len(shstrs))
		shstrs = append(append(shstrs, s.name...), 0)
	}
	sections = append(sections, section{name: ".shstrtab", typ: elf.SHT_STRTAB, data: shstrs})

	// Layout: file header, one program header, interpreter, section data,
	// section headers.
	const ehsize, phsize, shsize = 64, 56, 64
	interp := append([]byte(f.Interp), 0)
	body := append([]byte{}, interp...)
	var headers []byte
	for i, s := range sections {
		for len(body)%8 != 0 {
			body = append(body, 0)
		}
		headers = append(headers, encode(elf.Section64{
			Name: names[i], Type: uint32(s.typ), Off: uint64(ehsize + phsize + len(body)),
			Size: uint64(len(s.data)), Link: s.link, Info: s.info, Addralign: 1, Entsize: s.ent,
		})...)
		body = append(body, s.data...)
	}

	prog := elf.Prog64{Type: uint32(elf.PT_NULL)}
	if f.Interp != "" {
		prog = elf.Prog64{Type: uint32(elf.PT_INTERP), Off: ehsize + phsize, Filesz: uint64(len(interp)), Memsz: uint64(len(interp))}
	}
	header := elf.Header64{
		Type: uint16(elf.ET_DYN), Machine: uint16(elf.EM_AARCH64), Version: uint32(elf.EV_CURRENT),
		Phoff: ehsize, Shoff: uint64(ehsize + phsize + len(body)),
		Ehsize: ehsize, Phentsize: phsize, Phnum: 1,
		Shentsize: shsize, Shnum: uint16(len(sections)), Shstrndx: uint16(len(sections) - 1),
	}
	copy(header.Ident[:], elf.ELFMAG)
	header.Ident[elf.EI_CLASS] = byte(elf.ELFCLASS64)
	header.Ident[elf.EI_DATA] = byte(elf.ELFDATA2LSB)
	header.Ident[elf.EI_VERSION] = byte(elf.EV_CURRENT)

	return append(append(encode(header, prog), body...), headers...)
}
