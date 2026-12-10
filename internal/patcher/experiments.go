package patcher

import (
	"bytes"
	"encoding/binary"
	"errors"
)

var experimentTitles = []string{"DESKTOP_EXPERIMENTS", "Build Overrides", "Developer Options"}

const maxPanels = 256

type jumpTable struct {
	address      uint64
	branchBase   uint64
	entrySize    int
	scale        int64
	end          int
	index        int
	table        int
	target       int
	written      []int
	hasKnownOne  bool
	knownOne     int
}

type visibilityDispatch struct {
	address       uint64
	branchBase    uint64
	entrySize     int
	scale         int64
	start         int
	end           int
	firstPanel    int
	count         int
	visibleTarget func(CodeRange) func(uint64) bool
}

func matchesBytes(buf []byte, offset int, expected ...byte) bool {
	if offset < 0 || offset+len(expected) > len(buf) {
		return false
	}
	for i, b := range expected {
		if buf[offset+i] != b {
			return false
		}
	}
	return true
}

func readX64JumpTable(code MappedSection, offset int) *jumpTable {
	if offset > code.Size-16 {
		return nil
	}
	buf := code.Buf
	base := code.Offset + offset
	if (buf[base]&0xFB) != 0x48 || buf[base+1] != 0x8D {
		return nil
	}

	lea := buf[base+2]
	table := int(((buf[base] & 4) << 1) | ((lea >> 3) & 7))
	rex, operand, sib := buf[base+7], buf[base+9], buf[base+10]
	target := int(((rex & 4) << 1) | ((operand >> 3) & 7))
	index := int(((rex & 2) << 2) | ((sib >> 3) & 7))
	moveRex := byte(0x48 | ((target >> 3) << 2) | ((index >> 3) << 1) | (table >> 3))
	moveOperand := byte(4 | ((target & 7) << 3))
	moveSIB := byte(0x80 | ((index & 7) << 3) | (table & 7))

	if (lea&0xC7) != 5 ||
		!matchesBytes(buf, base+7, moveRex, 0x63, moveOperand, moveSIB) ||
		(table&7) == 5 ||
		table == 4 ||
		index == 4 ||
		target == 4 ||
		table == index ||
		target == table {
		return nil
	}

	add := base + 11
	opcode := buf[add+1]
	reg, rm := target, table
	if opcode == 0x01 {
		reg, rm = table, target
	}
	addRex := byte(0x48 | ((reg >> 3) << 2) | (rm >> 3))
	addOperand := byte(0xC0 | ((reg & 7) << 3) | (rm & 7))

	var jump []byte
	if target < 8 {
		jump = []byte{0xFF, byte(0xE0 | target)}
	} else {
		jump = []byte{0x41, 0xFF, byte(0xE0 | (target & 7))}
	}
	expectedAdd := append([]byte{addRex, opcode, addOperand}, jump...)
	if (opcode != 0x01 && opcode != 0x03) || !matchesBytes(buf, add, expectedAdd...) {
		return nil
	}

	disp := int32(binary.LittleEndian.Uint32(buf[base+3 : base+7]))
	tableAddress := uint64(int64(code.Address) + int64(offset) + 7 + int64(disp))
	return &jumpTable{
		address:    tableAddress,
		branchBase: tableAddress,
		entrySize:  4,
		scale:      1,
		end:        offset + 11 + 3 + len(jump),
		index:      index,
		table:      table,
		target:     target,
	}
}

func x64ReturnsTrue(code MappedSection, target, functionStart uint64) bool {
	if target < code.Address || functionStart < code.Address {
		return false
	}
	buf := code.Buf
	offset := code.Offset + int(target-code.Address)
	fnOffset := code.Offset + int(functionStart-code.Address)
	if offset < code.Offset || offset >= code.EndOffset() {
		return false
	}
	return buf[offset] == 0xC3 ||
		(matchesBytes(buf, fnOffset, 0x55, 0x48, 0x89, 0xE5) && matchesBytes(buf, offset, 0x5D, 0xC3))
}

