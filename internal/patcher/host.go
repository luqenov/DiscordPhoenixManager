package patcher

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strings"
)

var hostExperiments = []string{
	"2026-11-phoenix-app-access",
	"2026-12-phoenix-app-access-desktop",
}

var errMissingHostExperiment = errors.New(
	"Missing Phoenix host experiment " + strings.Join(hostExperiments, " or ") + ".",
)

type archPatch struct {
	arch         string
	elfMachine   uint32
	peMachine    uint32
	machoMachine uint32
	relativeType uint64
	references   func(MappedSection, map[uint64]struct{}) []CodeReference
	returnTrue   []byte
}

var archPatches = []archPatch{
	{
		arch:         "arm64",
		elfMachine:   0xB7,
		peMachine:    0xAA64,
		machoMachine: 0x0100000C,
		relativeType: 1027,
		references:   arm64References,
		returnTrue:   []byte{0x20, 0x00, 0x80, 0x52, 0xC0, 0x03, 0x5F, 0xD6},
	},
	{
		arch:         "x64",
		elfMachine:   0x3E,
		peMachine:    0x8664,
		machoMachine: 0x01000007,
		relativeType: 8,
		references:   x64References,
		returnTrue:   []byte{0xB0, 0x01, 0xC3},
	},
}

func selectArchPatch(image *NativeImage) (archPatch, error) {
	if !image.Is64Bit {
		return archPatch{}, errors.New("Phoenix host patching requires a 64-bit x64 or ARM64 executable.")
	}
	for _, p := range archPatches {
		expected := p.elfMachine
		switch image.Format {
		case "PE":
			expected = p.peMachine
		case "Mach-O":
			expected = p.machoMachine
		}
		if image.Machine == expected {
			return p, nil
		}
	}
	return archPatch{}, fmt.Errorf("Unsupported Phoenix host %s architecture (0x%x).", image.Format, image.Machine)
}

func experimentSlots(
	image *NativeImage,
	rodata MappedSection,
	hasRelType bool,
	relativeType uint64,
	relocationLimit int,
	experiment string,
) (map[uint64]struct{}, error) {
	name := []byte(experiment)
	strOffsets := byteSequenceOffsets(rodata, name)
	if len(strOffsets) == 0 {
		return nil, errMissingHostExperiment
	}
	stringsSet := make(map[uint64]struct{}, len(strOffsets))
	for _, off := range strOffsets {
		stringsSet[rodata.Address+uint64(off)] = struct{}{}
	}

	const width = 8
	var lengthBytes [8]byte
	binary.LittleEndian.PutUint64(lengthBytes[:], uint64(len(name)))
	slots := map[uint64]struct{}{}
	decodePointer := image.DecodePointer

	hasExperimentLength := func(seg MappedSection, offset int) bool {
		pos := seg.Offset + offset + width
		return bytes.Equal(seg.Buf[pos:pos+width], lengthBytes[:])
	}

	for _, seg := range image.DataSegments {
		if seg.Size < 2*width {
			continue
		}
		view := seg.View()
		pos := width
		for pos <= len(view)-width {
			idx := bytes.Index(view[pos:], lengthBytes[:])
			if idx < 0 {
				break
			}
			at := pos + idx
			offset := at - width
			if (seg.Address+uint64(offset))%width == 0 {
				value := binary.LittleEndian.Uint64(view[offset : offset+width])
				ptr := value
				ok := true
				if decodePointer != nil {
					ptr, ok = decodePointer(value)
				}
				if ok {
					if _, found := stringsSet[ptr]; found {
						slots[seg.Address+uint64(offset)] = struct{}{}
					}
				}
			}
			pos = at + 1
		}
	}

	if hasRelType {
		err := forEachRelativeRelocation(image.Relocations, relativeType, relocationLimit, func(address, addend uint64) {
			if _, found := stringsSet[addend]; !found || address%width != 0 {
				return
			}
			for _, seg := range image.DataSegments {
				if address < seg.Address {
					continue
				}
				offset := int(address - seg.Address)
				if offset >= 0 && offset <= seg.Size-2*width && hasExperimentLength(seg, offset) {
					slots[address] = struct{}{}
					break
				}
			}
		})
		if err != nil {
			return nil, err
		}
	}

	if len(slots) == 0 {
		return nil, fmt.Errorf("Missing Phoenix host table for experiment %s.", experiment)
	}

	definitions := make(map[uint64]struct{}, len(slots))
	for k := range slots {
		definitions[k] = struct{}{}
	}

	if !hasRelType {
		if decodePointer == nil {
			var needle [8]byte
			for targetPtr := range definitions {
				binary.LittleEndian.PutUint64(needle[:], targetPtr)
				for _, seg := range image.DataSegments {
					view := seg.View()
					pos := 0
					for pos <= len(view)-width {
						idx := bytes.Index(view[pos:], needle[:])
						if idx < 0 {
							break
						}
						offset := pos + idx
						if (seg.Address+uint64(offset))%width == 0 {
							slots[seg.Address+uint64(offset)] = struct{}{}
						}
						pos = offset + 1
					}
				}
			}
		} else {
			for _, seg := range image.DataSegments {
				alignment := int((width - (seg.Address % width)) % width)
				view := seg.View()
				for offset := alignment; offset <= seg.Size-width; offset += width {
					value := binary.LittleEndian.Uint64(view[offset : offset+width])
					if ptr, ok := decodePointer(value); ok {
						if _, found := definitions[ptr]; found {
							slots[seg.Address+uint64(offset)] = struct{}{}
						}
					}
				}
			}
		}
	} else {
		err := forEachRelativeRelocation(image.Relocations, relativeType, relocationLimit, func(address, addend uint64) {
			if _, found := definitions[addend]; found && address%width == 0 {
				slots[address] = struct{}{}
			}
		})
		if err != nil {
			return nil, err
		}
	}

	return slots, nil
}

