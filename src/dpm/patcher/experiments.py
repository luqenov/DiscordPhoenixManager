from collections.abc import Callable
from dataclasses import dataclass
import struct

from .native import (
    CodeRange,
    MappedSection,
    arm64_pc_relative_address,
    arm64_references,
    byte_sequence_offsets,
    read_native_image,
    sign_extend,
    unwind_function_lookup,
    x64_references,
)

TITLES = ("DESKTOP_EXPERIMENTS", "Build Overrides", "Developer Options")
MAX_PANELS = 256


@dataclass(frozen=True)
class _JumpTable:
    address: int
    branch_base: int
    entry_size: int
    scale: int
    end: int
    index: int
    table: int = 0
    target: int = 0
    written: tuple[int, ...] = ()
    known_one: int | None = None


@dataclass(frozen=True)
class _VisibilityDispatch:
    address: int
    branch_base: int
    entry_size: int
    scale: int
    start: int
    end: int
    first_panel: int
    count: int
    visible_target: Callable[[CodeRange], Callable[[int], bool]]


def _matches(buf: bytearray, offset: int, *expected: int) -> bool:
    if offset < 0 or offset + len(expected) > len(buf):
        return False
    for index, byte in enumerate(expected):
        if buf[offset + index] != byte:
            return False
    return True


def _read_x64_jump_table(code: MappedSection, offset: int) -> _JumpTable | None:
    if offset > code.size - 16:
        return None
    buf = code.buf
    base = code.offset + offset
    if (buf[base] & 0xFB) != 0x48 or buf[base + 1] != 0x8D:
        return None

    lea = buf[base + 2]
    table = ((buf[base] & 4) << 1) | ((lea >> 3) & 7)
    rex, _, operand, sib = buf[base + 7 : base + 11]
    target = ((rex & 4) << 1) | ((operand >> 3) & 7)
    index = ((rex & 2) << 2) | ((sib >> 3) & 7)
    move_rex = 0x48 | ((target >> 3) << 2) | ((index >> 3) << 1) | (table >> 3)
    move_operand = 4 | ((target & 7) << 3)
    move_sib = 0x80 | ((index & 7) << 3) | (table & 7)
    if (
        (lea & 0xC7) != 5
        or not _matches(buf, base + 7, move_rex, 0x63, move_operand, move_sib)
        or (table & 7) == 5
        or table == 4
        or index == 4
        or target == 4
        or table == index
        or target == table
    ):
        return None

    add = base + 11
    opcode = buf[add + 1]
    reg, rm = (table, target) if opcode == 0x01 else (target, table)
    add_rex = 0x48 | ((reg >> 3) << 2) | (rm >> 3)
    add_operand = 0xC0 | ((reg & 7) << 3) | (rm & 7)
    jump = (0xFF, 0xE0 | target) if target < 8 else (0x41, 0xFF, 0xE0 | (target & 7))
    if opcode not in (0x01, 0x03) or not _matches(buf, add, add_rex, opcode, add_operand, *jump):
        return None

    disp = struct.unpack_from("<i", buf, base + 3)[0]
    table_address = code.address + offset + 7 + disp
    return _JumpTable(
        address=table_address,
        branch_base=table_address,
        entry_size=4,
        scale=1,
        end=offset + 11 + 3 + len(jump),
        index=index,
        table=table,
        target=target,
    )


def _x64_returns_true(code: MappedSection, target: int, function_start: int) -> bool:
    buf = code.buf
    offset = code.offset + (target - code.address)
    fn_offset = code.offset + (function_start - code.address)
    if offset < code.offset or offset >= code.end_offset:
        return False
    return buf[offset] == 0xC3 or (
        _matches(buf, fn_offset, 0x55, 0x48, 0x89, 0xE5) and _matches(buf, offset, 0x5D, 0xC3)
    )


