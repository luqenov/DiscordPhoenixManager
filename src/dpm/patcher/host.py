from collections.abc import Callable, Iterator
from dataclasses import dataclass
import struct

from .native import (
    CodeRange,
    CodeReference,
    MappedSection,
    NativeImage,
    arm64_references,
    byte_sequence_offsets,
    read_native_image,
    relative_relocations,
    unwind_function_lookup,
    x64_references,
)

EXPERIMENTS = ("2026-11-phoenix-app-access", "2026-12-phoenix-app-access-desktop")


class MissingPhoenixHostExperimentError(ValueError):
    def __init__(self) -> None:
        super().__init__(f"Missing Phoenix host experiment {' or '.join(EXPERIMENTS)}.")


@dataclass(frozen=True)
class _ArchPatch:
    arch: str
    elf_machine: int
    pe_machine: int
    macho_machine: int
    relative_type: int
    references: Callable[[MappedSection, set[int]], Iterator[CodeReference]]
    return_true: bytes


_ARCH_PATCHES = (
    _ArchPatch(
        arch="arm64",
        elf_machine=0xB7,
        pe_machine=0xAA64,
        macho_machine=0x0100000C,
        relative_type=1027,
        references=arm64_references,
        return_true=bytes((0x20, 0x00, 0x80, 0x52, 0xC0, 0x03, 0x5F, 0xD6)),
    ),
    _ArchPatch(
        arch="x64",
        elf_machine=0x3E,
        pe_machine=0x8664,
        macho_machine=0x01000007,
        relative_type=8,
        references=x64_references,
        return_true=bytes((0xB0, 0x01, 0xC3)),
    ),
)


def _select_arch_patch(image: NativeImage) -> _ArchPatch:
    if not image.is_64bit:
        raise ValueError("Phoenix host patching requires a 64-bit x64 or ARM64 executable.")
    for patch in _ARCH_PATCHES:
        expected = (
            patch.pe_machine
            if image.format == "PE"
            else patch.macho_machine
            if image.format == "Mach-O"
            else patch.elf_machine
        )
        if image.machine == expected:
            return patch
    raise ValueError(f"Unsupported Phoenix host {image.format} architecture (0x{image.machine:x}).")


def _experiment_slots(
    image: NativeImage,
    rodata: MappedSection,
    relative_type: int | None,
    relocation_limit: int,
    experiment: str,
) -> set[int]:
    name = experiment.encode("utf-8")
    strings = {rodata.address + offset for offset in byte_sequence_offsets(rodata, name)}
    if not strings:
        raise MissingPhoenixHostExperimentError()

    width = 8
    length_bytes = struct.pack("<Q", len(name))
    slots: set[int] = set()
    decode_pointer = image.decode_pointer

    def has_experiment_length(seg: MappedSection, offset: int) -> bool:
        pos = seg.offset + offset + width
        return seg.buf[pos : pos + width] == length_bytes

    for seg in image.data_segments:
        if seg.size < 2 * width:
            continue
        buf = seg.buf
        search_start = seg.offset + width
        search_end = seg.end_offset
        pos = buf.find(length_bytes, search_start, search_end)
        while pos != -1:
            offset = pos - seg.offset - width
            if (seg.address + offset) % width == 0:
                value = struct.unpack_from("<Q", buf, seg.offset + offset)[0]
                pointer = decode_pointer(value) if decode_pointer is not None else value
                if pointer in strings:
                    slots.add(seg.address + offset)
            pos = buf.find(length_bytes, pos + 1, search_end)

    if relative_type is not None:
        for address, addend in relative_relocations(image.relocations, relative_type, relocation_limit):
            if addend not in strings or address % width != 0:
                continue
            for seg in image.data_segments:
                offset = address - seg.address
                if 0 <= offset <= seg.size - 2 * width and has_experiment_length(seg, offset):
                    slots.add(address)
                    break

    if not slots:
        raise ValueError(f"Missing Phoenix host table for experiment {experiment}.")

    definitions = set(slots)
    if relative_type is None:
        if decode_pointer is None:
            for target_ptr in definitions:
                needle = struct.pack("<Q", target_ptr)
                for seg in image.data_segments:
                    pos = seg.buf.find(needle, seg.offset, seg.end_offset)
                    while pos != -1:
                        offset = pos - seg.offset
                        if (seg.address + offset) % width == 0:
                            slots.add(seg.address + offset)
                        pos = seg.buf.find(needle, pos + 1, seg.end_offset)
        else:
            for seg in image.data_segments:
                alignment = (width - (seg.address % width)) % width
                buf = seg.buf
                for offset in range(alignment, seg.size - width + 1, width):
                    value = struct.unpack_from("<Q", buf, seg.offset + offset)[0]
                    if decode_pointer(value) in definitions:
                        slots.add(seg.address + offset)
    else:
        for address, addend in relative_relocations(image.relocations, relative_type, relocation_limit):
            if addend in definitions and address % width == 0:
                slots.add(address)

    return slots


def patch_phoenix_host(buf: bytearray) -> tuple[list[int], int]:
    image = read_native_image(buf)
    patch = _select_arch_patch(image)

    code = image.section(image.text, True)
    rodata = image.section(image.constants, False)

    if image.format != "ELF":
        assert image.function_lookup is not None
        find_range = image.function_lookup(code)

        def slots_for(experiment: str) -> set[int]:
            return _experiment_slots(image, rodata, None, 0, experiment)

        def find_function(reference: CodeRange, patch_size: int) -> int:
            try:
                return find_range(reference, patch_size).start - code.address
            except ValueError as error:
                if image.format != "PE" or "no function boundary" not in str(error):
                    raise
                ref = reference.start - code.address
                ref_end = reference.end - code.address
                begin = ref
                while begin > 0 and ref - begin < 64 and buf[code.offset + begin - 1] != 0xCC:
                    begin -= 1
                end = ref_end
                while end < code.size and end - ref_end < 64 and buf[code.offset + end] != 0xCC:
                    end += 1
                if (
                    (begin > 0 and buf[code.offset + begin - 1] != 0xCC)
                    or end >= code.size
                    or buf[code.offset + end] != 0xCC
                    or end - begin < patch_size
                ):
                    raise
                return begin
    else:
        relocation_limit = len(buf) // 4
        find_range = unwind_function_lookup(image, code)

        def slots_for(experiment: str) -> set[int]:
            return _experiment_slots(image, rodata, patch.relative_type, relocation_limit, experiment)

        def find_function(reference: CodeRange, patch_size: int) -> int:
            return find_range(reference, patch_size).start - code.address

    evaluators: set[int] = set()
    present = False
    for experiment in EXPERIMENTS:
        try:
            slots = slots_for(experiment)
        except MissingPhoenixHostExperimentError:
            continue
        present = True
        for reference in patch.references(code, slots):
            evaluators.add(find_function(CodeRange(reference.start, reference.end), len(patch.return_true)))

    if not present:
        raise MissingPhoenixHostExperimentError()
    if not evaluators:
        raise ValueError(
            f"No Phoenix host function references {' or '.join(EXPERIMENTS)} for {patch.arch}."
        )

    patch_len = len(patch.return_true)
    offsets: list[int] = []
    for evaluator in sorted(evaluators):
        file_offset = code.offset + evaluator
        buf[file_offset : file_offset + patch_len] = patch.return_true
        offsets.append(file_offset)
    return offsets, patch_len