func readX64VisibilityDispatch(code MappedSection, offset int) *visibilityDispatch {
	table := readX64JumpTable(code, offset)
	if table == nil || table.index == 0 || table.table == 0 || table.target == 0 {
		return nil
	}

	buf := code.Buf
	base := code.Offset
	compare := offset - 5
	index := table.index & 7
	extendedIndex := 0
	if table.index >= 8 {
		extendedIndex = 1
	}
	lea := compare - 3 - extendedIndex*2
	start := lea - 2
	if start < 0 {
		return nil
	}
	operand := buf[base+lea+extendedIndex+1]
	displacement := buf[base+lea+extendedIndex+2]
	firstPanel := int(-signExtend(uint64(displacement), 8))
	limit := int(buf[base+compare+2])

	if !matchesBytes(buf, base+start, 0xB0, 0x01) ||
		(extendedIndex != 0 && (buf[base+lea] != 0x44 || buf[base+compare-1] != 0x41)) ||
		buf[base+lea+extendedIndex] != 0x8D ||
		(operand&0xF8) != byte(0x40|(index<<3)) ||
		(operand&7) == 4 ||
		firstPanel < 0 ||
		limit > 0x7F ||
		!matchesBytes(buf, base+compare, 0x83, byte(0xF8|index), byte(limit), 0x77) {
		return nil
	}

	return &visibilityDispatch{
		address:    table.address,
		branchBase: table.branchBase,
		entrySize:  table.entrySize,
		scale:      table.scale,
		start:      start,
		end:        table.end,
		firstPanel: firstPanel,
		count:      limit + 1,
		visibleTarget: func(rng CodeRange) func(uint64) bool {
			return func(tgt uint64) bool {
				return x64ReturnsTrue(code, tgt, rng.Start)
			}
		},
	}
}

func isInsn(instruction, mask, opcode uint32) bool {
	return ((instruction ^ opcode) & mask) == 0
}

func regAt(instruction uint32, shift uint) int {
	return int((instruction >> shift) & 31)
}

func imm12(instruction uint32) int {
	return int((instruction >> 10) & 0xFFF)
}

func moveOne(instruction uint32) (int, bool) {
	if isInsn(instruction, 0xFFFFFFE0, 0x52800020) {
		return regAt(instruction, 0), true
	}
	return 0, false
}

func readU32(code MappedSection, offset int) uint32 {
	pos := code.Offset + offset
	return binary.LittleEndian.Uint32(code.Buf[pos : pos+4])
}

func containsInt(slice []int, value int) bool {
	for _, v := range slice {
		if v == value {
			return true
		}
	}
	return false
}

func readARM64JumpTable(code MappedSection, offset int) *jumpTable {
	if offset > code.Size-32 || !isInsn(readU32(code, offset), 0x9F000000, 0x90000000) {
		return nil
	}

	page := readU32(code, offset)
	add := readU32(code, offset+4)
	table := regAt(page, 0)
	if !isInsn(add, 0xFFC003FF, 0x91000000|uint32(table<<5)|uint32(table)) {
		return nil
	}

	extra := readU32(code, offset+8)
	bitExtract := isInsn(extra, 0xFFC00000, 0xD3400000)
	baseOffset := offset + 8
	if bitExtract {
		baseOffset = offset + 12
	}
	base := readU32(code, baseOffset)
	load := readU32(code, baseOffset+4)
	addOffset := readU32(code, baseOffset+8)
	target := regAt(base, 0)
	index := regAt(load, 16)

	entrySize := 0
	if isInsn(load, 0xFFE0FC00, 0x38606800) {
		entrySize = 1
	} else if isInsn(load, 0xFFE0FC00, 0x78607800) {
		entrySize = 2
	}

	loadReg := regAt(load, 0)
	if entrySize == 0 ||
		!isInsn(base, 0x9F000000, 0x10000000) ||
		regAt(load, 5) != table ||
		table == index ||
		target == table ||
		target == index ||
		loadReg == target ||
		(bitExtract && (regAt(extra, 0) == table || regAt(extra, 0) == index)) ||
		!isInsn(addOffset, 0xFFFFFFFF, 0x8B000800|uint32(loadReg<<16)|uint32(target<<5)|uint32(target)) {
		return nil
	}

	knownOne, hasKnownOne := moveOne(readU32(code, baseOffset+12))
	branch := baseOffset + 12
	if hasKnownOne {
		branch = baseOffset + 16
	}
	if !isInsn(readU32(code, branch), 0xFFFFFFFF, 0xD61F0000|uint32(target<<5)) || (hasKnownOne && knownOne == target) {
		return nil
	}

	written := []int{table, target, loadReg}
	if bitExtract {
		written = append(written, regAt(extra, 0))
	}
	return &jumpTable{
		address:     arm64PCRelativeAddress(page, code.Address+uint64(offset)) + uint64(imm12(add)),
		branchBase:  arm64PCRelativeAddress(base, code.Address+uint64(baseOffset)),
		entrySize:   entrySize,
		scale:       4,
		end:         branch + 4,
		index:       index,
		written:     written,
		hasKnownOne: hasKnownOne,
		knownOne:    knownOne,
	}
}

