from collections.abc import Callable, Iterator
from dataclasses import dataclass
import struct


@dataclass(frozen=True)
class MappedSection:
    address: int
    buf: bytearray
    offset: int
    size: int

    @property
    def end_offset(self) -> int:
        return self.offset + self.size

    @property
    def view(self) -> memoryview:
        return memoryview(self.buf)[self.offset : self.offset + self.size]


@dataclass(frozen=True)
class CodeRange:
    start: int
    end: int


@dataclass(frozen=True)
class CodeReference:
    start: int
    end: int
    target: int


@dataclass(frozen=True)
class RelocationSection:
    packed: bool
    view: memoryview


@dataclass(frozen=True)
class NativeImage:
    format: str
    machine: int
    is_64bit: bool
    text: str
    constants: str
    section: Callable[[str, bool], MappedSection]
    data_segments: list[MappedSection]
    relocations: list[RelocationSection]
    decode_pointer: Callable[[int], int] | None = None
    function_lookup: Callable[[MappedSection], Callable[[CodeRange, int], CodeRange]] | None = None


def sign_extend(value: int, bits: int) -> int:
    sign_bit = 1 << (bits - 1)
    return (value & (sign_bit - 1)) - (value & sign_bit)


def byte_sequence_offsets(section: MappedSection, needle: bytes) -> Iterator[int]:
    if not needle:
        return
    buf = section.buf
    base = section.offset
    end = section.end_offset
    pos = buf.find(needle, base, end)
    while pos != -1:
        yield pos - base
        pos = buf.find(needle, pos + 1, end)


