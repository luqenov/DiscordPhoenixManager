# Discord Phoenix Manager

**`dpm`** is an unofficial CLI for Discord Phoenix. Install, update, and patch Discord Phoenix on Linux or Windows, create a launcher, and manage previous installations. Check published builds for Linux, Windows, and macOS.

## Install

### Quick install (recommended)

**Linux**

```sh
curl -fsSL https://raw.githubusercontent.com/luqenov/DiscordPhoenixManager/main/install.sh | sh
```

**Windows (PowerShell)**

```powershell
irm https://raw.githubusercontent.com/luqenov/DiscordPhoenixManager/main/install.ps1 | iex
```

Both scripts download the latest release binary for your architecture, verify its SHA-256 checksum, and install `dpm` (`~/.local/bin` on Linux, `%LOCALAPPDATA%\DiscordPhoenixManager\bin` on Windows). Set `DPM_VERSION` (e.g. `3.0.0`) or `DPM_INSTALL_DIR` to override the defaults.

### Standalone builds

[GitHub Releases](https://github.com/luqenov/DiscordPhoenixManager/releases) provides static binaries for Linux and Windows (`x64` and `arm64`). On Linux, run `chmod +x dpm-linux-x64` or `chmod +x dpm-linux-arm64` before launching the downloaded file.

### With Go

```sh
go install github.com/luqenov/DiscordPhoenixManager/cmd/dpm@latest
dpm
```

## Use

Run `dpm` for the interactive menu, or use a command directly.

| Command | Action |
| --- | --- |
| `dpm status` | Show the current installation |
| `dpm check` | Check for updates on this system (active channel) |
| `dpm check --channel canary` | Check a specific channel (`stable`, `ptb`, `canary`, `development`) |
| `dpm check --all` | List releases for all channels, platforms, and architectures |
| `dpm check --all --channel stable` | List releases for all platforms and architectures on one channel |
| `dpm install` | Install or update Discord Phoenix on the active channel |
| `dpm install --channel canary` | Install or update a specific channel |
| `dpm patch` | Patch the installed Discord Phoenix (removes the access gate and enables Experiments) |
| `dpm patch --no-experiments` | Patch the installed Discord Phoenix without enabling Experiments |
| `dpm desktop` | Create the Linux launcher or Windows Start menu shortcut |
| `dpm cleanup` | Remove previous installations |
| `dpm uninstall` | Uninstall `dpm` (optionally removes Discord Phoenix and its launcher) |

The default channel is `development` (`stable`, `ptb`, `canary`, and `development` are supported). Change it in the menu or pass `--channel CHANNEL` (e.g. `dpm --channel canary check`).

The default path is `~/DiscordPhoenix` on Linux and `%LOCALAPPDATA%\DiscordPhoenixManager\DiscordPhoenix` on Windows. Set a different path in the menu or use `dpm --dir PATH status`.

## Uninstall

Run `dpm uninstall` (or choose **Uninstall dpm** in the interactive menu) to remove `dpm`, its configuration, and optionally Discord Phoenix and its launcher. Pass `--remove-phoenix --yes` for non-interactive full removal.

You can also remove `dpm` directly with the installer scripts:

**Linux**

```sh
curl -fsSL https://raw.githubusercontent.com/luqenov/DiscordPhoenixManager/main/install.sh | sh -s -- --uninstall
```

**Windows (PowerShell)**

```powershell
$env:DPM_UNINSTALL = '1'; irm https://raw.githubusercontent.com/luqenov/DiscordPhoenixManager/main/install.ps1 | iex
```

## Develop

```sh
go vet ./...
go test ./...
go run ./cmd/dpm
go build -o dpm ./cmd/dpm
```

[CLI entrypoint](./cmd/dpm) · [Internal packages](./internal) · [Build and release workflow](./.github/workflows/release.yml)