func arm64VisibleTarget(
	code MappedSection,
	switchStart int,
	hasKnownOne bool,
	knownOne int,
	written []int,
	rng CodeRange,
) func(uint64) bool {
	first := int(rng.Start - code.Address)
	end := int(rng.End - code.Address)
	for _, offset := range []int{first, first + 4} {
		if hasKnownOne || offset+8 > switchStart {
			break
		}
		initialized, ok := moveOne(readU32(code, offset))
		branch := readU32(code, offset+4)
		target := offset + 4 + int(signExtend(uint64((branch>>5)&0x3FFF), 14)*4)
		if ok && isInsn(branch, 0x7F000000, 0x36000000) && target == switchStart && !containsInt(written, initialized) {
			knownOne = initialized
			hasKnownOne = true
		}
	}

	return func(address uint64) bool {
		if address < code.Address {
			return false
		}
		offset := int(address - code.Address)
		if offset < first || offset > end-4 {
			return false
		}
		initialized, ok := moveOne(readU32(code, offset))
		result := knownOne
		hasResult := hasKnownOne
		if ok {
			result = initialized
			hasResult = true
			offset += 4
		}
		if !hasResult || result == 31 || offset > end-4 {
			return false
		}
		branch := readU32(code, offset)
		outlined := isInsn(branch, 0xFC000000, 0x14000000)
		if outlined {
			offset += int(signExtend(uint64(branch&0x3FFFFFF), 26) * 4)
		}
		limit := end
		if outlined {
			limit = code.Size
		}
		return offset >= 0 &&
			offset <= limit-8 &&
			readU32(code, offset) == (0x12000000|uint32(result<<5)) &&
			readU32(code, offset+4) == 0xD65F03C0
	}
}

func readARM64VisibilityDispatch(code MappedSection, offset int) *visibilityDispatch {
	table := readARM64JumpTable(code, offset)
	if table == nil || offset < 20 {
		return nil
	}

	bitExtract := isInsn(readU32(code, offset-4), 0xFFC00000, 0xD3400000)
	bounds := offset - 4
	if bitExtract {
		bounds = offset - 8
	}
	compare := readU32(code, bounds-4)
	cset := isInsn(readU32(code, bounds-8), 0xFFFF0FE0, 0x1A9F07E0)
	start := bounds - 8
	if cset {
		start = bounds - 12
	}
	if start < 0 {
		return nil
	}
	sub := readU32(code, start)
	if !isInsn(readU32(code, bounds), 0xFF00001F, 0x54000008) ||
		!isInsn(compare, 0xFFC003FF, 0x7100001F|uint32(table.index<<5)) ||
		!isInsn(sub, 0xFFC0001F, 0x51000000|uint32(table.index)) ||
		(cset && regAt(readU32(code, bounds-8), 0) == table.index) ||
		(bitExtract && regAt(readU32(code, offset-4), 0) == table.index) {
		return nil
	}

	written := make([]int, 0, len(table.written)+3)
	written = append(written, table.index)
	written = append(written, table.written...)
	if cset {
		written = append(written, regAt(readU32(code, bounds-8), 0))
	}
	if bitExtract {
		written = append(written, regAt(readU32(code, offset-4), 0))
	}

	return &visibilityDispatch{
		address:    table.address,
		branchBase: table.branchBase,
		entrySize:  table.entrySize,
		scale:      table.scale,
		start:      start,
		end:        table.end,
		firstPanel: imm12(sub),
		count:      imm12(compare) + 1,
		visibleTarget: func(rng CodeRange) func(uint64) bool {
			return arm64VisibleTarget(code, start, table.hasKnownOne, table.knownOne, written, rng)
		},
	}
}

