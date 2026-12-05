from contextlib import contextmanager
import json
from pathlib import Path
import re
import shutil
import tarfile
import tempfile

import brotli

from .config import CHUNK, WINDOWS, read_json, write_text
from .console import activity, paint
from .installed import STATE, compare, executable, installed_version, print_status
from .launchers import create_launcher
from .releases import ARCHES, download, fetch_release


BACKUP_SUFFIX = ".previous-"


def extract(package, staging):
    try:
        archive = tarfile.open(package, "r:*")
    except tarfile.ReadError:
        tar_path = package.with_suffix(".tar")
        decompressor = brotli.Decompressor()
        with package.open("rb") as source, tar_path.open("wb") as output:
            try:
                while chunk := source.read(CHUNK):
                    output.write(decompressor.process(chunk))
            except brotli.error as error:
                raise ValueError("Could not decompress the package with Brotli") from error
        if not decompressor.is_finished():
            raise ValueError("The Brotli package is incomplete")
        archive = tarfile.open(tar_path, "r:")
    with archive:
        archive.extractall(staging, filter="data")


@contextmanager
def installation_lock(root):
    lock_path = root.parent / f".{root.name}.phoenix.lock"
    busy = "An installation or cleanup is already in progress for this directory"
    with lock_path.open("a+b") as lock:
        if WINDOWS:
            import errno
            import msvcrt

            lock.seek(0)
            try:
                msvcrt.locking(lock.fileno(), msvcrt.LK_NBLCK, 1)
            except OSError as error:
                if error.errno != errno.EACCES:
                    raise
                raise ValueError(busy) from None
            try:
                yield
            finally:
                lock.seek(0)
                msvcrt.locking(lock.fileno(), msvcrt.LK_UNLCK, 1)
        else:
            import fcntl

            try:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            except BlockingIOError:
                raise ValueError(busy) from None
            yield


def linked_directory(path):
    return path.is_symlink() or (WINDOWS and path.is_junction())


def install(root, native):
    if native[0] not in {"linux", "win"} or native[1] not in ARCHES:
        raise ValueError("Automatic installation requires Linux or Windows on x64 or arm64")
    root.parent.mkdir(parents=True, exist_ok=True)
    with installation_lock(root):
        if linked_directory(root) or (root.exists() and not root.is_dir()):
            raise ValueError("Choose a regular installation directory")
        if root.exists() and not executable(root) and any(root.iterdir()):
            raise ValueError("The directory contains files from another installation or application")
        with activity("Checking for the latest version"):
            release = fetch_release(*native)
        print_status(root)
        print(f"Published   {release.version}")
        current = installed_version(root)
        if current and compare(current, release.version) != "update available":
            print(compare(current, release.version).capitalize())
            create_launcher(root)
            return
        if input("Download, install, and create the launcher? [y/N] ").strip().lower() not in {"y", "yes"}:
            return
        if not release.sha256:
            print(paint("The manifest did not publish a SHA-256 for this package.", "93"))
        with tempfile.TemporaryDirectory(prefix=f".{root.name}-", dir=root.parent) as work:
            work = Path(work)
            package = work / "package.distro"
            staging = work / "app"
            staging.mkdir()
            with activity("Downloading the Discord package"):
                download(release, package)
            with activity("Extracting the package"):
                extract(package, staging)
            manifest = read_json(staging / "delta_manifest.json")
            if not executable(staging) or not isinstance(manifest, dict) or not isinstance(
                manifest.get("files"), dict
            ):
                raise ValueError("The package is missing the expected Discord Phoenix files")
            write_text(staging / STATE, json.dumps({"version": release.version}) + "\n")
            backup = None
            if root.exists():
                backup = Path(tempfile.mkdtemp(prefix=f"{root.name}{BACKUP_SUFFIX}", dir=root.parent))
                try:
                    root.rename(backup / "app")
                except OSError:
                    backup.rmdir()
                    raise
            try:
                staging.rename(root)
                try:
                    create_launcher(root)
                except BaseException:
                    root.rename(staging)
                    raise
            except BaseException:
                if backup is not None:
                    (backup / "app").rename(root)
                    backup.rmdir()
                raise
        print(paint(f"Discord Phoenix {release.version} installed.", "92"))
        if backup is not None:
            print(f"Previous installation   {backup / 'app'}")


def previous_installations(root):
    if not root.parent.is_dir():
        return {}
    prefix = f"{root.name}{BACKUP_SUFFIX}"
    backups = {}
    for folder in sorted(root.parent.iterdir()):
        if not folder.name.startswith(prefix) or not re.fullmatch(r"[a-z0-9_]{8}", folder.name[len(prefix):]):
            continue
        app = folder / "app"
        if linked_directory(folder) or linked_directory(app) or not app.is_dir() or not executable(app):
            continue
        info = app.stat()
        backups[app] = (info.st_dev, info.st_ino)
    return backups


def cleanup(root):
    backups = previous_installations(root)
    if not backups:
        print("No previous installations found.")
        return

    choices = {str(number): app for number, app in enumerate(backups, 1)}
    print("Previous installations")
    for number, app in choices.items():
        print(f"  {number}  {installed_version(app) or 'version unknown'}   {app}")
    choice = input("Select a number, 'all', or Enter to cancel › ").strip().lower()
    if not choice:
        return
    if choice == "all":
        selected = list(backups)
    elif choice in choices:
        selected = [choices[choice]]
    else:
        raise ValueError("Select a listed installation number or 'all'")
    for app in selected:
        print(f"  {app}")
    if input("Permanently remove the selected installations? [y/N] ").strip().lower() not in {"y", "yes"}:
        return

    with installation_lock(root):
        current = previous_installations(root)
        if any(current.get(app) != backups[app] for app in selected):
            raise ValueError("The selected installations changed. Run cleanup again.")
        for app in selected:
            shutil.rmtree(app)
            if not any(app.parent.iterdir()):
                app.parent.rmdir()
            print(paint(f"Removed   {app}", "92"))