def _read_elf(buf: bytearray) -> NativeImage:
    length = len(buf)
    is_64bit = length > 4 and buf[4] == 2
    header_size = 64 if is_64bit else 52
    if (
        length < header_size
        or buf[0:4] != b"\x7fELF"
        or (buf[4] != 1 and not is_64bit)
        or buf[5] != 1
        or buf[6] != 1
        or struct.unpack_from("<H", buf, 16)[0] != 3
    ):
        raise ValueError("Expected a little-endian ELF shared library.")

    word_fmt = "<Q" if is_64bit else "<I"

    def file_word(offset: int) -> int:
        return struct.unpack_from(word_fmt, buf, offset)[0]

    def headers(table: int, stride: int, count: int, minimum_size: int) -> Iterator[int]:
        if table < header_size or stride < minimum_size or table + stride * count > length:
            raise ValueError("Invalid ELF header table.")
        for index in range(count):
            yield table + index * stride

    loads: list[tuple[int, int, int, bool]] = []
    program_table = file_word(32 if is_64bit else 28)
    program_stride = struct.unpack_from("<H", buf, 54 if is_64bit else 42)[0]
    program_count = struct.unpack_from("<H", buf, 56 if is_64bit else 44)[0]
    for header in headers(program_table, program_stride, program_count, 56 if is_64bit else 32):
        if struct.unpack_from("<I", buf, header)[0] != 1:
            continue
        flags = struct.unpack_from("<I", buf, header + (4 if is_64bit else 24))[0]
        offset = file_word(header + (8 if is_64bit else 4))
        address = file_word(header + (16 if is_64bit else 8))
        size = file_word(header + (32 if is_64bit else 16))
        memory_size = file_word(header + (40 if is_64bit else 20))
        if size > memory_size or offset + size > length:
            raise ValueError("Invalid ELF load segment.")
        if size:
            loads.append((offset, address, size, (flags & 1) != 0))

    section_table = file_word(40 if is_64bit else 32)
    section_stride = struct.unpack_from("<H", buf, 58 if is_64bit else 46)[0]
    section_count = struct.unpack_from("<H", buf, 60 if is_64bit else 48)[0]
    names_index = struct.unpack_from("<H", buf, 62 if is_64bit else 50)[0]
    if not section_table or not names_index or names_index >= section_count:
        raise ValueError("Phoenix host patching requires named ELF sections.")

    def read_section_header(header: int) -> tuple[int, int, int, int, int]:
        sec_type, flags = struct.unpack_from("<II", buf, header + 4)
        address = file_word(header + (16 if is_64bit else 12))
        offset = file_word(header + (24 if is_64bit else 16))
        size = file_word(header + (32 if is_64bit else 20))
        return sec_type, flags, address, offset, size

    section_headers = list(headers(section_table, section_stride, section_count, 64 if is_64bit else 40))
    names_type, _, _, names_offset, names_size = read_section_header(section_headers[names_index])
    if names_type != 3 or names_offset + names_size > length:
        raise ValueError("Invalid ELF section names.")
    names_end = names_offset + names_size

    sections: list[tuple[str, int, int, int, int, int]] = []
    for header in section_headers:
        name_start = struct.unpack_from("<I", buf, header)[0]
        abs_start = names_offset + name_start
        abs_end = buf.find(b"\x00", abs_start, names_end)
        if abs_end < 0:
            raise ValueError("Invalid ELF section name.")
        name = buf[abs_start:abs_end].decode("utf-8", errors="replace")
        sec_type, flags, address, offset, size = read_section_header(header)
        sections.append((name, sec_type, flags, address, offset, size))

    def mapped_section(
        name: str, address: int, offset: int, size: int, executable: bool = False
    ) -> MappedSection:
        mapped = any(
            (not executable or load_exec)
            and (offset - load_off) >= 0
            and (offset - load_off) <= load_size - size
            and (offset - load_off) == address - load_addr
            for load_off, load_addr, load_size, load_exec in loads
        )
        if not mapped or not size:
            raise ValueError(f"ELF section {name} is outside its load mapping.")
        return MappedSection(address=address, buf=buf, offset=offset, size=size)

    def get_section(name: str, executable: bool = False) -> MappedSection:
        for sec_name, sec_type, flags, address, offset, size in sections:
            if sec_name != name:
                continue
            if (flags & 2) == 0 or sec_type == 8:
                raise ValueError(f"Missing mapped ELF section {name}.")
            if executable and (sec_type != 1 or (flags & 4) == 0):
                raise ValueError(f"ELF section {name} is not executable code.")
            return mapped_section(sec_name, address, offset, size, executable)
        raise ValueError(f"Missing mapped ELF section {name}.")

    data_segments = [
        MappedSection(address=load_addr, buf=buf, offset=load_off, size=load_size)
        for load_off, load_addr, load_size, load_exec in loads
        if not load_exec
    ]
    relocations = [
        RelocationSection(
            packed=(sec_type == 0x60000002),
            view=mapped_section(sec_name, address, offset, size).view,
        )
        for sec_name, sec_type, flags, address, offset, size in sections
        if sec_type in (4, 0x60000002) and (flags & 2) != 0 and size
    ]
    machine = struct.unpack_from("<H", buf, 18)[0]

    image = NativeImage(
        format="ELF",
        machine=machine,
        is_64bit=is_64bit,
        text=".text",
        constants=".rodata",
        section=get_section,
        data_segments=data_segments,
        relocations=relocations,
    )
    return image


