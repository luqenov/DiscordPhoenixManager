package patcher

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

type MappedSection struct {
	Address uint64
	Buf     []byte
	Offset  int
	Size    int
}

func (s MappedSection) EndOffset() int {
	return s.Offset + s.Size
}

func (s MappedSection) View() []byte {
	return s.Buf[s.Offset : s.Offset+s.Size]
}

type CodeRange struct {
	Start uint64
	End   uint64
}

type CodeReference struct {
	Start  uint64
	End    uint64
	Target uint64
}

type RelocationSection struct {
	Packed bool
	View   []byte
}

type FunctionLookup func(reference CodeRange, patchSize uint64) (CodeRange, error)

type NativeImage struct {
	Format         string
	Machine        uint32
	Is64Bit        bool
	Text           string
	Constants      string
	Section        func(name string, executable bool) (MappedSection, error)
	DataSegments   []MappedSection
	Relocations    []RelocationSection
	DecodePointer  func(uint64) (uint64, bool)
	FunctionLookup func(MappedSection) (FunctionLookup, error)
}

func signExtend(value uint64, bits uint) int64 {
	shift := 64 - bits
	return int64(value<<shift) >> shift
}

func byteSequenceOffsets(section MappedSection, needle []byte) []int {
	if len(needle) == 0 {
		return nil
	}
	view := section.View()
	var offsets []int
	pos := 0
	for {
		idx := bytes.Index(view[pos:], needle)
		if idx < 0 {
			break
		}
		found := pos + idx
		offsets = append(offsets, found)
		pos = found + 1
	}
	return offsets
}

