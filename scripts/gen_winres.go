/*
    WITTYCODE APPLICATION

	Zero-dependency pure-Go Windows COFF (.syso) icon resource generator for PE executables

    File    : scripts/gen_winres.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/16 - 21:05
	Note	: Converts a multi-resolution .ico file into a valid .rsrc COFF object (RT_ICON + RT_GROUP_ICON) accepted by Go's native PE linker.
*/

package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"os"
	"strings"
)

// region Constants ---------------------------------------------------------

// Windows PE/COFF resource types, machine architectures, and relocation opcodes.
// Windows PE/COFF 资源类型、目标处理器架构与重定位类型常量。
const (
	rtIcon      uint32 = 3
	rtGroupIcon uint32 = 14
	langEnUS    uint32 = 0x0409

	machineAMD64 uint16 = 0x8664
	machineARM64 uint16 = 0xAA64

	relAMD64Addr32NB uint16 = 0x0003
	relARM64Addr32NB uint16 = 0x0002

	scnCntInitializedData uint32 = 0x00000040
	scnMemRead            uint32 = 0x40000000

	symClassStatic uint8 = 3
)

//endregion -----------------------------------------------------------------
// region Structs -----------------------------------------------------------

// icoEntry holds one parsed icon image entry from a Windows .ico container.
// icoEntry 保存从 Windows .ico 容器中解析出的单档分辨率图像条目。
type icoEntry struct {
	Width      uint8
	Height     uint8
	ColorCount uint8
	Reserved   uint8
	Planes     uint16
	BitCount   uint16
	Data       []byte
}

// coffReloc represents one 10-byte COFF relocation record targeting the .rsrc section symbol.
// coffReloc 表示一条指向 .rsrc 节符号的 10 字节 COFF 重定位记录。
type coffReloc struct {
	VirtualAddress   uint32
	SymbolTableIndex uint32
	Type             uint16
}

//endregion -----------------------------------------------------------------
// region Main & Builders ---------------------------------------------------

// main parses CLI flags, reads the source .ico file, and writes the target .syso COFF object.
// main 解析命令行参数，读取源 .ico 图标并生成可供 go build 自动链接的 .syso 资源对象。
func main() {
	icoPath := flag.String("ico", "desktop/ui/asset/icon/favicon.ico", "path to source Windows .ico file")
	outPath := flag.String("out", "rsrc_windows_amd64.syso", "path to output COFF .syso file")
	arch := flag.String("arch", "amd64", "target Windows architecture (amd64 or arm64)")
	flag.Parse()

	rawICO, err := os.ReadFile(*icoPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gen_winres: read %s: %v\n", *icoPath, err)
		os.Exit(1)
	}
	entries, err := parseICO(rawICO)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gen_winres: parse %s: %v\n", *icoPath, err)
		os.Exit(1)
	}

	var machine uint16
	var relType uint16
	switch strings.ToLower(strings.TrimSpace(*arch)) {
	case "amd64":
		machine = machineAMD64
		relType = relAMD64Addr32NB
	case "arm64":
		machine = machineARM64
		relType = relARM64Addr32NB
	default:
		fmt.Fprintf(os.Stderr, "gen_winres: unsupported arch %q (want amd64 or arm64)\n", *arch)
		os.Exit(1)
	}

	coff, err := buildIconCOFF(entries, machine, relType)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gen_winres: build COFF: %v\n", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*outPath, coff, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "gen_winres: write %s: %v\n", *outPath, err)
		os.Exit(1)
	}
	fmt.Printf("gen_winres: wrote %s (%d icon resolutions, %d bytes)\n", *outPath, len(entries), len(coff))
}