func PatchPhoenixHost(buf []byte) ([]int, int, error) {
	image, err := readNativeImage(buf)
	if err != nil {
		return nil, 0, err
	}
	patch, err := selectArchPatch(image)
	if err != nil {
		return nil, 0, err
	}

	code, err := image.Section(image.Text, true)
	if err != nil {
		return nil, 0, err
	}
	rodata, err := image.Section(image.Constants, false)
	if err != nil {
		return nil, 0, err
	}

	var findRange FunctionLookup
	var slotsFor func(string) (map[uint64]struct{}, error)
	var findFunction func(CodeRange, uint64) (int, error)

	if image.Format != "ELF" {
		findRange, err = image.FunctionLookup(code)
		if err != nil {
			return nil, 0, err
		}
		slotsFor = func(experiment string) (map[uint64]struct{}, error) {
			return experimentSlots(image, rodata, false, 0, 0, experiment)
		}
		findFunction = func(reference CodeRange, patchSize uint64) (int, error) {
			rng, err := findRange(reference, patchSize)
			if err == nil {
				return int(rng.Start - code.Address), nil
			}
			if image.Format != "PE" || !isNoFunctionBoundaryError(err) {
				return 0, err
			}
			ref := int(reference.Start - code.Address)
			refEnd := int(reference.End - code.Address)
			begin := ref
			for begin > 0 && ref-begin < 64 && buf[code.Offset+begin-1] != 0xCC {
				begin--
			}
			end := refEnd
			for end < code.Size && end-refEnd < 64 && buf[code.Offset+end] != 0xCC {
				end++
			}
			if (begin > 0 && buf[code.Offset+begin-1] != 0xCC) ||
				end >= code.Size ||
				buf[code.Offset+end] != 0xCC ||
				uint64(end-begin) < patchSize {
				return 0, err
			}
			return begin, nil
		}
	} else {
		relocationLimit := len(buf) / 4
		findRange, err = unwindFunctionLookup(image, code)
		if err != nil {
			return nil, 0, err
		}
		slotsFor = func(experiment string) (map[uint64]struct{}, error) {
			return experimentSlots(image, rodata, true, patch.relativeType, relocationLimit, experiment)
		}
		findFunction = func(reference CodeRange, patchSize uint64) (int, error) {
			rng, err := findRange(reference, patchSize)
			if err != nil {
				return 0, err
			}
			return int(rng.Start - code.Address), nil
		}
	}

	evaluators := map[int]struct{}{}
	present := false
	for _, experiment := range hostExperiments {
		slots, err := slotsFor(experiment)
		if errors.Is(err, errMissingHostExperiment) {
			continue
		}
		if err != nil {
			return nil, 0, err
		}
		present = true
		for _, ref := range patch.references(code, slots) {
			fnOff, err := findFunction(CodeRange{Start: ref.Start, End: ref.End}, uint64(len(patch.returnTrue)))
			if err != nil {
				return nil, 0, err
			}
			evaluators[fnOff] = struct{}{}
		}
	}

	if !present {
		return nil, 0, errMissingHostExperiment
	}
	if len(evaluators) == 0 {
		return nil, 0, fmt.Errorf(
			"No Phoenix host function references %s for %s.",
			strings.Join(hostExperiments, " or "),
			patch.arch,
		)
	}

	sortedEvaluators := make([]int, 0, len(evaluators))
	for off := range evaluators {
		sortedEvaluators = append(sortedEvaluators, off)
	}
	sort.Ints(sortedEvaluators)

	patchLen := len(patch.returnTrue)
	offsets := make([]int, 0, len(sortedEvaluators))
	for _, evaluator := range sortedEvaluators {
		fileOffset := code.Offset + evaluator
		copy(buf[fileOffset:fileOffset+patchLen], patch.returnTrue)
		offsets = append(offsets, fileOffset)
	}
	return offsets, patchLen, nil
}