func readELF(buf []byte) (*NativeImage, error) {
	length := len(buf)
	is64 := length > 4 && buf[4] == 2
	headerSize := 52
	if is64 {
		headerSize = 64
	}
	if length < headerSize ||
		!bytes.Equal(buf[0:4], []byte{0x7f, 'E', 'L', 'F'}) ||
		(buf[4] != 1 && !is64) ||
		buf[5] != 1 ||
		buf[6] != 1 ||
		binary.LittleEndian.Uint16(buf[16:18]) != 3 {
		return nil, errors.New("Expected a little-endian ELF shared library.")
	}

	fileWord := func(offset int) uint64 {
		if is64 {
			return binary.LittleEndian.Uint64(buf[offset : offset+8])
		}
		return uint64(binary.LittleEndian.Uint32(buf[offset : offset+4]))
	}

	headers := func(table uint64, stride, count, minSize int) ([]int, error) {
		if table < uint64(headerSize) || stride < minSize || table+uint64(stride)*uint64(count) > uint64(length) {
			return nil, errors.New("Invalid ELF header table.")
		}
		out := make([]int, count)
		base := int(table)
		for i := 0; i < count; i++ {
			out[i] = base + i*stride
		}
		return out, nil
	}

	type elfLoad struct {
		offset     uint64
		address    uint64
		size       uint64
		executable bool
	}
	var loads []elfLoad

	var programTable uint64
	var programStride, programCount int
	var minProg int
	if is64 {
		programTable = fileWord(32)
		programStride = int(binary.LittleEndian.Uint16(buf[54:56]))
		programCount = int(binary.LittleEndian.Uint16(buf[56:58]))
		minProg = 56
	} else {
		programTable = fileWord(28)
		programStride = int(binary.LittleEndian.Uint16(buf[42:44]))
		programCount = int(binary.LittleEndian.Uint16(buf[44:46]))
		minProg = 32
	}
	progHeaders, err := headers(programTable, programStride, programCount, minProg)
	if err != nil {
		return nil, err
	}
	for _, hdr := range progHeaders {
		if binary.LittleEndian.Uint32(buf[hdr:hdr+4]) != 1 {
			continue
		}
		var flags uint32
		var offset, address, size, memSize uint64
		if is64 {
			flags = binary.LittleEndian.Uint32(buf[hdr+4 : hdr+8])
			offset = fileWord(hdr + 8)
			address = fileWord(hdr + 16)
			size = fileWord(hdr + 32)
			memSize = fileWord(hdr + 40)
		} else {
			flags = binary.LittleEndian.Uint32(buf[hdr+24 : hdr+28])
			offset = fileWord(hdr + 4)
			address = fileWord(hdr + 8)
			size = fileWord(hdr + 16)
			memSize = fileWord(hdr + 20)
		}
		if size > memSize || offset+size > uint64(length) {
			return nil, errors.New("Invalid ELF load segment.")
		}
		if size > 0 {
			loads = append(loads, elfLoad{
				offset:     offset,
				address:    address,
				size:       size,
				executable: (flags & 1) != 0,
			})
		}
	}

	var sectionTable uint64
	var sectionStride, sectionCount, namesIndex, minSec int
	if is64 {
		sectionTable = fileWord(40)
		sectionStride = int(binary.LittleEndian.Uint16(buf[58:60]))
		sectionCount = int(binary.LittleEndian.Uint16(buf[60:62]))
		namesIndex = int(binary.LittleEndian.Uint16(buf[62:64]))
		minSec = 64
	} else {
		sectionTable = fileWord(32)
		sectionStride = int(binary.LittleEndian.Uint16(buf[46:48]))
		sectionCount = int(binary.LittleEndian.Uint16(buf[48:50]))
		namesIndex = int(binary.LittleEndian.Uint16(buf[50:52]))
		minSec = 40
	}
	if sectionTable == 0 || namesIndex == 0 || namesIndex >= sectionCount {
		return nil, errors.New("Phoenix host patching requires named ELF sections.")
	}

	readSecHdr := func(hdr int) (uint32, uint64, uint64, uint64, uint64) {
		secType := binary.LittleEndian.Uint32(buf[hdr+4 : hdr+8])
		var flags, address, offset, size uint64
		if is64 {
			flags = fileWord(hdr + 8)
			address = fileWord(hdr + 16)
			offset = fileWord(hdr + 24)
			size = fileWord(hdr + 32)
		} else {
			flags = uint64(binary.LittleEndian.Uint32(buf[hdr+8 : hdr+12]))
			address = fileWord(hdr + 12)
			offset = fileWord(hdr + 16)
			size = fileWord(hdr + 20)
		}
		return secType, flags, address, offset, size
	}

	secHeaders, err := headers(sectionTable, sectionStride, sectionCount, minSec)
	if err != nil {
		return nil, err
	}
	namesType, _, _, namesOffset, namesSize := readSecHdr(secHeaders[namesIndex])
	if namesType != 3 || namesOffset+namesSize > uint64(length) {
		return nil, errors.New("Invalid ELF section names.")
	}
	namesEnd := int(namesOffset + namesSize)

	type elfSec struct {
		name    string
		secType uint32
		flags   uint64
		address uint64
		offset  uint64
		size    uint64
	}
	sections := make([]elfSec, 0, len(secHeaders))
	for _, hdr := range secHeaders {
		nameStart := int(binary.LittleEndian.Uint32(buf[hdr : hdr+4]))
		absStart := int(namesOffset) + nameStart
		if absStart < int(namesOffset) || absStart >= namesEnd {
			return nil, errors.New("Invalid ELF section name.")
		}
		zero := bytes.IndexByte(buf[absStart:namesEnd], 0)
		if zero < 0 {
			return nil, errors.New("Invalid ELF section name.")
		}
		name := string(buf[absStart : absStart+zero])
		secType, flags, address, offset, size := readSecHdr(hdr)
		sections = append(sections, elfSec{
			name:    name,
			secType: secType,
			flags:   flags,
			address: address,
			offset:  offset,
			size:    size,
		})
	}

	mappedSection := func(name string, address, offset, size uint64, executable bool) (MappedSection, error) {
		mapped := false
		for _, ld := range loads {
			if executable && !ld.executable {
				continue
			}
			if offset >= ld.offset && offset-ld.offset <= ld.size && size <= ld.size-(offset-ld.offset) && offset-ld.offset == address-ld.address {
				mapped = true
				break
			}
		}
		if !mapped || size == 0 {
			return MappedSection{}, fmt.Errorf("ELF section %s is outside its load mapping.", name)
		}
		return MappedSection{Address: address, Buf: buf, Offset: int(offset), Size: int(size)}, nil
	}

	getSection := func(name string, executable bool) (MappedSection, error) {
		for _, sec := range sections {
			if sec.name != name {
				continue
			}
			if (sec.flags&2) == 0 || sec.secType == 8 {
				return MappedSection{}, fmt.Errorf("Missing mapped ELF section %s.", name)
			}
			if executable && (sec.secType != 1 || (sec.flags&4) == 0) {
				return MappedSection{}, fmt.Errorf("ELF section %s is not executable code.", name)
			}
			return mappedSection(sec.name, sec.address, sec.offset, sec.size, executable)
		}
		return MappedSection{}, fmt.Errorf("Missing mapped ELF section %s.", name)
	}

	var dataSegments []MappedSection
	for _, ld := range loads {
		if !ld.executable {
			dataSegments = append(dataSegments, MappedSection{
				Address: ld.address,
				Buf:     buf,
				Offset:  int(ld.offset),
				Size:    int(ld.size),
			})
		}
	}

	var relocations []RelocationSection
	for _, sec := range sections {
		if (sec.secType == 4 || sec.secType == 0x60000002) && (sec.flags&2) != 0 && sec.size > 0 {
			ms, err := mappedSection(sec.name, sec.address, sec.offset, sec.size, false)
			if err != nil {
				return nil, err
			}
			relocations = append(relocations, RelocationSection{
				Packed: sec.secType == 0x60000002,
				View:   ms.View(),
			})
		}
	}

	machine := uint32(binary.LittleEndian.Uint16(buf[18:20]))
	return &NativeImage{
		Format:       "ELF",
		Machine:      machine,
		Is64Bit:      is64,
		Text:         ".text",
		Constants:    ".rodata",
		Section:      getSection,
		DataSegments: dataSegments,
		Relocations:  relocations,
	}, nil
}

