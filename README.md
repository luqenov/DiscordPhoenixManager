# Discord Phoenix Manager

**`dpm`** is an unofficial CLI for Discord Phoenix. Install and update on Linux or Windows, create a launcher, and manage previous installations. Check published builds for Linux, Windows, and macOS.

## Install

### With uv

```sh
uv tool install https://github.com/luqenov/DiscordPhoenixManager/archive/refs/heads/main.zip
dpm
```

### With Python 3.12+

Copy the command for your system. Python needs `venv` and `pip`.

**Linux**

```sh
(installer=$(mktemp) && trap 'rm -f "$installer"' EXIT && curl -fsSL https://raw.githubusercontent.com/luqenov/DiscordPhoenixManager/main/install.py -o "$installer" && python3 "$installer" --download)
```

Add `~/.local/bin` to your PATH if needed.

**Windows PowerShell**

```powershell
$installer = New-TemporaryFile
try {
    Invoke-WebRequest https://raw.githubusercontent.com/luqenov/DiscordPhoenixManager/main/install.py -UseBasicParsing -OutFile $installer.FullName -ErrorAction Stop
    py -3 $installer.FullName --download
} finally {
    Remove-Item -LiteralPath $installer.FullName
}
```

Open a new terminal and run `dpm`. Close Discord Phoenix before updating it on Windows.

### Standalone builds

[GitHub Releases](https://github.com/luqenov/DiscordPhoenixManager/releases) provides Linux and Windows builds for x64 and ARM64. On Linux, run `chmod +x dpm-linux-x64` or `chmod +x dpm-linux-arm64` before launching the downloaded file.

## Use

Run `dpm` for the interactive menu, or use a command directly.

| Command | Action |
| --- | --- |
| `dpm status` | Show the current installation |
| `dpm check` | Check for updates on this system |
| `dpm check --all` | List releases for all platforms and architectures |
| `dpm install` | Install or update Discord Phoenix |
| `dpm patch` | Patch the installed Discord Phoenix (removes the access gate and enables Experiments) |
| `dpm patch --no-experiments` | Patch the installed Discord Phoenix without enabling Experiments |
| `dpm desktop` | Create the Linux launcher or Windows Start menu shortcut |
| `dpm cleanup` | Remove previous installations |

The default path is `~/DiscordPhoenix` on Linux and `%LOCALAPPDATA%\DiscordPhoenixManager\DiscordPhoenix` on Windows. Set a different path in the menu or use `dpm --dir PATH status`.

## Develop

```sh
uv sync --locked
uv run dpm
uv build
```

[Source code](./src/dpm) · [Build and release workflow](./.github/workflows/release.yml)