def unwind_function_lookup(
    image: NativeImage, code: MappedSection
) -> Callable[[CodeRange, int], CodeRange]:
    table = image.section(".eh_frame_hdr", False)
    entries = table.view
    code_end = code.address + code.size
    entry_size = 8

    if len(entries) < 12 or struct.unpack_from(">I", entries, 0)[0] != 0x011B033B:
        raise ValueError("Unsupported Phoenix host .eh_frame_hdr encoding.")
    count = struct.unpack_from("<I", entries, 8)[0]
    if count > (len(entries) - 12) // entry_size:
        raise ValueError("Truncated Phoenix host .eh_frame_hdr.")

    frame = image.section(".eh_frame", False)
    frame_data = frame.view

    def start_at(index: int) -> int:
        return table.address + struct.unpack_from("<i", entries, 12 + index * entry_size)[0]

    def end_at(index: int, start: int) -> int:
        address = table.address + struct.unpack_from("<i", entries, 16 + index * entry_size)[0]
        offset = address - frame.address
        if offset < 0 or offset > len(frame_data) - 16:
            raise ValueError("Phoenix host function has no .eh_frame record.")
        size = struct.unpack_from("<I", frame_data, offset)[0]
        initial_location = address + 8 + struct.unpack_from("<i", frame_data, offset + 8)[0]
        length = struct.unpack_from("<i", frame_data, offset + 12)[0]
        if size < 12 or size > len(frame_data) - offset - 4 or initial_location != start or length <= 0:
            raise ValueError("Unsupported Phoenix host .eh_frame function record.")
        return start + length

    def lookup(reference: CodeRange, patch_size: int = 0) -> CodeRange:
        low = 0
        high = count
        while low < high:
            middle = (low + high) // 2
            if start_at(middle) <= reference.start:
                low = middle + 1
            else:
                high = middle

        index = low - 1
        if index < 0:
            raise ValueError("Phoenix host experiment reference has no function boundary.")
        start = start_at(index)
        end = end_at(index, start)
        if start < code.address or end > code_end or reference.end > end or start + patch_size > end:
            raise ValueError("Phoenix host experiment reference is outside a patchable function.")
        return CodeRange(start=start, end=end)

    return lookup


def _packed_relative_relocations(
    data: memoryview, relative_type: int, budget: list[int]
) -> Iterator[tuple[int, int]]:
    if len(data) < 4 or bytes(data[0:4]) != b"APS2":
        raise ValueError("Invalid Android packed ELF relocations.")

    cursor = 4
    total_len = len(data)

    def read_signed_leb128() -> int:
        nonlocal cursor
        value = 0
        shift = 0
        while shift <= 49 and cursor < total_len:
            byte = data[cursor]
            cursor += 1
            payload = byte & 0x7F
            if (byte & 0x80) == 0:
                signed = payload - 0x80 if payload >= 0x40 else payload
                return value + (signed << shift)
            value += payload << shift
            shift += 7
        raise ValueError("Invalid signed LEB128 in Android packed ELF relocations.")

    remaining = read_signed_leb128()
    address = read_signed_leb128()
    addend = 0
    if remaining < 0 or address < 0:
        raise ValueError("Invalid Android packed ELF relocation header.")
    if remaining > budget[0]:
        raise ValueError("Android packed ELF relocations exceed the expansion limit.")
    budget[0] -= remaining

    while remaining > 0:
        count = read_signed_leb128()
        flags = read_signed_leb128()
        has_addend = (flags & 8) != 0
        grouped_addend = (flags & 4) != 0
        if count <= 0 or count > remaining or flags < 0 or flags > 15 or (grouped_addend and not has_addend):
            raise ValueError("Invalid Android packed ELF relocation group.")
        remaining -= count

        offset_delta = read_signed_leb128() if (flags & 2) else None
        info = read_signed_leb128() if (flags & 1) else None
        if grouped_addend:
            addend += read_signed_leb128()
        elif not has_addend:
            addend = 0

        for _ in range(count):
            address += offset_delta if offset_delta is not None else read_signed_leb128()
            relocation_info = info if info is not None else read_signed_leb128()
            if has_addend and not grouped_addend:
                addend += read_signed_leb128()
            if address < 0:
                raise ValueError("Invalid Android packed ELF relocation value.")
            if relocation_info == relative_type:
                yield address, addend


def _plain_relative_relocations(data: memoryview, relative_type: int) -> Iterator[tuple[int, int]]:
    if len(data) % 24 != 0:
        raise ValueError("Invalid ELF64 RELA section size.")
    for address, info, addend in struct.iter_unpack("<QQq", data):
        if info == relative_type:
            yield address, addend