func unwindFunctionLookup(image *NativeImage, code MappedSection) (FunctionLookup, error) {
	table, err := image.Section(".eh_frame_hdr", false)
	if err != nil {
		return nil, err
	}
	entries := table.View()
	codeEnd := code.Address + uint64(code.Size)
	const entrySize = 8

	if len(entries) < 12 || binary.BigEndian.Uint32(entries[0:4]) != 0x011B033B {
		return nil, errors.New("Unsupported Phoenix host .eh_frame_hdr encoding.")
	}
	count := int(binary.LittleEndian.Uint32(entries[8:12]))
	if count > (len(entries)-12)/entrySize {
		return nil, errors.New("Truncated Phoenix host .eh_frame_hdr.")
	}

	frame, err := image.Section(".eh_frame", false)
	if err != nil {
		return nil, err
	}
	frameData := frame.View()

	startAt := func(index int) uint64 {
		rel := int32(binary.LittleEndian.Uint32(entries[12+index*entrySize : 16+index*entrySize]))
		return uint64(int64(table.Address) + int64(rel))
	}

	endAt := func(index int, start uint64) (uint64, error) {
		rel := int32(binary.LittleEndian.Uint32(entries[16+index*entrySize : 20+index*entrySize]))
		address := uint64(int64(table.Address) + int64(rel))
		if address < frame.Address {
			return 0, errors.New("Phoenix host function has no .eh_frame record.")
		}
		offset := int(address - frame.Address)
		if offset < 0 || offset > len(frameData)-16 {
			return 0, errors.New("Phoenix host function has no .eh_frame record.")
		}
		size := int(binary.LittleEndian.Uint32(frameData[offset : offset+4]))
		initRel := int32(binary.LittleEndian.Uint32(frameData[offset+8 : offset+12]))
		initialLocation := uint64(int64(address) + 8 + int64(initRel))
		length := int32(binary.LittleEndian.Uint32(frameData[offset+12 : offset+16]))
		if size < 12 || size > len(frameData)-offset-4 || initialLocation != start || length <= 0 {
			return 0, errors.New("Unsupported Phoenix host .eh_frame function record.")
		}
		return start + uint64(length), nil
	}

	return func(reference CodeRange, patchSize uint64) (CodeRange, error) {
		low, high := 0, count
		for low < high {
			mid := (low + high) / 2
			if startAt(mid) <= reference.Start {
				low = mid + 1
			} else {
				high = mid
			}
		}
		index := low - 1
		if index < 0 {
			return CodeRange{}, errors.New("Phoenix host experiment reference has no function boundary.")
		}
		start := startAt(index)
		end, err := endAt(index, start)
		if err != nil {
			return CodeRange{}, err
		}
		if start < code.Address || end > codeEnd || reference.End > end || start+patchSize > end {
			return CodeRange{}, errors.New("Phoenix host experiment reference is outside a patchable function.")
		}
		return CodeRange{Start: start, End: end}, nil
	}, nil
}

