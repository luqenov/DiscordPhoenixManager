# Discord Phoenix Manager

**`dpm`** is an unofficial CLI for Discord Phoenix. Install, update, and patch Discord Phoenix on Linux or Windows, create a launcher, and manage previous installations. Check published builds for Linux, Windows, and macOS.

## Install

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
go vet ./...
go test ./...
go run ./cmd/dpm
go build -o dpm ./cmd/dpm
```

[CLI entrypoint](./cmd/dpm) · [Internal packages](./internal) · [Build and release workflow](./.github/workflows/release.yml)
