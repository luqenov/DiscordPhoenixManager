# Discord Phoenix Manager

`dpm` is an unofficial command-line manager for the Discord Phoenix development channel. It checks Discord's manifest API for Linux, macOS, and Windows on x64 and ARM64. On Linux and Windows, it installs updates, creates a launcher, and lets you remove previous installations.

[View the Python source code](./dpm).

## Install

Use Python 3.12 or later. Copy the command for your operating system to install `dpm` for your user directly from GitHub.

### Linux

The installer copies `dpm` to `~/.local/bin`. Add that directory to your `PATH` if needed. Install the `brotli` command with your package manager to extract Discord's `.distro` packages.

```sh
(installer=$(mktemp) && trap 'rm -f "$installer"' EXIT && curl -fsSL https://raw.githubusercontent.com/luqenov/discord-phoenix-manager/windows/install.py -o "$installer" && python3 "$installer" --download)
```

### Windows

The installer sets up Brotli in a dedicated Python environment and adds `dpm` to your user `PATH`.

```powershell
$installer = New-TemporaryFile
try {
    Invoke-WebRequest https://raw.githubusercontent.com/luqenov/discord-phoenix-manager/windows/install.py -UseBasicParsing -OutFile $installer.FullName -ErrorAction Stop
    py -3 $installer.FullName --download
} finally {
    Remove-Item -LiteralPath $installer.FullName
}
```

Open a new terminal and run `dpm`. Choose **3** to install or update and **4** to recreate the Start menu shortcut. Close Discord Phoenix before updating so Windows can move its files.

If you already have a checkout, run `python3 install.py` on Linux or `py -3 .\install.py` on Windows from the repository directory.

## Use

```sh
dpm status       # Show the installed version
dpm check        # Check for an update on this system
dpm check --all  # List releases for all platforms and architectures
dpm install      # Install or update on Linux or Windows
dpm desktop      # Create the Linux launcher or Windows Start menu shortcut
dpm cleanup      # List and remove previous installations
```

The default installation path is `~/DiscordPhoenix` on Linux and `%LOCALAPPDATA%\DiscordPhoenixManager\DiscordPhoenix` on Windows. Change it in the interactive menu or use `--dir PATH` before the command to override it for a single invocation. Updates keep the previous installation in a sibling directory. Cleanup asks for confirmation before removing the selected copies.