func packedRelativeRelocations(data []byte, relativeType uint64, budget *int, yield func(uint64, uint64)) error {
	if len(data) < 4 || !bytes.Equal(data[0:4], []byte("APS2")) {
		return errors.New("Invalid Android packed ELF relocations.")
	}
	cursor := 4
	totalLen := len(data)

	readSLEB128 := func() (int64, error) {
		var value int64
		var shift uint
		for shift <= 49 && cursor < totalLen {
			b := data[cursor]
			cursor++
			payload := int64(b & 0x7F)
			if (b & 0x80) == 0 {
				signed := payload
				if payload >= 0x40 {
					signed = payload - 0x80
				}
				return value + (signed << shift), nil
			}
			value += payload << shift
			shift += 7
		}
		return 0, errors.New("Invalid signed LEB128 in Android packed ELF relocations.")
	}

	remaining, err := readSLEB128()
	if err != nil {
		return err
	}
	address, err := readSLEB128()
	if err != nil {
		return err
	}
	var addend int64
	if remaining < 0 || address < 0 {
		return errors.New("Invalid Android packed ELF relocation header.")
	}
	if remaining > int64(*budget) {
		return errors.New("Android packed ELF relocations exceed the expansion limit.")
	}
	*budget -= int(remaining)

	for remaining > 0 {
		count, err := readSLEB128()
		if err != nil {
			return err
		}
		flags, err := readSLEB128()
		if err != nil {
			return err
		}
		hasAddend := (flags & 8) != 0
		groupedAddend := (flags & 4) != 0
		if count <= 0 || count > remaining || flags < 0 || flags > 15 || (groupedAddend && !hasAddend) {
			return errors.New("Invalid Android packed ELF relocation group.")
		}
		remaining -= count

		var offsetDelta int64
		hasOffsetDelta := (flags & 2) != 0
		if hasOffsetDelta {
			offsetDelta, err = readSLEB128()
			if err != nil {
				return err
			}
		}
		var info int64
		hasInfo := (flags & 1) != 0
		if hasInfo {
			info, err = readSLEB128()
			if err != nil {
				return err
			}
		}
		if groupedAddend {
			delta, err := readSLEB128()
			if err != nil {
				return err
			}
			addend += delta
		} else if !hasAddend {
			addend = 0
		}

		for i := int64(0); i < count; i++ {
			if hasOffsetDelta {
				address += offsetDelta
			} else {
				delta, err := readSLEB128()
				if err != nil {
					return err
				}
				address += delta
			}
			relInfo := info
			if !hasInfo {
				relInfo, err = readSLEB128()
				if err != nil {
					return err
				}
			}
			if hasAddend && !groupedAddend {
				delta, err := readSLEB128()
				if err != nil {
					return err
				}
				addend += delta
			}
			if address < 0 {
				return errors.New("Invalid Android packed ELF relocation value.")
			}
			if uint64(relInfo) == relativeType && addend >= 0 {
				yield(uint64(address), uint64(addend))
			}
		}
	}
	return nil
}

func plainRelativeRelocations(data []byte, relativeType uint64, yield func(uint64, uint64)) error {
	if len(data)%24 != 0 {
		return errors.New("Invalid ELF64 RELA section size.")
	}
	for pos := 0; pos < len(data); pos += 24 {
		info := binary.LittleEndian.Uint64(data[pos+8 : pos+16])
		if info == relativeType {
			address := binary.LittleEndian.Uint64(data[pos : pos+8])
			addend := int64(binary.LittleEndian.Uint64(data[pos+16 : pos+24]))
			if addend >= 0 {
				yield(address, uint64(addend))
			}
		}
	}
	return nil
}

func forEachRelativeRelocation(sections []RelocationSection, relativeType uint64, expansionLimit int, yield func(uint64, uint64)) error {
	budget := expansionLimit
	for _, sec := range sections {
		if sec.Packed {
			if err := packedRelativeRelocations(sec.View, relativeType, &budget, yield); err != nil {
				return err
			}
		} else {
			if err := plainRelativeRelocations(sec.View, relativeType, yield); err != nil {
				return err
			}
		}
	}
	return nil
}

func arm64UnwindOpcodeSize(opcode byte) (int, error) {
	if opcode == 0xE0 {
		return 4, nil
	}
	if opcode == 0xE7 {
		return 3, nil
	}
	if (opcode >= 0xC0 && opcode <= 0xDF) || opcode == 0xE2 {
		return 2, nil
	}
	if opcode <= 0xEC || opcode == 0xFC {
		return 1, nil
	}
	return 0, errors.New("Unsupported ARM64 unwind opcode.")
}