// parseICO decodes a standard Windows .ico file into validated multi-resolution image payloads.
// parseICO 解码标准 Windows .ico 文件并校验每一档分辨率图像的偏移与字节长度。
func parseICO(raw []byte) ([]icoEntry, error) {
	if len(raw) < 6 {
		return nil, fmt.Errorf("ico file too short (%d bytes)", len(raw))
	}
	reserved := binary.LittleEndian.Uint16(raw[0:2])
	typ := binary.LittleEndian.Uint16(raw[2:4])
	count := int(binary.LittleEndian.Uint16(raw[4:6]))
	if reserved != 0 || typ != 1 || count <= 0 {
		return nil, fmt.Errorf("invalid ico header (reserved=%d type=%d count=%d)", reserved, typ, count)
	}
	dirEnd := 6 + count*16
	if len(raw) < dirEnd {
		return nil, fmt.Errorf("truncated ico directory (len=%d need=%d)", len(raw), dirEnd)
	}
	out := make([]icoEntry, 0, count)
	for i := 0; i < count; i++ {
		o := 6 + i*16
		bytesInRes := binary.LittleEndian.Uint32(raw[o+8 : o+12])
		imgOffset := binary.LittleEndian.Uint32(raw[o+12 : o+16])
		end := uint64(imgOffset) + uint64(bytesInRes)
		if bytesInRes == 0 || end > uint64(len(raw)) {
			return nil, fmt.Errorf("ico entry %d out of bounds (offset=%d size=%d total=%d)", i+1, imgOffset, bytesInRes, len(raw))
		}
		payload := make([]byte, bytesInRes)
		copy(payload, raw[imgOffset:end])
		out = append(out, icoEntry{
			Width:      raw[o],
			Height:     raw[o+1],
			ColorCount: raw[o+2],
			Reserved:   raw[o+3],
			Planes:     binary.LittleEndian.Uint16(raw[o+4 : o+6]),
			BitCount:   binary.LittleEndian.Uint16(raw[o+6 : o+8]),
			Data:       payload,
		})
	}
	return out, nil
}