def relative_relocations(
    sections: list[RelocationSection], relative_type: int, expansion_limit: int
) -> Iterator[tuple[int, int]]:
    budget = [expansion_limit]
    for sec in sections:
        if sec.packed:
            yield from _packed_relative_relocations(sec.view, relative_type, budget)
        else:
            yield from _plain_relative_relocations(sec.view, relative_type)


def _arm64_unwind_opcode_size(opcode: int) -> int:
    if opcode == 0xE0:
        return 4
    if opcode == 0xE7:
        return 3
    if (0xC0 <= opcode <= 0xDF) or opcode == 0xE2:
        return 2
    if opcode <= 0xEC or opcode == 0xFC:
        return 1
    raise ValueError("Unsupported ARM64 unwind opcode.")


def _read_pe(buf: bytearray) -> NativeImage:
    length = len(buf)
    if length < 64 or struct.unpack_from("<H", buf, 0)[0] != 0x5A4D:
        raise ValueError("Expected a PE image.")
    header = struct.unpack_from("<I", buf, 0x3C)[0]
    optional = header + 24
    if (
        optional + 112 + 16 * 8 > length
        or struct.unpack_from("<I", buf, header)[0] != 0x4550
        or struct.unpack_from("<H", buf, optional)[0] != 0x20B
    ):
        raise ValueError("Expected a 64-bit PE image.")

    image_base = struct.unpack_from("<Q", buf, optional + 24)[0]
    section_count = struct.unpack_from("<H", buf, header + 6)[0]
    section_table = optional + struct.unpack_from("<H", buf, header + 20)[0]
    if section_table + section_count * 40 > length:
        raise ValueError("Invalid PE section table.")

    sections: list[tuple[str, int, int, bool, MappedSection]] = []
    for index in range(section_count):
        entry = section_table + index * 40
        raw_name = buf[entry : entry + 8]
        zero = raw_name.find(0)
        name = (raw_name if zero < 0 else raw_name[:zero]).decode("utf-8", errors="replace")
        virtual_size, rva, raw_size, offset = struct.unpack_from("<IIII", buf, entry + 8)
        size = min(virtual_size, raw_size)
        if offset + size > length:
            raise ValueError("PE section is outside the file.")
        executable = (struct.unpack_from("<I", buf, entry + 36)[0] & 0x20000000) != 0
        mapped_sec = MappedSection(address=image_base + rva, buf=buf, offset=offset, size=size)
        sections.append((name, rva, size, executable, mapped_sec))

    def get_section(name: str, executable: bool = False) -> MappedSection:
        for sec_name, _, size, sec_exec, mapped_sec in sections:
            if sec_name == name:
                if not size or (executable and not sec_exec):
                    raise ValueError(f"Missing PE section {name}.")
                return mapped_sec
        raise ValueError(f"Missing PE section {name}.")

    def mapped(rva: int, size: int) -> memoryview:
        for _, sec_rva, sec_size, _, mapped_sec in sections:
            if rva >= sec_rva and rva + size <= sec_rva + sec_size:
                delta = rva - sec_rva
                return memoryview(buf)[mapped_sec.offset + delta : mapped_sec.offset + delta + size]
        raise ValueError("PE data is outside its section.")

    machine = struct.unpack_from("<H", buf, header + 4)[0]
    exception_rva, exception_size = struct.unpack_from("<II", buf, optional + 112 + 3 * 8)

    def function_lookup(code: MappedSection) -> Callable[[CodeRange, int], CodeRange]:
        entry_size = 8 if machine == 0xAA64 else 12
        table = mapped(exception_rva, exception_size)
        count = exception_size // entry_size
        code_end = code.address + code.size

        def begin_at(index: int) -> int:
            return struct.unpack_from("<I", table, index * entry_size)[0]

        def arm64_function_length(unwind: int) -> int:
            flag = unwind & 3
            if flag == 1:
                return ((unwind >> 2) & 0x7FF) * 4
            if flag != 0:
                raise ValueError("Cannot patch an ARM64 function fragment or jump island.")

            unwind_header = struct.unpack_from("<I", mapped(unwind, 4), 0)[0]
            if ((unwind_header >> 18) & 3) != 0:
                raise ValueError("Unsupported ARM64 unwind version.")
            epilogs = (unwind_header >> 22) & 31
            code_words = unwind_header >> 27
            codes_rva = unwind + 4
            if epilogs == 0 and code_words == 0:
                extended = struct.unpack_from("<I", mapped(codes_rva, 4), 0)[0]
                epilogs = extended & 0xFFFF
                code_words = (extended >> 16) & 0xFF
                codes_rva += 4
            if (unwind_header & (1 << 21)) == 0:
                codes_rva += epilogs * 4

            codes = mapped(codes_rva, code_words * 4)
            offset = 0
            while offset < len(codes):
                opcode = codes[offset]
                if opcode == 0xE4:
                    return (unwind_header & 0x3FFFF) * 4
                if opcode == 0xE5:
                    raise ValueError("Cannot patch an ARM64 function fragment.")
                offset += _arm64_unwind_opcode_size(opcode)
            raise ValueError("Unterminated ARM64 unwind prologue.")

        def primary_x64(begin: int, end: int, unwind: int) -> tuple[int, int]:
            visited: set[int] = set()
            while unwind not in visited:
                visited.add(unwind)
                info = mapped(unwind, 4)
                if (info[0] >> 3) != 4:
                    return begin, end
                chained = mapped(unwind + 4 + ((info[2] + 1) & ~1) * 2, 12)
                begin, end, unwind = struct.unpack_from("<III", chained, 0)
            raise ValueError("Cyclic x64 unwind chain.")

        def lookup(reference: CodeRange, patch_size: int = 0) -> CodeRange:
            rva = reference.start - image_base
            low = 0
            high = count
            while low < high:
                middle = (low + high) // 2
                if begin_at(middle) <= rva:
                    low = middle + 1
                else:
                    high = middle

            index = low - 1
            if index < 0:
                raise ValueError("Phoenix host experiment reference has no function boundary.")
            begin = begin_at(index)
            unwind_or_end = struct.unpack_from("<I", table, index * entry_size + 4)[0]
            end = begin + arm64_function_length(unwind_or_end) if machine == 0xAA64 else unwind_or_end
            if reference.end - image_base > end:
                raise ValueError("Phoenix host experiment reference has no function boundary.")
            if machine == 0x8664:
                unwind_rva = struct.unpack_from("<I", table, index * entry_size + 8)[0]
                begin, end = primary_x64(begin, end, unwind_rva)
            start = image_base + begin
            if start < code.address or image_base + end > code_end or begin + patch_size > end:
                raise ValueError("Phoenix host experiment reference is outside a patchable function.")
            return CodeRange(start=start, end=image_base + end)

        return lookup

    data_segments = [
        mapped_sec for _, _, size, sec_exec, mapped_sec in sections if not sec_exec and size
    ]
    return NativeImage(
        format="PE",
        machine=machine,
        is_64bit=True,
        text=".text",
        constants=".rdata",
        section=get_section,
        data_segments=data_segments,
        relocations=[],
        function_lookup=function_lookup,
    )


