from dataclasses import dataclass
import hashlib
import json
import platform
import re
from urllib.error import HTTPError, URLError
from urllib.parse import urlencode, urlsplit
from urllib.request import HTTPRedirectHandler, Request, build_opener

from .config import CHUNK


API = "https://updates.discord.com/distributions/phoenix/manifests/latest"
PLATFORMS = {"linux": "Linux", "osx": "macOS", "win": "Windows"}
ARCHES = ("x64", "arm64")


@dataclass(frozen=True)
class Release:
    version: str
    url: str
    sha256: str | None


def https_url(url):
    if not isinstance(url, str) or any(char.isspace() or ord(char) < 32 for char in url):
        raise ValueError("Invalid URL in the manifest")
    parsed = urlsplit(url)
    if parsed.scheme != "https" or not parsed.hostname or parsed.username or parsed.password:
        raise ValueError("Downloads require an HTTPS URL without credentials")
    return url


class HTTPSRedirect(HTTPRedirectHandler):
    def redirect_request(self, request, response, code, message, headers, new_url):
        return super().redirect_request(
            request, response, code, message, headers, https_url(new_url)
        )


def open_url(url, accept):
    request = Request(https_url(url), headers={
        "Accept": accept,
        "User-Agent": "discord-phoenix-manager/1.0",
    })
    try:
        return build_opener(HTTPSRedirect()).open(request, timeout=30)
    except HTTPError as error:
        raise ValueError(f"HTTP {error.code} ({urlsplit(url).hostname})") from error
    except URLError as error:
        raise ValueError(f"Could not connect to {urlsplit(url).hostname}: {error.reason}") from error


def version_text(value):
    if isinstance(value, list) and value and all(type(part) is int for part in value):
        value = ".".join(map(str, value))
    if isinstance(value, str) and re.fullmatch(r"[0-9]+(?:\.[0-9]+)*", value):
        return value
    return None


def fetch_release(target, arch):
    query = urlencode({"arch": arch, "channel": "development", "platform": target})
    with open_url(f"{API}?{query}", "application/json") as response:
        manifest = json.load(response)
    full = manifest.get("full", manifest) if isinstance(manifest, dict) else None
    if not isinstance(full, dict):
        raise ValueError("The manifest does not list a full package")
    version = version_text(full.get("host_version") or full.get("version"))
    if not version or not full.get("url"):
        raise ValueError("The manifest is missing the full package version or URL")
    checksum = full.get("package_sha256", full.get("sha256"))
    if checksum is not None and (
        not isinstance(checksum, str) or not re.fullmatch(r"[0-9a-fA-F]{64}", checksum)
    ):
        raise ValueError("Invalid SHA-256 in the manifest")
    return Release(version, https_url(full["url"]), checksum)


def download(release, destination):
    checksum = hashlib.sha256()
    with open_url(release.url, "application/octet-stream") as response, destination.open("wb") as out:
        expected = response.headers.get("Content-Length")
        total = 0
        while chunk := response.read(CHUNK):
            out.write(chunk)
            checksum.update(chunk)
            total += len(chunk)
    if expected and total != int(expected):
        raise ValueError("The server sent an incomplete download")
    if release.sha256 and checksum.hexdigest() != release.sha256.lower():
        raise ValueError("The package SHA-256 does not match the manifest")


def native_target():
    target = {"Linux": "linux", "Darwin": "osx", "Windows": "win"}.get(platform.system())
    arch = {
        "x86_64": "x64", "amd64": "x64", "arm64": "arm64", "aarch64": "arm64",
    }.get(platform.machine().lower())
    return target, arch





def selected_target(native, target=None, arch=None):
    target, arch = target or native[0], arch or native[1]
    if target not in PLATFORMS or arch not in ARCHES:
        raise ValueError("Specify a supported target with --platform and --arch, or use check --all")
    return target, arch


def all_targets():
    return [(target, arch) for target in PLATFORMS for arch in ARCHES]