def _read_x64_visibility_dispatch(code: MappedSection, offset: int) -> _VisibilityDispatch | None:
    table = _read_x64_jump_table(code, offset)
    if table is None or 0 in (table.index, table.table, table.target):
        return None

    buf = code.buf
    base = code.offset
    compare = offset - 5
    index = table.index & 7
    extended_index = 1 if table.index >= 8 else 0
    lea = compare - 3 - extended_index * 2
    start = lea - 2
    if start < 0:
        return None
    operand = buf[base + lea + extended_index + 1]
    displacement = buf[base + lea + extended_index + 2]
    first_panel = -sign_extend(displacement, 8)
    limit = buf[base + compare + 2]
    if (
        not _matches(buf, base + start, 0xB0, 0x01)
        or (extended_index and (buf[base + lea] != 0x44 or buf[base + compare - 1] != 0x41))
        or buf[base + lea + extended_index] != 0x8D
        or (operand & 0xF8) != (0x40 | (index << 3))
        or (operand & 7) == 4
        or first_panel < 0
        or limit > 0x7F
        or not _matches(buf, base + compare, 0x83, 0xF8 | index, limit, 0x77)
    ):
        return None

    return _VisibilityDispatch(
        address=table.address,
        branch_base=table.branch_base,
        entry_size=table.entry_size,
        scale=table.scale,
        start=start,
        end=table.end,
        first_panel=first_panel,
        count=limit + 1,
        visible_target=lambda rng: (lambda tgt: _x64_returns_true(code, tgt, rng.start)),
    )


def _is_insn(instruction: int, mask: int, opcode: int) -> bool:
    return ((instruction ^ opcode) & mask) == 0


def _reg(instruction: int, shift: int = 0) -> int:
    return (instruction >> shift) & 31


def _imm12(instruction: int) -> int:
    return (instruction >> 10) & 0xFFF


def _move_one(instruction: int) -> int | None:
    return _reg(instruction) if _is_insn(instruction, 0xFFFFFFE0, 0x52800020) else None


def _read_u32(code: MappedSection, offset: int) -> int:
    return struct.unpack_from("<I", code.buf, code.offset + offset)[0]


def _read_arm64_jump_table(code: MappedSection, offset: int) -> _JumpTable | None:
    if offset > code.size - 32 or not _is_insn(_read_u32(code, offset), 0x9F000000, 0x90000000):
        return None

    page = _read_u32(code, offset)
    add = _read_u32(code, offset + 4)
    table = _reg(page)
    if not _is_insn(add, 0xFFC003FF, 0x91000000 | (table << 5) | table):
        return None

    extra = _read_u32(code, offset + 8)
    bit_extract = _is_insn(extra, 0xFFC00000, 0xD3400000)
    base_offset = offset + (12 if bit_extract else 8)
    base = _read_u32(code, base_offset)
    load = _read_u32(code, base_offset + 4)
    add_offset = _read_u32(code, base_offset + 8)
    target = _reg(base)
    index = _reg(load, 16)
    if _is_insn(load, 0xFFE0FC00, 0x38606800):
        entry_size = 1
    elif _is_insn(load, 0xFFE0FC00, 0x78607800):
        entry_size = 2
    else:
        entry_size = 0

    if (
        not entry_size
        or not _is_insn(base, 0x9F000000, 0x10000000)
        or _reg(load, 5) != table
        or table == index
        or target == table
        or target == index
        or _reg(load) == target
        or (bit_extract and _reg(extra) in (table, index))
        or not _is_insn(add_offset, 0xFFFFFFFF, 0x8B000800 | (_reg(load) << 16) | (target << 5) | target)
    ):
        return None

    known_one = _move_one(_read_u32(code, base_offset + 12))
    branch = base_offset + (12 if known_one is None else 16)
    if not _is_insn(_read_u32(code, branch), 0xFFFFFFFF, 0xD61F0000 | (target << 5)) or known_one == target:
        return None

    written = (table, target, _reg(load), *([_reg(extra)] if bit_extract else []))
    return _JumpTable(
        address=arm64_pc_relative_address(page, code.address + offset) + _imm12(add),
        branch_base=arm64_pc_relative_address(base, code.address + base_offset),
        entry_size=entry_size,
        scale=4,
        end=branch + 4,
        index=index,
        written=written,
        known_one=known_one,
    )


