# Discord Phoenix Manager

`dpm` is an unofficial command-line manager for the Discord Phoenix development channel. It checks Discord's manifest API for Linux, macOS, and Windows on x64 and ARM64. On Linux and Windows, it installs updates, creates a launcher, and lets you remove previous installations.

[View the Python source code](./dpm).

## Install

Use Python 3.12 or later. Run the commands below from the repository directory.

### Linux

Install the `brotli` command to extract Discord's `.distro` packages, then copy `dpm` somewhere on your `PATH`.

```sh
install -Dm755 dpm ~/.local/bin/dpm
dpm
```

### Windows

Install the Brotli Python package and run `dpm` from PowerShell. The installer uses Windows PowerShell to create a shortcut in your Start menu.

```powershell
py -3 -m pip install Brotli
py -3 .\dpm
```

Choose **3** to install or update and **4** to recreate the shortcut. Close Discord Phoenix before updating so Windows can move its files. To run a command directly, use `py -3 .\dpm install` or replace `install` with any command below.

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
