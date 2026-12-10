from functools import lru_cache
import json
import mmap
import os

from .config import CHUNK, WINDOWS, read_json, xdg
from .releases import version_text


STATE = ".phoenix-release.json"


def executable(root):
    if WINDOWS:
        candidates = ("files/DiscordDevelopment.exe", "files/Discord.exe")
    else:
        candidates = ("files/DiscordDevelopment", "files/bin/DiscordDevelopment",
                      "files/bin/discord-phoenix")
    for relative in candidates:
        path = root / relative
        if path.is_file() and (WINDOWS or os.access(path, os.X_OK)):
            return path
    return None


@lru_cache(maxsize=8)
def matches_binary(path, version, fingerprint):
    with path.open("rb") as binary:
        if fingerprint.st_size == 0:
            return False
        with mmap.mmap(binary.fileno(), 0, access=mmap.ACCESS_READ) as contents:
            return contents.find(version.encode("ascii") + b"\0") != -1


def logged_version(root):
    log = xdg("XDG_STATE_HOME", ".local/state") / "discord-phoenix/logs/discord-desktop.log"
    binaries = (root / "files/bin/discord-phoenix", root / "files/bin/DiscordDevelopment")
    try:
        with log.open("rb") as stream:
            stream.seek(max(0, os.fstat(stream.fileno()).st_size - CHUNK))
            lines = stream.read(CHUNK).splitlines()
        binary = next((path for path in binaries if path.is_file()), None)
        if binary is None:
            return None
        for line in reversed(lines):
            if b"libdiscord::identity" not in line:
                continue
            try:
                event = json.loads(line)
            except ValueError:
                continue
            if not isinstance(event, dict) or event.get("target") != "libdiscord::identity":
                continue
            fields = event.get("fields")
            if isinstance(fields, dict) and fields.get("client") == "desktop":
                candidate = version_text(fields.get("host_version"))
                if candidate:
                    return candidate if matches_binary(binary, candidate, binary.stat()) else None
    except (OSError, ValueError):
        pass
    return None


def installed_version(root):
    if not executable(root):
        return None
    for path in (root / STATE, root / "delta_manifest.json", root / "files/build_info.json"):
        try:
            metadata = read_json(path)
        except (OSError, ValueError):
            continue
        if isinstance(metadata, dict):
            version = version_text(metadata.get("host_version") or metadata.get("version"))
            if version:
                return version
    return None if WINDOWS else logged_version(root)


def patch_status(root):
    if not executable(root):
        return None
    try:
        metadata = read_json(root / STATE)
    except (OSError, ValueError):
        return None
    if not isinstance(metadata, dict) or metadata.get("patched") is not True:
        return None
    return "patched, experiments" if metadata.get("experiments") is True else "patched"


def print_status(root):
    print(f"Directory   {root}")
    version = installed_version(root)
    label = version or ("version unknown" if executable(root) else "not installed")
    patched = patch_status(root)
    if patched:
        label = f"{label} ({patched})"
    print(f"Installed   {label}")


def compare(local, remote):
    if not local:
        return "installed version unavailable for comparison"
    local_parts = tuple(map(int, local.split(".")))
    remote_parts = tuple(map(int, remote.split(".")))
    width = max(len(local_parts), len(remote_parts))
    local_parts += (0,) * (width - len(local_parts))
    remote_parts += (0,) * (width - len(remote_parts))
    if local_parts < remote_parts:
        return "update available"
    if local_parts > remote_parts:
        return "installed version is newer than the published version"
    return "up to date"
