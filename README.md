# Discord Phoenix Manager

`dpm` is an unofficial command-line manager for the Discord Phoenix development channel. It checks Discord's manifest API for Linux, macOS, and Windows on x64 and ARM64. On Linux and Windows, it installs updates, creates a launcher, and lets you remove previous installations.

[View the Python source code](./src/discord_phoenix_manager).

## Install

### With uv

Install from the development branch without cloning. uv sets up the Python environment and installs the `dpm` command.

```sh
uv tool install https://github.com/luqenov/discord-phoenix-manager/archive/refs/heads/dev.zip
dpm
```

### From GitHub Releases

Tagged releases provide standalone x64 builds for Linux and Windows with Python and Brotli bundled. Download the executable for your operating system from [Releases](https://github.com/luqenov/discord-phoenix-manager/releases). On Linux, run `chmod +x dpm-linux-x64` before executing it.

### With Python

Use Python 3.12 or later with `venv` and `pip`. The following commands install `dpm` for your user directly from GitHub.

#### Linux

The installer places the `dpm` command in `~/.local/bin`. Add that directory to your `PATH` if needed.

```sh
(installer=$(mktemp) && trap 'rm -f "$installer"' EXIT && curl -fsSL https://raw.githubusercontent.com/luqenov/discord-phoenix-manager/dev/install.py -o "$installer" && python3 "$installer" --download)
```

#### Windows

The installer sets up Brotli in a dedicated Python environment and adds `dpm` to your user `PATH`.

```powershell
$installer = New-TemporaryFile
try {
    Invoke-WebRequest https://raw.githubusercontent.com/luqenov/discord-phoenix-manager/dev/install.py -UseBasicParsing -OutFile $installer.FullName -ErrorAction Stop
    py -3 $installer.FullName --download
} finally {
    Remove-Item -LiteralPath $installer.FullName
}
```

Open a new terminal and run `dpm`. Choose **3** to install or update and **4** to recreate the Start menu shortcut. Close Discord Phoenix before updating so Windows can move its files.

If you already have a checkout, run `python3 install.py` on Linux or `py -3 .\install.py` on Windows from the repository directory.

## Development

```sh
uv sync --locked
uv run --locked dpm --help
uv build
```

GitHub Actions builds and smoke-tests the Linux and Windows executables. Push a `v*` tag from `main` to publish them with a SHA-256 checksum file.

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