def _arm64_visible_target(
    code: MappedSection,
    switch_start: int,
    known_one: int | None,
    written: tuple[int, ...],
    rng: CodeRange,
) -> Callable[[int], bool]:
    first = rng.start - code.address
    end = rng.end - code.address
    for offset in (first, first + 4):
        if known_one is not None or offset + 8 > switch_start:
            break
        initialized = _move_one(_read_u32(code, offset))
        branch = _read_u32(code, offset + 4)
        target = offset + 4 + sign_extend((branch >> 5) & 0x3FFF, 14) * 4
        if (
            initialized is not None
            and _is_insn(branch, 0x7F000000, 0x36000000)
            and target == switch_start
            and initialized not in written
        ):
            known_one = initialized

    def check(address: int) -> bool:
        offset = address - code.address
        if offset < first or offset > end - 4:
            return False
        initialized = _move_one(_read_u32(code, offset))
        result = initialized if initialized is not None else known_one
        if initialized is not None:
            offset += 4
        if result is None or result == 31 or offset > end - 4:
            return False
        branch = _read_u32(code, offset)
        outlined = _is_insn(branch, 0xFC000000, 0x14000000)
        if outlined:
            offset += sign_extend(branch & 0x3FFFFFF, 26) * 4
        limit = code.size if outlined else end
        return (
            0 <= offset <= limit - 8
            and _read_u32(code, offset) == (0x12000000 | (result << 5))
            and _read_u32(code, offset + 4) == 0xD65F03C0
        )

    return check


def _read_arm64_visibility_dispatch(code: MappedSection, offset: int) -> _VisibilityDispatch | None:
    table = _read_arm64_jump_table(code, offset)
    if table is None or offset < 20:
        return None

    bit_extract = _is_insn(_read_u32(code, offset - 4), 0xFFC00000, 0xD3400000)
    bounds = offset - (8 if bit_extract else 4)
    compare = _read_u32(code, bounds - 4)
    cset = _is_insn(_read_u32(code, bounds - 8), 0xFFFF0FE0, 0x1A9F07E0)
    start = bounds - (12 if cset else 8)
    if start < 0:
        return None
    sub = _read_u32(code, start)
    if (
        not _is_insn(_read_u32(code, bounds), 0xFF00001F, 0x54000008)
        or not _is_insn(compare, 0xFFC003FF, 0x7100001F | (table.index << 5))
        or not _is_insn(sub, 0xFFC0001F, 0x51000000 | table.index)
        or (cset and _reg(_read_u32(code, bounds - 8)) == table.index)
        or (bit_extract and _reg(_read_u32(code, offset - 4)) == table.index)
    ):
        return None

    written = [table.index, *table.written]
    if cset:
        written.append(_reg(_read_u32(code, bounds - 8)))
    if bit_extract:
        written.append(_reg(_read_u32(code, offset - 4)))
    written_tuple = tuple(written)

    return _VisibilityDispatch(
        address=table.address,
        branch_base=table.branch_base,
        entry_size=table.entry_size,
        scale=table.scale,
        start=start,
        end=table.end,
        first_panel=_imm12(sub),
        count=_imm12(compare) + 1,
        visible_target=lambda rng: _arm64_visible_target(code, start, table.known_one, written_tuple, rng),
    )


def _string_addresses(sections: list[MappedSection], text: str) -> list[int]:
    needle = text.encode("utf-8")
    result: list[int] = []
    for sec in sections:
        for offset in byte_sequence_offsets(sec, needle):
            result.append(sec.address + offset)
    return result