func readPE(buf []byte) (*NativeImage, error) {
	length := len(buf)
	if length < 64 || binary.LittleEndian.Uint16(buf[0:2]) != 0x5A4D {
		return nil, errors.New("Expected a PE image.")
	}
	header := int(binary.LittleEndian.Uint32(buf[0x3C:0x40]))
	optional := header + 24
	if optional+112+16*8 > length ||
		binary.LittleEndian.Uint32(buf[header:header+4]) != 0x4550 ||
		binary.LittleEndian.Uint16(buf[optional:optional+2]) != 0x20B {
		return nil, errors.New("Expected a 64-bit PE image.")
	}

	imageBase := binary.LittleEndian.Uint64(buf[optional+24 : optional+32])
	sectionCount := int(binary.LittleEndian.Uint16(buf[header+6 : header+8]))
	sectionTable := optional + int(binary.LittleEndian.Uint16(buf[header+20:header+22]))
	if sectionTable+sectionCount*40 > length {
		return nil, errors.New("Invalid PE section table.")
	}

	type peSec struct {
		name       string
		rva        uint32
		size       uint32
		executable bool
		mapped     MappedSection
	}
	sections := make([]peSec, 0, sectionCount)
	for i := 0; i < sectionCount; i++ {
		entry := sectionTable + i*40
		rawName := buf[entry : entry+8]
		if zero := bytes.IndexByte(rawName, 0); zero >= 0 {
			rawName = rawName[:zero]
		}
		virtualSize := binary.LittleEndian.Uint32(buf[entry+8 : entry+12])
		rva := binary.LittleEndian.Uint32(buf[entry+12 : entry+16])
		rawSize := binary.LittleEndian.Uint32(buf[entry+16 : entry+20])
		offset := binary.LittleEndian.Uint32(buf[entry+20 : entry+24])
		size := min(virtualSize, rawSize)
		if int(offset)+int(size) > length {
			return nil, errors.New("PE section is outside the file.")
		}
		exec := (binary.LittleEndian.Uint32(buf[entry+36:entry+40]) & 0x20000000) != 0
		sections = append(sections, peSec{
			name:       string(rawName),
			rva:        rva,
			size:       size,
			executable: exec,
			mapped: MappedSection{
				Address: imageBase + uint64(rva),
				Buf:     buf,
				Offset:  int(offset),
				Size:    int(size),
			},
		})
	}

	getSection := func(name string, executable bool) (MappedSection, error) {
		for _, sec := range sections {
			if sec.name == name {
				if sec.size == 0 || (executable && !sec.executable) {
					return MappedSection{}, fmt.Errorf("Missing PE section %s.", name)
				}
				return sec.mapped, nil
			}
		}
		return MappedSection{}, fmt.Errorf("Missing PE section %s.", name)
	}

	mapped := func(rva, size uint32) ([]byte, error) {
		for _, sec := range sections {
			if rva >= sec.rva && uint64(rva)+uint64(size) <= uint64(sec.rva)+uint64(sec.size) {
				delta := int(rva - sec.rva)
				return buf[sec.mapped.Offset+delta : sec.mapped.Offset+delta+int(size)], nil
			}
		}
		return nil, errors.New("PE data is outside its section.")
	}

	machine := uint32(binary.LittleEndian.Uint16(buf[header+4 : header+6]))
	exceptionRVA := binary.LittleEndian.Uint32(buf[optional+112+3*8 : optional+112+3*8+4])
	exceptionSize := binary.LittleEndian.Uint32(buf[optional+112+3*8+4 : optional+112+3*8+8])

	funcLookup := func(code MappedSection) (FunctionLookup, error) {
		entrySize := 12
		if machine == 0xAA64 {
			entrySize = 8
		}
		table, err := mapped(exceptionRVA, exceptionSize)
		if err != nil {
			return nil, err
		}
		count := int(exceptionSize) / entrySize
		codeEnd := code.Address + uint64(code.Size)

		beginAt := func(index int) uint32 {
			return binary.LittleEndian.Uint32(table[index*entrySize : index*entrySize+4])
		}

		arm64FuncLen := func(unwind uint32) (uint32, error) {
			flag := unwind & 3
			if flag == 1 {
				return ((unwind >> 2) & 0x7FF) * 4, nil
			}
			if flag != 0 {
				return 0, errors.New("Cannot patch an ARM64 function fragment or jump island.")
			}
			hdrBytes, err := mapped(unwind, 4)
			if err != nil {
				return 0, err
			}
			unwindHeader := binary.LittleEndian.Uint32(hdrBytes)
			if ((unwindHeader >> 18) & 3) != 0 {
				return 0, errors.New("Unsupported ARM64 unwind version.")
			}
			epilogs := (unwindHeader >> 22) & 31
			codeWords := unwindHeader >> 27
			codesRVA := unwind + 4
			if epilogs == 0 && codeWords == 0 {
				extBytes, err := mapped(codesRVA, 4)
				if err != nil {
					return 0, err
				}
				extended := binary.LittleEndian.Uint32(extBytes)
				epilogs = extended & 0xFFFF
				codeWords = (extended >> 16) & 0xFF
				codesRVA += 4
			}
			if (unwindHeader & (1 << 21)) == 0 {
				codesRVA += epilogs * 4
			}
			codes, err := mapped(codesRVA, codeWords*4)
			if err != nil {
				return 0, err
			}
			offset := 0
			for offset < len(codes) {
				opcode := codes[offset]
				if opcode == 0xE4 {
					return (unwindHeader & 0x3FFFF) * 4, nil
				}
				if opcode == 0xE5 {
					return 0, errors.New("Cannot patch an ARM64 function fragment.")
				}
				step, err := arm64UnwindOpcodeSize(opcode)
				if err != nil {
					return 0, err
				}
				offset += step
			}
			return 0, errors.New("Unterminated ARM64 unwind prologue.")
		}

		primaryX64 := func(begin, end, unwind uint32) (uint32, uint32, error) {
			visited := map[uint32]struct{}{}
			for {
				if _, seen := visited[unwind]; seen {
					return 0, 0, errors.New("Cyclic x64 unwind chain.")
				}
				visited[unwind] = struct{}{}
				info, err := mapped(unwind, 4)
				if err != nil {
					return 0, 0, err
				}
				if (info[0] >> 3) != 4 {
					return begin, end, nil
				}
				chainedOffset := unwind + 4 + ((uint32(info[2])+1)&^1)*2
				chained, err := mapped(chainedOffset, 12)
				if err != nil {
					return 0, 0, err
				}
				begin = binary.LittleEndian.Uint32(chained[0:4])
				end = binary.LittleEndian.Uint32(chained[4:8])
				unwind = binary.LittleEndian.Uint32(chained[8:12])
			}
		}

		return func(reference CodeRange, patchSize uint64) (CodeRange, error) {
			rva := uint32(reference.Start - imageBase)
			low, high := 0, count
			for low < high {
				mid := (low + high) / 2
				if beginAt(mid) <= rva {
					low = mid + 1
				} else {
					high = mid
				}
			}
			index := low - 1
			if index < 0 {
				return CodeRange{}, errors.New("Phoenix host experiment reference has no function boundary.")
			}
			begin := beginAt(index)
			unwindOrEnd := binary.LittleEndian.Uint32(table[index*entrySize+4 : index*entrySize+8])
			var end uint32
			if machine == 0xAA64 {
				fnLen, err := arm64FuncLen(unwindOrEnd)
				if err != nil {
					return CodeRange{}, err
				}
				end = begin + fnLen
			} else {
				end = unwindOrEnd
			}
			if reference.End-imageBase > uint64(end) {
				return CodeRange{}, errors.New("Phoenix host experiment reference has no function boundary.")
			}
			if machine == 0x8664 {
				unwindRVA := binary.LittleEndian.Uint32(table[index*entrySize+8 : index*entrySize+12])
				var err error
				begin, end, err = primaryX64(begin, end, unwindRVA)
				if err != nil {
					return CodeRange{}, err
				}
			}
			start := imageBase + uint64(begin)
			if start < code.Address || imageBase+uint64(end) > codeEnd || uint64(begin)+patchSize > uint64(end) {
				return CodeRange{}, errors.New("Phoenix host experiment reference is outside a patchable function.")
			}
			return CodeRange{Start: start, End: imageBase + uint64(end)}, nil
		}, nil
	}

	var dataSegments []MappedSection
	for _, sec := range sections {
		if !sec.executable && sec.size > 0 {
			dataSegments = append(dataSegments, sec.mapped)
		}
	}

	return &NativeImage{
		Format:         "PE",
		Machine:        machine,
		Is64Bit:        true,
		Text:           ".text",
		Constants:      ".rdata",
		Section:        getSection,
		DataSegments:   dataSegments,
		FunctionLookup: funcLookup,
	}, nil
}