func stringAddresses(sections []MappedSection, text string) []uint64 {
	needle := []byte(text)
	var result []uint64
	for _, sec := range sections {
		for _, off := range byteSequenceOffsets(sec, needle) {
			result = append(result, sec.Address+uint64(off))
		}
	}
	return result
}

func readTargets(
	sections []MappedSection,
	address, branchBase uint64,
	entrySize int,
	scale int64,
	start, end uint64,
	count int,
) (MappedSection, int, []uint64, bool) {
	var sec MappedSection
	found := false
	for _, candidate := range sections {
		if address >= candidate.Address && address < candidate.Address+uint64(candidate.Size) {
			sec = candidate
			found = true
			break
		}
	}
	if !found {
		return MappedSection{}, 0, nil, false
	}

	buf := sec.Buf
	offset := int(address - sec.Address)
	limit := min(offset+count*entrySize, sec.Size)
	var targets []uint64
	for entry := offset; entry+entrySize <= limit; entry += entrySize {
		filePos := sec.Offset + entry
		var disp int64
		switch entrySize {
		case 1:
			disp = int64(buf[filePos])
		case 2:
			disp = int64(binary.LittleEndian.Uint16(buf[filePos : filePos+2]))
		default:
			disp = int64(int32(binary.LittleEndian.Uint32(buf[filePos : filePos+4])))
		}
		target := uint64(int64(branchBase) + disp*scale)
		if target < start || target >= end {
			break
		}
		targets = append(targets, target)
	}
	return sec, offset, targets, true
}