// buildGroupIconPayload encodes GRPICONDIR + GRPICONDIRENTRY rows referencing RT_ICON IDs 1..N.
// buildGroupIconPayload 构造引用 RT_ICON 编号 1..N 的 GRPICONDIR 资源目录负载。
func buildGroupIconPayload(entries []icoEntry) []byte {
	buf := bytes.NewBuffer(make([]byte, 0, 6+len(entries)*14))
	_ = binary.Write(buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(buf, binary.LittleEndian, uint16(len(entries)))
	for i, e := range entries {
		planes := e.Planes
		if planes == 0 {
			planes = 1
		}
		bitCount := e.BitCount
		if bitCount == 0 {
			bitCount = 32
		}
		buf.WriteByte(e.Width)
		buf.WriteByte(e.Height)
		buf.WriteByte(e.ColorCount)
		buf.WriteByte(e.Reserved)
		_ = binary.Write(buf, binary.LittleEndian, planes)
		_ = binary.Write(buf, binary.LittleEndian, bitCount)
		_ = binary.Write(buf, binary.LittleEndian, uint32(len(e.Data)))
		_ = binary.Write(buf, binary.LittleEndian, uint16(i+1))
	}
	return buf.Bytes()
}

// writeResDir writes one 16-byte IMAGE_RESOURCE_DIRECTORY header with only ID-indexed entries.
// writeResDir 写入 16 字节的 IMAGE_RESOURCE_DIRECTORY 节头（纯数值 ID 索引）。
func writeResDir(buf *bytes.Buffer, idCount uint16) {
	_ = binary.Write(buf, binary.LittleEndian, uint32(0)) // Characteristics
	_ = binary.Write(buf, binary.LittleEndian, uint32(0)) // TimeDateStamp
	_ = binary.Write(buf, binary.LittleEndian, uint16(0)) // MajorVersion
	_ = binary.Write(buf, binary.LittleEndian, uint16(0)) // MinorVersion
	_ = binary.Write(buf, binary.LittleEndian, uint16(0)) // NumberOfNamedEntries
	_ = binary.Write(buf, binary.LittleEndian, idCount)   // NumberOfIdEntries
}

// writeResDirEntry writes one 8-byte IMAGE_RESOURCE_DIRECTORY_ENTRY linking to a subdir or leaf.
// writeResDirEntry 写入 8 字节的 IMAGE_RESOURCE_DIRECTORY_ENTRY 目录项。
func writeResDirEntry(buf *bytes.Buffer, id uint32, offset uint32, isSubdir bool) {
	if isSubdir {
		offset |= 0x80000000
	}
	_ = binary.Write(buf, binary.LittleEndian, id)
	_ = binary.Write(buf, binary.LittleEndian, offset)
}

// align4 rounds n upward to the next 4-byte boundary required by PE resource payloads.
// align4 将偏移按 PE 资源节规范向上对齐至 4 字节边界。
func align4(n uint32) uint32 {
	return (n + 3) &^ 3
}

// buildIconCOFF assembles a complete Windows COFF object (.syso) containing one .rsrc section.
// buildIconCOFF 组装包含单个 .rsrc 资源节、重定位表与节符号表的完整 Windows COFF 目标文件。
func buildIconCOFF(entries []icoEntry, machine, relType uint16) ([]byte, error) {
	n := len(entries)
	groupPayload := buildGroupIconPayload(entries)

	// Precompute exact section-relative offsets inside .rsrc.
	const rootDirSize uint32 = 16 + 2*8 // RT_ICON (3) and RT_GROUP_ICON (14)
	offTypeIcon := rootDirSize
	typeIconSize := uint32(16 + n*8)
	offTypeGroup := offTypeIcon + typeIconSize
	const typeGroupSize uint32 = 16 + 1*8

	offLangIcons := make([]uint32, n)
	cursor := offTypeGroup + typeGroupSize
	for i := 0; i < n; i++ {
		offLangIcons[i] = cursor
		cursor += 16 + 8
	}
	offLangGroup := cursor
	cursor += 16 + 8

	offDataEntriesIcon := make([]uint32, n)
	for i := 0; i < n; i++ {
		offDataEntriesIcon[i] = cursor
		cursor += 16
	}
	offDataEntryGroup := cursor
	cursor += 16

	offPayloadsIcon := make([]uint32, n)
	for i := 0; i < n; i++ {
		cursor = align4(cursor)
		offPayloadsIcon[i] = cursor
		cursor += uint32(len(entries[i].Data))
	}
	cursor = align4(cursor)
	offPayloadGroup := cursor
	cursor += uint32(len(groupPayload))
	totalRsrcSize := align4(cursor)

	// Emit .rsrc binary stream and collect one ADDR32NB relocation per leaf DataEntry.
	rsrc := bytes.NewBuffer(make([]byte, 0, totalRsrcSize))
	relocs := make([]coffReloc, 0, n+1)

	// Level 1: Root Directory (sorted: RT_ICON=3, RT_GROUP_ICON=14)
	writeResDir(rsrc, 2)
	writeResDirEntry(rsrc, rtIcon, offTypeIcon, true)
	writeResDirEntry(rsrc, rtGroupIcon, offTypeGroup, true)

	// Level 2: RT_ICON IDs 1..N
	writeResDir(rsrc, uint16(n))
	for i := 0; i < n; i++ {
		writeResDirEntry(rsrc, uint32(i+1), offLangIcons[i], true)
	}

	// Level 2: RT_GROUP_ICON ID 1
	writeResDir(rsrc, 1)
	writeResDirEntry(rsrc, 1, offLangGroup, true)

	// Level 3: Language directories (en-US 0x0409)
	for i := 0; i < n; i++ {
		writeResDir(rsrc, 1)
		writeResDirEntry(rsrc, langEnUS, offDataEntriesIcon[i], false)
	}
	writeResDir(rsrc, 1)
	writeResDirEntry(rsrc, langEnUS, offDataEntryGroup, false)

	// Leaf IMAGE_RESOURCE_DATA_ENTRY records (16 bytes each) + ADDR32NB relocations
	for i := 0; i < n; i++ {
		relocs = append(relocs, coffReloc{
			VirtualAddress:   uint32(rsrc.Len()),
			SymbolTableIndex: 0,
			Type:             relType,
		})
		_ = binary.Write(rsrc, binary.LittleEndian, offPayloadsIcon[i])
		_ = binary.Write(rsrc, binary.LittleEndian, uint32(len(entries[i].Data)))
		_ = binary.Write(rsrc, binary.LittleEndian, uint32(0))
		_ = binary.Write(rsrc, binary.LittleEndian, uint32(0))
	}
	relocs = append(relocs, coffReloc{
		VirtualAddress:   uint32(rsrc.Len()),
		SymbolTableIndex: 0,
		Type:             relType,
	})
	_ = binary.Write(rsrc, binary.LittleEndian, offPayloadGroup)
	_ = binary.Write(rsrc, binary.LittleEndian, uint32(len(groupPayload)))
	_ = binary.Write(rsrc, binary.LittleEndian, uint32(0))
	_ = binary.Write(rsrc, binary.LittleEndian, uint32(0))

	// Raw icon image payloads + group directory payload
	for i := 0; i < n; i++ {
		for uint32(rsrc.Len()) < offPayloadsIcon[i] {
			rsrc.WriteByte(0)
		}
		rsrc.Write(entries[i].Data)
	}
	for uint32(rsrc.Len()) < offPayloadGroup {
		rsrc.WriteByte(0)
	}
	rsrc.Write(groupPayload)
	for uint32(rsrc.Len()) < totalRsrcSize {
		rsrc.WriteByte(0)
	}

	// Assemble COFF object: FileHeader (20) + SectionHeader (40) + .rsrc + Relocs + Symbol (18) + StringTable (4)
	const ptrToRawData uint32 = 20 + 40
	ptrToRelocs := ptrToRawData + totalRsrcSize
	ptrToSymTable := ptrToRelocs + uint32(len(relocs)*10)

	out := bytes.NewBuffer(make([]byte, 0, ptrToSymTable+18+4))

	// IMAGE_FILE_HEADER (20 bytes)
	_ = binary.Write(out, binary.LittleEndian, machine)
	_ = binary.Write(out, binary.LittleEndian, uint16(1)) // NumberOfSections
	_ = binary.Write(out, binary.LittleEndian, uint32(0)) // TimeDateStamp
	_ = binary.Write(out, binary.LittleEndian, ptrToSymTable)
	_ = binary.Write(out, binary.LittleEndian, uint32(1)) // NumberOfSymbols
	_ = binary.Write(out, binary.LittleEndian, uint16(0)) // SizeOfOptionalHeader
	_ = binary.Write(out, binary.LittleEndian, uint16(0)) // Characteristics

	// IMAGE_SECTION_HEADER (40 bytes)
	var secName [8]byte
	copy(secName[:], ".rsrc")
	out.Write(secName[:])
	_ = binary.Write(out, binary.LittleEndian, uint32(0)) // VirtualSize
	_ = binary.Write(out, binary.LittleEndian, uint32(0)) // VirtualAddress
	_ = binary.Write(out, binary.LittleEndian, totalRsrcSize)
	_ = binary.Write(out, binary.LittleEndian, ptrToRawData)
	_ = binary.Write(out, binary.LittleEndian, ptrToRelocs)
	_ = binary.Write(out, binary.LittleEndian, uint32(0)) // PointerToLinenumbers
	_ = binary.Write(out, binary.LittleEndian, uint16(len(relocs)))
	_ = binary.Write(out, binary.LittleEndian, uint16(0)) // NumberOfLinenumbers
	_ = binary.Write(out, binary.LittleEndian, scnCntInitializedData|scnMemRead)

	// .rsrc raw data
	out.Write(rsrc.Bytes())

	// Relocations (10 bytes each)
	for _, rel := range relocs {
		_ = binary.Write(out, binary.LittleEndian, rel.VirtualAddress)
		_ = binary.Write(out, binary.LittleEndian, rel.SymbolTableIndex)
		_ = binary.Write(out, binary.LittleEndian, rel.Type)
	}

	// Symbol table (18 bytes: section symbol ".rsrc")
	out.Write(secName[:])
	_ = binary.Write(out, binary.LittleEndian, uint32(0)) // Value
	_ = binary.Write(out, binary.LittleEndian, int16(1))  // SectionNumber (1-based)
	_ = binary.Write(out, binary.LittleEndian, uint16(0)) // Type
	out.WriteByte(symClassStatic)                         // StorageClass
	out.WriteByte(0)                                      // NumberOfAuxSymbols

	// Empty COFF string table (4 bytes size header)
	_ = binary.Write(out, binary.LittleEndian, uint32(4))

	return out.Bytes(), nil
}

//endregion -----------------------------------------------------------------