_MACHO_ZEROFILL_TYPES = frozenset((0x1, 0xC, 0x12))


def _read_macho(buf: bytearray) -> NativeImage:
    length = len(buf)
    if length < 32 or struct.unpack_from("<I", buf, 0)[0] != 0xFEEDFACF:
        raise ValueError("Expected a 64-bit Mach-O executable.")

    def read_name(offset: int) -> str:
        field = buf[offset : offset + 16]
        zero = field.find(0)
        return (field if zero < 0 else field[:zero]).decode("utf-8", errors="replace")

    segments: list[tuple[bool, MappedSection]] = []
    sections: dict[str, tuple[bool, MappedSection]] = {}
    function_starts: memoryview | None = None
    pointer_format: int | None = None
    text_base = 0

    command = 32
    ncmds = struct.unpack_from("<I", buf, 16)[0]
    for _ in range(ncmds):
        cmd_type, cmd_size = struct.unpack_from("<II", buf, command)
        if cmd_size < 8 or command + cmd_size > length:
            raise ValueError("Invalid Mach-O load command.")
        if cmd_type == 0x19:
            segment = read_name(command + 8)
            address = struct.unpack_from("<Q", buf, command + 24)[0]
            offset = struct.unpack_from("<Q", buf, command + 40)[0]
            file_size = struct.unpack_from("<Q", buf, command + 48)[0]
            executable = (struct.unpack_from("<I", buf, command + 60)[0] & 4) != 0
            if offset + file_size > length:
                raise ValueError("Mach-O segment is outside the file.")
            if segment == "__TEXT":
                text_base = address
            if file_size and segment != "__LINKEDIT":
                segments.append(
                    (executable, MappedSection(address=address, buf=buf, offset=offset, size=file_size))
                )
            nsects = struct.unpack_from("<I", buf, command + 64)[0]
            for sec_idx in range(nsects):
                sec_hdr = command + 72 + sec_idx * 80
                flags = struct.unpack_from("<I", buf, sec_hdr + 64)[0]
                if (flags & 0xFF) in _MACHO_ZEROFILL_TYPES:
                    continue
                sec_offset = struct.unpack_from("<I", buf, sec_hdr + 48)[0]
                sec_size = struct.unpack_from("<Q", buf, sec_hdr + 40)[0]
                if sec_offset + sec_size > length:
                    raise ValueError("Mach-O section is outside the file.")
                sec_key = f"{read_name(sec_hdr + 16)},{read_name(sec_hdr)}"
                sec_addr = struct.unpack_from("<Q", buf, sec_hdr + 32)[0]
                sec_exec = (flags & 0x80000400) != 0
                sections[sec_key] = (
                    sec_exec,
                    MappedSection(address=sec_addr, buf=buf, offset=sec_offset, size=sec_size),
                )
        elif cmd_type == 0x26:
            fs_off, fs_size = struct.unpack_from("<II", buf, command + 8)
            function_starts = memoryview(buf)[fs_off : fs_off + fs_size]
        elif cmd_type == 0x80000034:
            fixups = struct.unpack_from("<I", buf, command + 8)[0]
            starts = fixups + struct.unpack_from("<I", buf, fixups + 4)[0]
            seg_count = struct.unpack_from("<I", buf, starts)[0]
            for seg_idx in range(seg_count):
                seg_off = struct.unpack_from("<I", buf, starts + 4 + seg_idx * 4)[0]
                if seg_off:
                    pointer_format = struct.unpack_from("<H", buf, starts + seg_off + 6)[0]
        command += cmd_size

    if pointer_format is not None and pointer_format not in (2, 6):
        raise ValueError(f"Unsupported Mach-O chained pointer format {pointer_format}.")

    def get_section(name: str, executable: bool = False) -> MappedSection:
        entry = sections.get(name)
        if not entry or not entry[1].size or (executable and not entry[0]):
            raise ValueError(f"Missing Mach-O section {name}.")
        return entry[1]

    def decode_pointer(value: int) -> int:
        if pointer_format is None:
            return value
        if value >> 63:
            return -1
        target = (value & 0xFFFFFFFFF) + (((value >> 36) & 0xFF) << 56)
        return text_base + target if pointer_format == 6 else target

    def function_lookup(code: MappedSection) -> Callable[[CodeRange, int], CodeRange]:
        if function_starts is None:
            raise ValueError("Phoenix host patching requires Mach-O function starts.")
        starts: list[int] = []
        address = text_base
        offset = 0
        fs_len = len(function_starts)
        while offset < fs_len and function_starts[offset]:
            delta = 0
            shift = 0
            while True:
                byte = function_starts[offset]
                offset += 1
                delta += (byte & 0x7F) << shift
                shift += 7
                if not (byte & 0x80):
                    break
            address += delta
            starts.append(address)
        code_end = code.address + code.size

        def lookup(reference: CodeRange, patch_size: int = 0) -> CodeRange:
            low = 0
            high = len(starts)
            while low < high:
                middle = (low + high) // 2
                if starts[middle] <= reference.start:
                    low = middle + 1
                else:
                    high = middle

            index = low - 1
            if index < 0:
                raise ValueError("Phoenix host experiment reference has no function boundary.")
            start = starts[index]
            end = min(starts[index + 1] if index + 1 < len(starts) else code_end, code_end)
            if start < code.address or reference.end > end or start + patch_size > end:
                raise ValueError("Phoenix host experiment reference is outside a patchable function.")
            return CodeRange(start=start, end=end)

        return lookup

    data_segments = [sec for sec_exec, sec in segments if not sec_exec]
    machine = struct.unpack_from("<I", buf, 4)[0]
    return NativeImage(
        format="Mach-O",
        machine=machine,
        is_64bit=True,
        text="__TEXT,__text",
        constants="__TEXT,__const",
        section=get_section,
        data_segments=data_segments,
        relocations=[],
        decode_pointer=decode_pointer,
        function_lookup=function_lookup,
    )


