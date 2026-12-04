# Discord Phoenix Manager

`dpm` is an unofficial command-line manager for the Discord Phoenix development channel. It checks Discord's manifest API for Linux, macOS, and Windows on x64 and arm64. On Linux, it installs updates, creates a desktop launcher, and lets you remove previous installations.

[View the Python source code](./dpm).

## Install

Use Python 3.12 or later and the `brotli` command to extract Discord's `.distro` packages. From this repository, copy the script somewhere on your `PATH`.

```sh
install -Dm755 dpm ~/.local/bin/dpm
dpm
```

## Use

```sh
dpm status       # Show the installed version
dpm check        # Check for an update on this system
dpm check --all  # List releases for all platforms and architectures
dpm install      # Install or update on Linux
dpm desktop      # Create the Linux desktop launcher
dpm cleanup      # List and remove previous installations
```

The default installation path is `~/DiscordPhoenix`. Change it in the interactive menu or use `dpm --dir PATH status` for a single invocation. Updates keep the previous installation in a sibling directory. Cleanup asks for confirmation before removing the selected copies.
