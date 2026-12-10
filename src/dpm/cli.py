import argparse
from concurrent.futures import ThreadPoolExecutor
from http.client import HTTPException
import json
import sys
import tarfile

from .config import WINDOWS, config_file, default_directory, local_path, read_json, write_text
from .console import activity, menu_screen, paint
from .installed import compare, executable, installed_version, print_status
from .installer import cleanup, install
from .launchers import create_launcher
from .patcher import patch_installation
from .releases import ARCHES, PLATFORMS, all_targets, fetch_release, native_target, selected_target


def check(root, targets, native):
    if len(targets) == 1:
        print_status(root)
    with activity("Checking Discord manifests"), ThreadPoolExecutor(max_workers=6) as pool:
        requests = [pool.submit(fetch_release, *target) for target in targets]
    failed = False
    for target, request in zip(targets, requests):
        label = f"{PLATFORMS[target[0]]} {target[1]}"
        try:
            release = request.result()
        except (HTTPException, OSError, ValueError) as error:
            print(paint(f"{label}  {error}", "91"), file=sys.stderr)
            failed = True
            continue
        version = paint(release.version, "96")
        print(f"{label}  {version}")
        if target == native and executable(root):
            print(f"  {compare(installed_version(root), release.version)}")
        print(f"  {release.url}")
    return int(failed)


def menu(root, native, redraw):
    launcher = "a Start menu shortcut" if WINDOWS else "a .desktop launcher"
    title = "Discord Phoenix - development" if WINDOWS else "◆  Discord Phoenix  ·  development"
    while True:
        if redraw:
            print("\033[H\033[2J", end="", flush=True)
        print(f"\n{paint(title, '1;95')}")
        print_status(root)
        print(
            "\n  1  Check for updates on this system\n"
            "  2  List releases for Linux, macOS, and Windows\n"
            "  3  Download and install or update (Linux / Windows)\n"
            "  4  Patch installed Discord Phoenix\n"
            f"  5  Create {launcher}\n"
            "  6  Change the default directory\n"
            "  7  Remove previous installations\n"
            "  0  Exit\n"
        )
        while True:
            choice = input("Select › ").strip()
            if not choice or "\x1b" in choice or "\x9b" in choice:
                continue
            if choice in {"0", "1", "2", "3", "4", "5", "6", "7"}:
                break
            print(paint("Invalid option.", "93"))
        if choice == "0":
            return 0
        if redraw:
            print("\033[H\033[2J", end="", flush=True)
        try:
            if choice == "1":
                check(root, [selected_target(native)], native)
            elif choice == "2":
                check(root, all_targets(), native)
            elif choice == "3":
                install(root, native)
            elif choice == "4":
                enable_experiments = (
                    input("Enable Experiments in Settings as well? [Y/n] ").strip().lower()
                    not in {"n", "no"}
                )
                patch_installation(root, experiments=enable_experiments)
            elif choice == "5":
                create_launcher(root)
            elif choice == "6":
                default = default_directory()
                value = input(f"New path [Enter for {default}] › ").strip()
                new_root = local_path(value) if value else default
                write_text(config_file(), json.dumps({"directory": str(new_root)}) + "\n", 0o600)
                root = new_root
                print(f"Default directory saved to {config_file()}")
            elif choice == "7":
                cleanup(root)
        except (HTTPException, OSError, ValueError, tarfile.TarError) as error:
            print(paint(f"Error: {error}", "91"), file=sys.stderr)
        if redraw:
            input("\nPress Enter to return to the menu › ")


def main():
    parser = argparse.ArgumentParser(description="Discord Phoenix Manager")
    parser.add_argument("--dir", metavar="PATH", help="installation directory for this run")
    commands = parser.add_subparsers(dest="command")
    commands.add_parser("status", help="show the installation status")
    checks = commands.add_parser("check", help="check the official manifest")
    checks.add_argument("--all", action="store_true", help="check all six targets")
    checks.add_argument("--platform", choices=PLATFORMS, help="platform to check")
    checks.add_argument("--arch", choices=ARCHES, help="architecture to check")
    commands.add_parser("install", help="download and set up Phoenix on Linux or Windows")
    patch_cmd = commands.add_parser("patch", help="patch the installed Phoenix executable")
    patch_cmd.add_argument(
        "--no-experiments",
        action="store_true",
        help="skip enabling Experiments in Settings",
    )
    commands.add_parser("desktop", help="create a desktop launcher or Windows Start menu shortcut")
    commands.add_parser("cleanup", help="list and remove previous installations")
    args = parser.parse_args()
    if args.command == "check" and args.all and (args.platform or args.arch):
        checks.error("--all cannot be combined with --platform or --arch")
    try:
        config = read_json(config_file()) if not args.dir else {}
        default = str(default_directory())
        saved_dir = config.get("directory", default) if isinstance(config, dict) else default
        root = local_path(args.dir or saved_dir)
        native = native_target()
        if args.command == "status":
            print_status(root)
        elif args.command == "check":
            targets = all_targets() if args.all else [selected_target(native, args.platform, args.arch)]
            return check(root, targets, native)
        elif args.command == "install":
            install(root, native)
        elif args.command == "patch":
            patch_installation(root, experiments=not args.no_experiments)
        elif args.command == "desktop":
            create_launcher(root)
        elif args.command == "cleanup":
            cleanup(root)
        else:
            with menu_screen() as redraw:
                return menu(root, native, redraw)
        return 0
    except (HTTPException, OSError, ValueError, TypeError, tarfile.TarError) as error:
        print(paint(f"Error: {error}", "91"), file=sys.stderr)
        return 1
    except (EOFError, KeyboardInterrupt):
        print()
        return 130