func readMachO(buf []byte) (*NativeImage, error) {
	length := len(buf)
	if length < 32 || binary.LittleEndian.Uint32(buf[0:4]) != 0xFEEDFACF {
		return nil, errors.New("Expected a 64-bit Mach-O executable.")
	}

	readName := func(offset int) string {
		field := buf[offset : offset+16]
		if zero := bytes.IndexByte(field, 0); zero >= 0 {
			field = field[:zero]
		}
		return string(field)
	}

	type machoSeg struct {
		executable bool
		mapped     MappedSection
	}
	var segments []machoSeg
	sections := map[string]machoSeg{}
	var functionStarts []byte
	var hasPointerFormat bool
	var pointerFormat uint16
	var textBase uint64

	command := 32
	ncmds := int(binary.LittleEndian.Uint32(buf[16:20]))
	for i := 0; i < ncmds; i++ {
		cmdType := binary.LittleEndian.Uint32(buf[command : command+4])
		cmdSize := int(binary.LittleEndian.Uint32(buf[command+4 : command+8]))
		if cmdSize < 8 || command+cmdSize > length {
			return nil, errors.New("Invalid Mach-O load command.")
		}
		switch cmdType {
		case 0x19:
			segName := readName(command + 8)
			address := binary.LittleEndian.Uint64(buf[command+24 : command+32])
			offset := binary.LittleEndian.Uint64(buf[command+40 : command+48])
			fileSize := binary.LittleEndian.Uint64(buf[command+48 : command+56])
			exec := (binary.LittleEndian.Uint32(buf[command+60:command+64]) & 4) != 0
			if offset+fileSize > uint64(length) {
				return nil, errors.New("Mach-O segment is outside the file.")
			}
			if segName == "__TEXT" {
				textBase = address
			}
			if fileSize > 0 && segName != "__LINKEDIT" {
				segments = append(segments, machoSeg{
					executable: exec,
					mapped:     MappedSection{Address: address, Buf: buf, Offset: int(offset), Size: int(fileSize)},
				})
			}
			nsects := int(binary.LittleEndian.Uint32(buf[command+64 : command+68]))
			for s := 0; s < nsects; s++ {
				secHdr := command + 72 + s*80
				flags := binary.LittleEndian.Uint32(buf[secHdr+64 : secHdr+68])
				secType := flags & 0xFF
				if secType == 0x1 || secType == 0xC || secType == 0x12 {
					continue
				}
				secOffset := binary.LittleEndian.Uint32(buf[secHdr+48 : secHdr+52])
				secSize := binary.LittleEndian.Uint64(buf[secHdr+40 : secHdr+48])
				if uint64(secOffset)+secSize > uint64(length) {
					return nil, errors.New("Mach-O section is outside the file.")
				}
				secKey := readName(secHdr+16) + "," + readName(secHdr)
				secAddr := binary.LittleEndian.Uint64(buf[secHdr+32 : secHdr+40])
				secExec := (flags & 0x80000400) != 0
				sections[secKey] = machoSeg{
					executable: secExec,
					mapped:     MappedSection{Address: secAddr, Buf: buf, Offset: int(secOffset), Size: int(secSize)},
				}
			}
		case 0x26:
			fsOff := int(binary.LittleEndian.Uint32(buf[command+8 : command+12]))
			fsSize := int(binary.LittleEndian.Uint32(buf[command+12 : command+16]))
			functionStarts = buf[fsOff : fsOff+fsSize]
		case 0x80000034:
			fixups := int(binary.LittleEndian.Uint32(buf[command+8 : command+12]))
			starts := fixups + int(binary.LittleEndian.Uint32(buf[fixups+4:fixups+8]))
			segCount := int(binary.LittleEndian.Uint32(buf[starts : starts+4]))
			for s := 0; s < segCount; s++ {
				segOff := int(binary.LittleEndian.Uint32(buf[starts+4+s*4 : starts+8+s*4]))
				if segOff != 0 {
					pointerFormat = binary.LittleEndian.Uint16(buf[starts+segOff+6 : starts+segOff+8])
					hasPointerFormat = true
				}
			}
		}
		command += cmdSize
	}

	if hasPointerFormat && pointerFormat != 2 && pointerFormat != 6 {
		return nil, fmt.Errorf("Unsupported Mach-O chained pointer format %d.", pointerFormat)
	}

	getSection := func(name string, executable bool) (MappedSection, error) {
		entry, ok := sections[name]
		if !ok || entry.mapped.Size == 0 || (executable && !entry.executable) {
			return MappedSection{}, fmt.Errorf("Missing Mach-O section %s.", name)
		}
		return entry.mapped, nil
	}

	decodePointer := func(value uint64) (uint64, bool) {
		if !hasPointerFormat {
			return value, true
		}
		if value>>63 != 0 {
			return 0, false
		}
		target := (value & 0xFFFFFFFFF) + (((value >> 36) & 0xFF) << 56)
		if pointerFormat == 6 {
			return textBase + target, true
		}
		return target, true
	}

	funcLookup := func(code MappedSection) (FunctionLookup, error) {
		if functionStarts == nil {
			return nil, errors.New("Phoenix host patching requires Mach-O function starts.")
		}
		var starts []uint64
		address := textBase
		offset := 0
		for offset < len(functionStarts) && functionStarts[offset] != 0 {
			var delta uint64
			var shift uint
			for {
				b := functionStarts[offset]
				offset++
				delta += uint64(b&0x7F) << shift
				shift += 7
				if (b & 0x80) == 0 {
					break
				}
			}
			address += delta
			starts = append(starts, address)
		}
		codeEnd := code.Address + uint64(code.Size)

		return func(reference CodeRange, patchSize uint64) (CodeRange, error) {
			low, high := 0, len(starts)
			for low < high {
				mid := (low + high) / 2
				if starts[mid] <= reference.Start {
					low = mid + 1
				} else {
					high = mid
				}
			}
			index := low - 1
			if index < 0 {
				return CodeRange{}, errors.New("Phoenix host experiment reference has no function boundary.")
			}
			start := starts[index]
			end := codeEnd
			if index+1 < len(starts) && starts[index+1] < end {
				end = starts[index+1]
			}
			if start < code.Address || reference.End > end || start+patchSize > end {
				return CodeRange{}, errors.New("Phoenix host experiment reference is outside a patchable function.")
			}
			return CodeRange{Start: start, End: end}, nil
		}, nil
	}

	var dataSegments []MappedSection
	for _, seg := range segments {
		if !seg.executable {
			dataSegments = append(dataSegments, seg.mapped)
		}
	}
	machine := binary.LittleEndian.Uint32(buf[4:8])
	return &NativeImage{
		Format:         "Mach-O",
		Machine:        machine,
		Is64Bit:        true,
		Text:           "__TEXT,__text",
		Constants:      "__TEXT,__const",
		Section:        getSection,
		DataSegments:   dataSegments,
		DecodePointer:  decodePointer,
		FunctionLookup: funcLookup,
	}, nil
}