def _read_targets(
    sections: list[MappedSection],
    address: int,
    branch_base: int,
    entry_size: int,
    scale: int,
    start: int,
    end: int,
    count: int = MAX_PANELS,
) -> tuple[MappedSection, int, list[int]] | None:
    section = next(
        (sec for sec in sections if sec.address <= address < sec.address + sec.size),
        None,
    )
    if section is None:
        return None

    buf = section.buf
    offset = address - section.address
    targets: list[int] = []
    limit = min(offset + count * entry_size, section.size)
    entry = offset
    while entry + entry_size <= limit:
        file_pos = section.offset + entry
        if entry_size == 1:
            displacement = buf[file_pos]
        elif entry_size == 2:
            displacement = struct.unpack_from("<H", buf, file_pos)[0]
        else:
            displacement = struct.unpack_from("<i", buf, file_pos)[0]
        target = branch_base + displacement * scale
        if target < start or target >= end:
            break
        targets.append(target)
        entry += entry_size
    return section, offset, targets


def _find_title_table(
    code: MappedSection,
    strings: list[MappedSection],
    sections: list[MappedSection],
    find_range: Callable[[CodeRange, int], CodeRange],
    find_references: Callable[[MappedSection, set[int]], object],
    read_table: Callable[[MappedSection, int], _JumpTable | None],
    step: int,
) -> tuple[_JumpTable, list[int]]:
    labels = [_string_addresses(strings, title) for title in TITLES]
    all_label_addrs = {addr for group in labels for addr in group}
    references = list(find_references(code, all_label_addrs))
    label_sets = [set(group) for group in labels]

    candidates: list[tuple[_JumpTable, list[int]]] = []
    checked_functions: set[int] = set()
    for reference in references:
        if reference.target not in label_sets[0]:
            continue
        rng = find_range(CodeRange(reference.start, reference.end), 0)
        if rng.start in checked_functions:
            continue
        checked_functions.add(rng.start)
        within = [ref for ref in references if ref.start >= rng.start and ref.end <= rng.end]
        branches = [[ref for ref in within if ref.target in addr_set] for addr_set in label_sets]
        if any(not matches for matches in branches):
            continue

        first_title = min(ref.start for ref in within) - code.address
        for offset in range(rng.start - code.address, first_title, step):
            table = read_table(code, offset)
            if table is None or table.end > first_title:
                continue
            read_result = _read_targets(
                sections,
                table.address,
                table.branch_base,
                table.entry_size,
                table.scale,
                code.address + table.end,
                rng.end,
            )
            if read_result is None or not read_result[2]:
                continue
            entries = read_result[2]
            panels: list[int] = []
            for matches in branches:
                indices: set[int] = set()
                for match in matches:
                    preceding = [entry for entry in entries if entry <= match.start]
                    if not preceding:
                        indices.add(-1)
                        continue
                    target = max(preceding)
                    first_idx = entries.index(target)
                    last_idx = len(entries) - 1 - entries[::-1].index(target)
                    indices.add(first_idx if first_idx == last_idx else -1)
                panels.append(next(iter(indices)) if len(indices) == 1 else -1)
            if all(panel >= 0 for panel in panels) and len(set(panels)) == len(TITLES):
                candidates.append((table, panels))

    if len(candidates) == 1:
        return candidates[0]
    if not candidates and all(
        _string_addresses(strings, title) for title in ("devtools-experiments", "settings-show-dev-tools")
    ):
        raise ValueError(
            "This build puts Experiments inside Dev Tools. It has no supported standalone Experiments entry."
        )
    raise ValueError("Could not uniquely identify the Phoenix settings panel titles.")


