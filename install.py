#!/usr/bin/env python3
"""Install dpm for the current user."""

import argparse
import os
from pathlib import Path
import shlex
import subprocess
import sys
import venv


SOURCE_URL = "https://github.com/luqenov/discord-phoenix-manager/archive/refs/heads/main.zip"


def install_package(environment, executable, source):
    interpreter = environment / executable
    if not interpreter.is_file():
        venv.create(environment, with_pip=True)
    subprocess.run(
        [str(interpreter), "-m", "pip", "install", "--force-reinstall", str(source)],
        check=True,
    )


def install_linux(source):
    environment = Path.home() / ".local/share/discord-phoenix-manager/venv"
    install_package(environment, "bin/python", source)
    destination = Path.home() / ".local/bin/dpm"
    destination.parent.mkdir(parents=True, exist_ok=True)
    executable = shlex.quote(str(environment / "bin/dpm"))
    destination.write_text(f'#!/bin/sh\nexec {executable} "$@"\n', encoding="utf-8")
    destination.chmod(0o755)
    if destination.parent not in map(Path, os.get_exec_path()):
        print('Add $HOME/.local/bin to your PATH to run dpm by name.')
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
    install_package(environment, "Scripts/python.exe", source)

    directory.mkdir(parents=True, exist_ok=True)
    destination = directory / "dpm.cmd"
    destination.write_text(
        '@echo off\n'
        'setlocal DisableDelayedExpansion\n'
        '"%~dp0..\\venv\\Scripts\\dpm.exe" %*\n',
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
        source = SOURCE_URL if args.download else Path(__file__).resolve().parent
        destination = install(source)
    except (OSError, subprocess.CalledProcessError) as error:
        print(f"Could not install dpm: {error}", file=sys.stderr)
        return 1
    print(f"Installed dpm at {destination}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