func findTitleTable(
	code MappedSection,
	stringsSecs, sections []MappedSection,
	findRange FunctionLookup,
	findRefs func(MappedSection, map[uint64]struct{}) []CodeReference,
	readTable func(MappedSection, int) *jumpTable,
	step int,
) (*jumpTable, []int, error) {
	labels := make([][]uint64, len(experimentTitles))
	allLabelAddrs := map[uint64]struct{}{}
	labelSets := make([]map[uint64]struct{}, len(experimentTitles))
	for i, title := range experimentTitles {
		addrs := stringAddresses(stringsSecs, title)
		labels[i] = addrs
		set := make(map[uint64]struct{}, len(addrs))
		for _, a := range addrs {
			set[a] = struct{}{}
			allLabelAddrs[a] = struct{}{}
		}
		labelSets[i] = set
	}

	references := findRefs(code, allLabelAddrs)

	type titleCandidate struct {
		table  *jumpTable
		panels []int
	}
	var candidates []titleCandidate
	checkedFunctions := map[uint64]struct{}{}

	for _, ref := range references {
		if _, ok := labelSets[0][ref.Target]; !ok {
			continue
		}
		rng, err := findRange(CodeRange{Start: ref.Start, End: ref.End}, 0)
		if err != nil {
			return nil, nil, err
		}
		if _, seen := checkedFunctions[rng.Start]; seen {
			continue
		}
		checkedFunctions[rng.Start] = struct{}{}

		var within []CodeReference
		for _, r := range references {
			if r.Start >= rng.Start && r.End <= rng.End {
				within = append(within, r)
			}
		}
		branches := make([][]CodeReference, len(labelSets))
		allMatched := true
		for i, set := range labelSets {
			for _, r := range within {
				if _, ok := set[r.Target]; ok {
					branches[i] = append(branches[i], r)
				}
			}
			if len(branches[i]) == 0 {
				allMatched = false
				break
			}
		}
		if !allMatched {
			continue
		}

		firstTitleAddr := within[0].Start
		for _, r := range within[1:] {
			if r.Start < firstTitleAddr {
				firstTitleAddr = r.Start
			}
		}
		firstTitle := int(firstTitleAddr - code.Address)
		for offset := int(rng.Start - code.Address); offset < firstTitle; offset += step {
			table := readTable(code, offset)
			if table == nil || table.end > firstTitle {
				continue
			}
			_, _, entries, ok := readTargets(
				sections,
				table.address,
				table.branchBase,
				table.entrySize,
				table.scale,
				code.Address+uint64(table.end),
				rng.End,
				maxPanels,
			)
			if !ok || len(entries) == 0 {
				continue
			}

			panels := make([]int, len(branches))
			valid := true
			seenPanels := map[int]struct{}{}
			for bIdx, matches := range branches {
				indices := map[int]struct{}{}
				for _, match := range matches {
					var maxTarget uint64
					hasPreceding := false
					for _, e := range entries {
						if e <= match.Start && (!hasPreceding || e > maxTarget) {
							maxTarget = e
							hasPreceding = true
						}
					}
					if !hasPreceding {
						indices[-1] = struct{}{}
						continue
					}
					firstIdx, lastIdx := -1, -1
					for idx, e := range entries {
						if e == maxTarget {
							if firstIdx < 0 {
								firstIdx = idx
							}
							lastIdx = idx
						}
					}
					if firstIdx == lastIdx {
						indices[firstIdx] = struct{}{}
					} else {
						indices[-1] = struct{}{}
					}
				}
				panel := -1
				if len(indices) == 1 {
					for p := range indices {
						panel = p
					}
				}
				if panel < 0 {
					valid = false
					break
				}
				panels[bIdx] = panel
				seenPanels[panel] = struct{}{}
			}
			if valid && len(seenPanels) == len(experimentTitles) {
				candidates = append(candidates, titleCandidate{table: table, panels: panels})
			}
		}
	}

	if len(candidates) == 1 {
		return candidates[0].table, candidates[0].panels, nil
	}
	if len(candidates) == 0 &&
		len(stringAddresses(stringsSecs, "devtools-experiments")) > 0 &&
		len(stringAddresses(stringsSecs, "settings-show-dev-tools")) > 0 {
		return nil, nil, errors.New(
			"This build puts Experiments inside Dev Tools. It has no supported standalone Experiments entry.",
		)
	}
	return nil, nil, errors.New("Could not uniquely identify the Phoenix settings panel titles.")
}

func visibilityRange(
	code MappedSection,
	findRange FunctionLookup,
	start, end int,
	allowLeaf bool,
) (CodeRange, error) {
	ref := CodeRange{Start: code.Address + uint64(start), End: code.Address + uint64(end)}
	rng, err := findRange(ref, 0)
	if err == nil {
		return rng, nil
	}
	if !allowLeaf || !isNoFunctionBoundaryError(err) {
		return CodeRange{}, err
	}
	s := code.Address
	if ref.Start > code.Address+128 {
		s = ref.Start - 128
	}
	e := min(code.Address+uint64(code.Size), ref.End+128)
	return CodeRange{Start: s, End: e}, nil
}

