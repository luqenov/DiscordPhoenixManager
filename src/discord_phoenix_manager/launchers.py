import os
import platform
import re
import shutil
import subprocess

from .config import WINDOWS, write_text, xdg
from .installed import executable


DESKTOP_ID = "com.discord.libdiscord"
ICON = f"files/share/icons/hicolor/512x512/apps/{DESKTOP_ID}.png"


def desktop_string(value):
    if any(ord(char) < 32 or ord(char) == 127 for char in value):
        raise ValueError("The path contains characters unsupported by .desktop files")
    return value.replace("\\", "\\\\")


def desktop_entry(root):
    app = executable(root)
    if not app:
        raise ValueError("No Phoenix executable was found in this directory")
    # NOTE: Exec quoting is interpreted after desktop-entry string unescaping.
    command = re.sub(r'(["`$\\])', r'\\\1', str(app)).replace("%", "%%")
    icon = root / ICON
    icon_value = desktop_string(str(icon)) if icon.is_file() else DESKTOP_ID
    return (
        "[Desktop Entry]\n"
        "Type=Application\n"
        "Name=Discord Phoenix\n"
        f'Exec="{desktop_string(command)}" %u\n'
        f"Icon={icon_value}\n"
        f"StartupWMClass={DESKTOP_ID}\n"
        "Categories=Network;InstantMessaging;\n"
        "StartupNotify=true\n"
        "Terminal=false\n"
    )


def create_desktop(root):
    if platform.system() != "Linux":
        raise ValueError("The .desktop launcher requires Linux")
    destination = xdg("XDG_DATA_HOME", ".local/share") / f"applications/{DESKTOP_ID}.desktop"
    write_text(destination, desktop_entry(root))
    print(f"Launcher    {destination}")


def create_windows_shortcut(root):
    app = executable(root)
    if not app:
        raise ValueError("No Phoenix executable was found in this directory")
    powershell = shutil.which("powershell.exe")
    if not powershell:
        raise ValueError("Windows PowerShell is required to create the Start menu shortcut")
    # Pass the executable path as data so PowerShell never interprets its characters.
    script = r"""
$ErrorActionPreference = 'Stop'
$shell = New-Object -ComObject WScript.Shell
$programs = [Environment]::GetFolderPath('Programs')
if (!$programs) { throw 'The Start menu Programs folder is unavailable.' }
[void][IO.Directory]::CreateDirectory($programs)
$name = [Guid]::NewGuid().ToString() + '.lnk'
$temp = Join-Path $programs $name
$destination = Join-Path $programs 'Discord Phoenix.lnk'
try {
    $shortcut = $shell.CreateShortcut($temp)
    $shortcut.TargetPath = $env:DPM_SHORTCUT_TARGET
    $shortcut.WorkingDirectory = [IO.Path]::GetDirectoryName($shortcut.TargetPath)
    $shortcut.Save()
    if ([IO.File]::Exists($destination)) {
        [IO.File]::Replace($temp, $destination, [NullString]::Value)
    } else {
        [IO.File]::Move($temp, $destination)
    }
} finally {
    [IO.File]::Delete($temp)
}
"""
    result = subprocess.run(
        [powershell, "-NoProfile", "-NonInteractive", "-Command", script],
        env={**os.environ, "DPM_SHORTCUT_TARGET": str(app)}, capture_output=True,
    )
    if result.returncode:
        detail = result.stderr.decode(errors="replace").strip()
        raise ValueError(f"Could not create the Start menu shortcut: {detail}")
    print("Launcher    Start menu > Discord Phoenix")


def create_launcher(root):
    if WINDOWS:
        create_windows_shortcut(root)
    else:
        create_desktop(root)
