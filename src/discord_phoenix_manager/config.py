import json
import os
from pathlib import Path
import tempfile


WINDOWS = os.name == "nt"
CHUNK = 1024 * 1024


def xdg(variable, fallback):
    path = Path(os.environ.get(variable, ""))
    return path if path.is_absolute() else Path.home() / fallback


def config_file():
    if WINDOWS:
        return xdg("LOCALAPPDATA", "AppData/Local") / "DiscordPhoenixManager/config.json"
    return xdg("XDG_CONFIG_HOME", ".config") / "discord-phoenix-manager/config.json"


def default_directory():
    if WINDOWS:
        return config_file().parent / "DiscordPhoenix"
    return Path.home() / "DiscordPhoenix"


def read_json(path):
    try:
        return json.loads(path.read_text(encoding="utf-8"))
    except FileNotFoundError:
        return {}


def write_text(path, content, mode=0o644):
    path.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(
        mode="w", dir=path.parent, encoding="utf-8", delete=False
    ) as stream:
        temp = Path(stream.name)
        try:
            stream.write(content)
            stream.close()
            temp.chmod(mode)
            temp.replace(path)
        finally:
            temp.unlink(missing_ok=True)


def local_path(value):
    return Path(os.path.abspath(Path(value).expanduser()))