func PatchExperimentSettings(buf []byte) (bool, error) {
	image, err := readNativeImage(buf)
	if err != nil {
		return false, err
	}
	arm64 := image.Machine == 0xB7 || image.Machine == 0xAA64 || image.Machine == 0x0100000C
	if !image.Is64Bit || (!arm64 && image.Machine != 0x3E && image.Machine != 0x8664 && image.Machine != 0x01000007) {
		return false, errors.New("Experiments settings patching requires an x64 or ARM64 Phoenix executable.")
	}

	code, err := image.Section(image.Text, true)
	if err != nil {
		return false, err
	}
	rodata, err := image.Section(image.Constants, false)
	if err != nil {
		return false, err
	}

	var stringsSecs, sections []MappedSection
	if image.Format == "Mach-O" {
		cstring, err := image.Section("__TEXT,__cstring", false)
		if err != nil {
			return false, err
		}
		stringsSecs = []MappedSection{cstring, rodata}
		sections = []MappedSection{rodata, code}
	} else {
		stringsSecs = []MappedSection{rodata}
		sections = []MappedSection{rodata}
	}

	var findRange FunctionLookup
	if image.Format == "ELF" {
		findRange, err = unwindFunctionLookup(image, code)
	} else {
		findRange, err = image.FunctionLookup(code)
	}
	if err != nil {
		return false, err
	}

	findRefs := x64References
	readTable := readX64JumpTable
	readVisibility := readX64VisibilityDispatch
	step := 1
	if arm64 {
		findRefs = arm64References
		readTable = readARM64JumpTable
		readVisibility = readARM64VisibilityDispatch
		step = 4
	}

	table, panels, err := findTitleTable(code, stringsSecs, sections, findRange, findRefs, readTable, step)
	if err != nil {
		return false, err
	}

	maxPanel := panels[0]
	for _, p := range panels[1:] {
		if p > maxPanel {
			maxPanel = p
		}
	}
	nearby := map[uint64]struct{}{}
	for count := maxPanel + 1; count <= maxPanels; count++ {
		nearby[table.address+uint64(count*table.entrySize)] = struct{}{}
	}

	type patchCandidate struct {
		sec       MappedSection
		entrySize int
		offset    int
		source    int
	}
	var candidates []patchCandidate

	for _, ref := range findRefs(code, nearby) {
		dispatch := readVisibility(code, int(ref.Start-code.Address))
		if dispatch == nil || dispatch.address != ref.Target || dispatch.count > maxPanels {
			continue
		}

		indices := make([]int, len(panels))
		outOfBounds := false
		for i, panel := range panels {
			idx := panel - dispatch.firstPanel
			if idx < 0 || idx >= dispatch.count {
				outOfBounds = true
				break
			}
			indices[i] = idx
		}
		if outOfBounds {
			continue
		}

		rng, err := visibilityRange(code, findRange, dispatch.start, dispatch.end, image.Format == "PE")
		if err != nil {
			return false, err
		}
		inlineTable := dispatch.address >= code.Address && dispatch.address < code.Address+uint64(code.Size)
		end := rng.End
		if inlineTable && dispatch.address < end {
			end = dispatch.address
		}

		sec, base, targets, ok := readTargets(
			sections,
			dispatch.address,
			dispatch.branchBase,
			dispatch.entrySize,
			dispatch.scale,
			rng.Start,
			end,
			dispatch.count,
		)
		if !ok || len(targets) != dispatch.count {
			continue
		}

		experimentsIdx, buildOverridesIdx, developerOptionsIdx := indices[0], indices[1], indices[2]
		returnsTrue := dispatch.visibleTarget(rng)
		restricted := targets[buildOverridesIdx]
		if restricted != targets[developerOptionsIdx] || returnsTrue(restricted) {
			continue
		}

		visible := map[uint64]struct{}{}
		firstVisibleIdx := -1
		for idx, tgt := range targets {
			if idx != experimentsIdx && returnsTrue(tgt) {
				visible[tgt] = struct{}{}
				if firstVisibleIdx < 0 {
					firstVisibleIdx = idx
				}
			}
		}
		if len(visible) == 1 {
			var visibleTarget uint64
			for t := range visible {
				visibleTarget = t
			}
			if targets[experimentsIdx] == restricted || targets[experimentsIdx] == visibleTarget {
				offset := base + experimentsIdx*dispatch.entrySize
				source := base + firstVisibleIdx*dispatch.entrySize
				candidates = append(candidates, patchCandidate{
					sec:       sec,
					entrySize: dispatch.entrySize,
					offset:    offset,
					source:    source,
				})
			}
		}
	}

	if len(candidates) != 1 {
		return false, errors.New("Could not uniquely identify the Phoenix Experiments settings visibility entry.")
	}

	cand := candidates[0]
	dstPos := cand.sec.Offset + cand.offset
	srcPos := cand.sec.Offset + cand.source
	newBytes := append([]byte(nil), cand.sec.Buf[srcPos:srcPos+cand.entrySize]...)
	changed := !bytes.Equal(cand.sec.Buf[dstPos:dstPos+cand.entrySize], newBytes)
	copy(cand.sec.Buf[dstPos:dstPos+cand.entrySize], newBytes)
	return changed, nil
}