def _visibility_range(
    code: MappedSection,
    find_range: Callable[[CodeRange, int], CodeRange],
    start: int,
    end: int,
    allow_leaf: bool,
) -> CodeRange:
    reference = CodeRange(code.address + start, code.address + end)
    try:
        return find_range(reference, 0)
    except ValueError as error:
        if not allow_leaf or "no function boundary" not in str(error):
            raise
        return CodeRange(
            start=max(code.address, reference.start - 128),
            end=min(code.address + code.size, reference.end + 128),
        )


def patch_experiment_settings(buf: bytearray) -> bool:
    image = read_native_image(buf)
    arm64 = image.machine in (0xB7, 0xAA64, 0x0100000C)
    if not image.is_64bit or (not arm64 and image.machine not in (0x3E, 0x8664, 0x01000007)):
        raise ValueError("Experiments settings patching requires an x64 or ARM64 Phoenix executable.")

    code = image.section(image.text, True)
    rodata = image.section(image.constants, False)
    strings = [image.section("__TEXT,__cstring", False), rodata] if image.format == "Mach-O" else [rodata]
    sections = [rodata, code] if image.format == "Mach-O" else [rodata]
    if image.format == "ELF":
        find_range = unwind_function_lookup(image, code)
    else:
        assert image.function_lookup is not None
        find_range = image.function_lookup(code)

    find_references = arm64_references if arm64 else x64_references
    read_table = _read_arm64_jump_table if arm64 else _read_x64_jump_table
    read_visibility = _read_arm64_visibility_dispatch if arm64 else _read_x64_visibility_dispatch
    table, panels = _find_title_table(
        code,
        strings,
        sections,
        find_range,
        find_references,
        read_table,
        4 if arm64 else 1,
    )

    nearby = {
        table.address + count * table.entry_size
        for count in range(max(panels) + 1, MAX_PANELS + 1)
    }

    candidates: list[tuple[MappedSection, int, int, int]] = []
    for reference in find_references(code, nearby):
        dispatch = read_visibility(code, reference.start - code.address)
        if dispatch is None or dispatch.address != reference.target or dispatch.count > MAX_PANELS:
            continue

        indices = [panel - dispatch.first_panel for panel in panels]
        if any(idx < 0 or idx >= dispatch.count for idx in indices):
            continue

        rng = _visibility_range(code, find_range, dispatch.start, dispatch.end, image.format == "PE")
        inline_table = code.address <= dispatch.address < code.address + code.size
        end = min(rng.end, dispatch.address) if inline_table else rng.end
        entries_result = _read_targets(
            sections,
            dispatch.address,
            dispatch.branch_base,
            dispatch.entry_size,
            dispatch.scale,
            rng.start,
            end,
            dispatch.count,
        )
        if entries_result is None or len(entries_result[2]) != dispatch.count:
            continue

        sec, base, targets = entries_result
        experiments_idx, build_overrides_idx, developer_options_idx = indices
        returns_true = dispatch.visible_target(rng)
        restricted = targets[build_overrides_idx]
        if restricted != targets[developer_options_idx] or returns_true(restricted):
            continue

        visible = {
            target
            for idx, target in enumerate(targets)
            if idx != experiments_idx and returns_true(target)
        }
        if len(visible) == 1:
            visible_target = next(iter(visible))
            if targets[experiments_idx] in (restricted, visible_target):
                offset = base + experiments_idx * dispatch.entry_size
                source = base + targets.index(visible_target) * dispatch.entry_size
                candidates.append((sec, dispatch.entry_size, offset, source))

    if len(candidates) != 1:
        raise ValueError("Could not uniquely identify the Phoenix Experiments settings visibility entry.")

    sec, entry_size, offset, source = candidates[0]
    dst_pos = sec.offset + offset
    src_pos = sec.offset + source
    new_bytes = bytes(sec.buf[src_pos : src_pos + entry_size])
    changed = sec.buf[dst_pos : dst_pos + entry_size] != new_bytes
    sec.buf[dst_pos : dst_pos + entry_size] = new_bytes
    return changed