def read_native_image(buf: bytearray) -> NativeImage:
    if len(buf) >= 2 and buf[0] == 0x4D and buf[1] == 0x5A:
        return _read_pe(buf)
    if len(buf) >= 4 and struct.unpack_from("<I", buf, 0)[0] == 0xFEEDFACF:
        return _read_macho(buf)
    return _read_elf(buf)


def arm64_pc_relative_address(instruction: int, pc: int) -> int:
    immediate = ((instruction >> 5) & 0x7FFFF) * 4 + ((instruction >> 29) & 3)
    displacement = sign_extend(immediate, 21)
    if instruction >> 31:
        return pc - (pc % 4096) + displacement * 4096
    return pc + displacement


def arm64_references(code: MappedSection, slots: set[int]) -> Iterator[CodeReference]:
    if not slots or code.size < 8:
        return
    word_count = code.size // 4
    instructions = struct.unpack_from(f"<{word_count}I", code.buf, code.offset)
    address = code.address
    limit = word_count - 1
    for idx in range(limit):
        instruction = instructions[idx]
        if (instruction & 0x9F000000) != 0x90000000:
            continue
        pc = address + idx * 4
        page = arm64_pc_relative_address(instruction, pc)
        register = instruction & 31
        end_idx = min(idx + 5, word_count)
        for next_idx in range(idx + 1, end_idx):
            partner = instructions[next_idx]
            if ((partner >> 5) & 31) != register:
                continue
            displacement = (partner >> 10) & 0xFFF
            opcode = partner & 0xFFC00000
            if opcode == 0x91000000:
                target = page + displacement
            elif opcode == 0xF9400000:
                target = page + displacement * 8
            else:
                continue
            if target in slots:
                yield CodeReference(start=pc, end=address + (next_idx + 1) * 4, target=target)
                break


def x64_references(code: MappedSection, slots: set[int]) -> Iterator[CodeReference]:
    if not slots or code.size < 7:
        return
    buf = code.buf
    base = code.offset
    end = code.end_offset - 5
    address = code.address
    for opcode in (b"\x8b", b"\x8d"):
        pos = buf.find(opcode, base + 1, end)
        while pos != -1:
            prefix = buf[pos - 1]
            if prefix in (0x48, 0x4C) and (buf[pos + 1] & 0xC7) == 5:
                pc = address + (pos - base) - 1
                disp = struct.unpack_from("<i", buf, pos + 2)[0]
                target = pc + 7 + disp
                if target in slots:
                    yield CodeReference(start=pc, end=pc + 7, target=target)
            pos = buf.find(opcode, pos + 1, end)