func readNativeImage(buf []byte) (*NativeImage, error) {
	if len(buf) >= 2 && buf[0] == 0x4D && buf[1] == 0x5A {
		return readPE(buf)
	}
	if len(buf) >= 4 && binary.LittleEndian.Uint32(buf[0:4]) == 0xFEEDFACF {
		return readMachO(buf)
	}
	return readELF(buf)
}

func arm64PCRelativeAddress(instruction uint32, pc uint64) uint64 {
	immediate := uint64(((instruction>>5)&0x7FFFF)*4 + ((instruction >> 29) & 3))
	displacement := signExtend(immediate, 21)
	if instruction>>31 != 0 {
		return uint64(int64(pc-(pc%4096)) + displacement*4096)
	}
	return uint64(int64(pc) + displacement)
}

func arm64References(code MappedSection, slots map[uint64]struct{}) []CodeReference {
	if len(slots) == 0 || code.Size < 8 {
		return nil
	}
	view := code.View()
	wordCount := code.Size / 4
	address := code.Address
	limit := wordCount - 1
	var refs []CodeReference
	for idx := 0; idx < limit; idx++ {
		instruction := binary.LittleEndian.Uint32(view[idx*4 : idx*4+4])
		if (instruction & 0x9F000000) != 0x90000000 {
			continue
		}
		pc := address + uint64(idx*4)
		page := arm64PCRelativeAddress(instruction, pc)
		reg := instruction & 31
		endIdx := min(idx+5, wordCount)
		for nextIdx := idx + 1; nextIdx < endIdx; nextIdx++ {
			partner := binary.LittleEndian.Uint32(view[nextIdx*4 : nextIdx*4+4])
			if ((partner >> 5) & 31) != reg {
				continue
			}
			disp := uint64((partner >> 10) & 0xFFF)
			opcode := partner & 0xFFC00000
			var target uint64
			if opcode == 0x91000000 {
				target = page + disp
			} else if opcode == 0xF9400000 {
				target = page + disp*8
			} else {
				continue
			}
			if _, ok := slots[target]; ok {
				refs = append(refs, CodeReference{
					Start:  pc,
					End:    address + uint64((nextIdx+1)*4),
					Target: target,
				})
				break
			}
		}
	}
	return refs
}

func x64References(code MappedSection, slots map[uint64]struct{}) []CodeReference {
	if len(slots) == 0 || code.Size < 7 {
		return nil
	}
	view := code.View()
	end := len(view) - 5
	address := code.Address
	var refs []CodeReference
	for _, opcode := range []byte{0x8b, 0x8d} {
		pos := 1
		for pos < end {
			idx := bytes.IndexByte(view[pos:end], opcode)
			if idx < 0 {
				break
			}
			at := pos + idx
			prefix := view[at-1]
			if (prefix == 0x48 || prefix == 0x4C) && (view[at+1]&0xC7) == 5 {
				pc := address + uint64(at-1)
				disp := int32(binary.LittleEndian.Uint32(view[at+2 : at+6]))
				target := uint64(int64(pc) + 7 + int64(disp))
				if _, ok := slots[target]; ok {
					refs = append(refs, CodeReference{
						Start:  pc,
						End:    pc + 7,
						Target: target,
					})
				}
			}
			pos = at + 1
		}
	}
	return refs
}

func isNoFunctionBoundaryError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "no function boundary")
}
