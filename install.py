#!/usr/bin/env python3
"""Install dpm for the current user."""

import argparse
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
from urllib.request import urlopen
import venv


SOURCE_URL = "https://raw.githubusercontent.com/luqenov/discord-phoenix-manager/windows/dpm"


def install_linux(source):
    destination = Path.home() / ".local/bin/dpm"
    destination.parent.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(source, destination)
    destination.chmod(0o755)
    if destination.parent not in map(Path, os.get_exec_path()):
        print('Add $HOME/.local/bin to your PATH to run dpm by name.')
    if not shutil.which("brotli"):
        print("Install brotli with your system package manager before installing Discord Phoenix.")
    return destination


def add_windows_path(directory):
    import ctypes
    import winreg

    with winreg.CreateKeyEx(
        winreg.HKEY_CURRENT_USER, "Environment", access=winreg.KEY_READ | winreg.KEY_SET_VALUE
    ) as key:
        try:
            current, value_type = winreg.QueryValueEx(key, "Path")
        except FileNotFoundError:
            current, value_type = "", winreg.REG_EXPAND_SZ
        entries = current.split(";")
        if any(Path(os.path.expandvars(entry.strip('"'))) == directory for entry in entries):
            return
        value = f"{current.rstrip(';')};{directory}" if current else str(directory)
        winreg.SetValueEx(key, "Path", 0, value_type, value)

    # Notify Explorer so new terminals inherit the updated user PATH.
    ctypes.windll.user32.SendMessageTimeoutW(0xFFFF, 0x001A, 0, "Environment", 2, 1000, None)


def install_windows(source):
    local = Path(os.environ.get("LOCALAPPDATA") or Path.home() / "AppData/Local")
    directory = local / "DiscordPhoenixManager" / "bin"
    environment = directory.parent / "venv"
    interpreter = environment / "Scripts/python.exe"
    if not interpreter.is_file():
        venv.create(environment, with_pip=True)
    subprocess.run([str(interpreter), "-m", "pip", "install", "Brotli"], check=True)

    directory.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(source, directory / "dpm.py")
    destination = directory / "dpm.cmd"
    destination.write_text(
        '@echo off\n'
        'setlocal DisableDelayedExpansion\n'
        '"%~dp0..\\venv\\Scripts\\python.exe" "%~dp0dpm.py" %*\n',
        encoding="ascii",
    )
    add_windows_path(directory)
    print("Open a new terminal to run dpm by name.")
    return destination


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--download", action="store_true", help="download dpm from GitHub")
    args = parser.parse_args()
    if sys.version_info < (3, 12):
        print("Python 3.12 or later is required.", file=sys.stderr)
        return 1
    if sys.platform == "win32":
        install = install_windows
    elif sys.platform == "linux":
        install = install_linux
    else:
        print("This installer supports Linux and Windows.", file=sys.stderr)
        return 1
    try:
        if args.download:
            with tempfile.TemporaryDirectory() as directory:
                source = Path(directory) / "dpm"
                with urlopen(SOURCE_URL, timeout=30) as response, source.open("wb") as output:
                    shutil.copyfileobj(response, output)
                destination = install(source)
        else:
            destination = install(Path(__file__).resolve().with_name("dpm"))
    except (OSError, subprocess.CalledProcessError) as error:
        print(f"Could not install dpm: {error}", file=sys.stderr)
        return 1
    print(f"Installed dpm at {destination}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
