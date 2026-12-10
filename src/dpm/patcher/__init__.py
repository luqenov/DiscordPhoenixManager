from dataclasses import dataclass
import hashlib
import json
import os
from pathlib import Path
import stat
import tempfile

from ..config import WINDOWS, read_json, write_text
from ..console import activity, paint
from ..installed import STATE
from ..installer import installation_lock
from .experiments import patch_experiment_settings
from .host import patch_phoenix_host

_HOST_BINARIES = (
    "files/bin/DiscordDevelopment",
    "files/bin/discord-phoenix",
    "files/DiscordDevelopment.exe",
    "files/Discord.exe",
    "files/Discord Development.app/Contents/MacOS/Discord Development",
    "files/Discord Phoenix.app/Contents/MacOS/Discord",
)


def host_binary(root: Path) -> Path | None:
    for relative in _HOST_BINARIES:
        path = root / relative
        if path.is_file():
            return path
    return None


@dataclass(frozen=True)
class PatchResult:
    executable: Path
    host_patched: bool
    experiments_enabled: bool
    experiments_warning: str | None = None
    already_patched: bool = False


def _sha256(data: bytes | bytearray) -> str:
    return hashlib.sha256(data).hexdigest()


def _atomic_write_binary(target: Path, data: bytearray, mode: int) -> None:
    with tempfile.NamedTemporaryFile(
        mode="wb", prefix=f".{target.name}-", dir=target.parent, delete=False
    ) as stream:
        temp = Path(stream.name)
        try:
            stream.write(data)
            stream.flush()
            stream.close()
            if not WINDOWS:
                temp.chmod(mode)
            temp.replace(target)
        except PermissionError as error:
            if WINDOWS:
                raise ValueError(
                    "Could not replace the executable. Close Discord Phoenix before patching."
                ) from error
            raise
        finally:
            temp.unlink(missing_ok=True)


def patch_installation(root: Path, *, experiments: bool = True) -> PatchResult:
    if not root.is_dir():
        raise ValueError("Discord Phoenix is not installed in this directory")
    with installation_lock(root):
        app = host_binary(root)
        if not app:
            raise ValueError("No Phoenix binary was found in this directory")

        state_path = root / STATE
        state = read_json(state_path)
        if not isinstance(state, dict):
            state = {}

        mode = stat.S_IMODE(app.stat().st_mode)
        with activity(f"Reading {app.name}"):
            data = bytearray(app.read_bytes())

        current_sha = _sha256(data)
        already_host_patched = (
            state.get("patched") is True and state.get("patched_sha256") == current_sha
        )
        already_experiments = already_host_patched and state.get("experiments") is True

        if already_host_patched and (not experiments or already_experiments):
            print(paint(f"{app.name} is already patched.", "92"))
            return PatchResult(
                executable=app,
                host_patched=False,
                experiments_enabled=bool(state.get("experiments")),
                already_patched=True,
            )

        host_patched = False
        if not already_host_patched:
            with activity(f"Patching {app.name}"):
                patch_phoenix_host(data)
            host_patched = True

        experiments_enabled = bool(state.get("experiments")) if already_host_patched else False
        experiments_warning: str | None = None
        if experiments and not already_experiments:
            with activity("Patching Experiments settings"):
                try:
                    patch_experiment_settings(data)
                    experiments_enabled = True
                except ValueError as error:
                    experiments_warning = f"Could not enable Experiments in {app.name}. {error}"
                    print(paint(f"Warning: {experiments_warning}", "93"))

        with activity(f"Saving patched {app.name}"):
            _atomic_write_binary(app, data, mode)

        new_state = dict(state)
        new_state["patched"] = True
        new_state["experiments"] = experiments_enabled
        new_state["patched_sha256"] = _sha256(data)
        write_text(state_path, json.dumps(new_state) + "\n")

    if host_patched and experiments_enabled:
        print(paint(f"Patched {app.name} (access gate removed, Experiments enabled).", "92"))
    elif host_patched:
        print(paint(f"Patched {app.name} (access gate removed).", "92"))
    elif experiments_enabled:
        print(paint(f"Enabled Experiments in {app.name}.", "92"))

    return PatchResult(
        executable=app,
        host_patched=host_patched,
        experiments_enabled=experiments_enabled,
        experiments_warning=experiments_warning,
    )


__all__ = ["PatchResult", "patch_experiment_settings", "patch_installation", "patch_phoenix_host"]
