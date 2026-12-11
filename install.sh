#!/bin/sh
set -eu

REPO="luqenov/DiscordPhoenixManager"
INSTALL_DIR="${DPM_INSTALL_DIR:-${HOME}/.local/bin}"
VERSION="${DPM_VERSION:-}"
ACTION="install"

for arg in "$@"; do
    case "$arg" in
        --uninstall|uninstall) ACTION="uninstall" ;;
    esac
done
if [ "${DPM_UNINSTALL:-}" = "1" ]; then
    ACTION="uninstall"
fi

if [ "$ACTION" = "uninstall" ]; then
    BIN_PATH="${INSTALL_DIR}/dpm"
    CFG_DIR="${XDG_CONFIG_HOME:-${HOME}/.config}/dpm"
    CFG_FILE="${CFG_DIR}/config.json"

    if [ -e "$BIN_PATH" ] || [ -L "$BIN_PATH" ]; then
        rm -f "$BIN_PATH"
        printf 'Removed %s\n' "$BIN_PATH"
    else
        printf 'dpm binary not found at %s\n' "$BIN_PATH"
    fi

    if [ -e "$CFG_FILE" ]; then
        rm -f "$CFG_FILE"
        printf 'Removed %s\n' "$CFG_FILE"
    fi
    if [ -d "$CFG_DIR" ]; then
        rmdir "$CFG_DIR" 2>/dev/null || true
    fi

    printf 'dpm has been uninstalled.\n'
    printf 'Note: to also remove Discord Phoenix and its launcher, run "dpm uninstall" before removing the binary.\n'
    exit 0
fi

fail() {
    printf 'error: %s\n' "$1" >&2
    exit 1
}

need_cmd() {
    command -v "$1" >/dev/null 2>&1
}

download() {
    url="$1"
    dest="$2"
    if need_cmd curl; then
        curl -fsSL --retry 3 -o "$dest" "$url"
    elif need_cmd wget; then
        wget -q -O "$dest" "$url"
    else
        fail "curl or wget is required"
    fi
}

sha256_file() {
    file="$1"
    if need_cmd sha256sum; then
        sha256sum "$file" | awk '{print $1}'
    elif need_cmd shasum; then
        shasum -a 256 "$file" | awk '{print $1}'
    else
        return 1
    fi
}

OS="$(uname -s)"
if [ "$OS" != "Linux" ]; then
    fail "unsupported OS: $OS (use install.ps1 on Windows)"
fi

RAW_ARCH="$(uname -m)"
case "$RAW_ARCH" in
    x86_64|amd64) ARCH="x64" ;;
    aarch64|arm64) ARCH="arm64" ;;
    *) fail "unsupported architecture: $RAW_ARCH" ;;
esac

ASSET="dpm-linux-${ARCH}"

if [ -n "$VERSION" ]; then
    case "$VERSION" in
        v*) TAG="$VERSION" ;;
        *) TAG="v$VERSION" ;;
    esac
    BASE_URL="https://github.com/${REPO}/releases/download/${TAG}"
else
    BASE_URL="https://github.com/${REPO}/releases/latest/download"
fi

TMP_DIR="$(mktemp -d)"
cleanup() {
    rm -rf "$TMP_DIR"
}
trap cleanup EXIT INT TERM

TMP_BIN="${TMP_DIR}/${ASSET}"
TMP_SUMS="${TMP_DIR}/SHA256SUMS"

printf 'Downloading %s...\n' "$ASSET"
download "${BASE_URL}/${ASSET}" "$TMP_BIN" || fail "failed to download ${BASE_URL}/${ASSET}"

if download "${BASE_URL}/SHA256SUMS" "$TMP_SUMS" 2>/dev/null; then
    EXPECTED="$(awk -v name="$ASSET" '$2 == name || $2 == "*"name {print tolower($1); exit}' "$TMP_SUMS")"
    if [ -n "$EXPECTED" ]; then
        if ACTUAL="$(sha256_file "$TMP_BIN")"; then
            ACTUAL="$(printf '%s' "$ACTUAL" | tr '[:upper:]' '[:lower:]')"
            if [ "$ACTUAL" != "$EXPECTED" ]; then
                fail "checksum mismatch for ${ASSET} (expected ${EXPECTED}, got ${ACTUAL})"
            fi
            printf 'Verified SHA-256 checksum.\n'
        fi
    fi
fi

mkdir -p "$INSTALL_DIR"
STAGED="${INSTALL_DIR}/.dpm.tmp.$$"
cp "$TMP_BIN" "$STAGED"
chmod 755 "$STAGED"
mv -f "$STAGED" "${INSTALL_DIR}/dpm"

printf 'Installed dpm to %s/dpm\n' "$INSTALL_DIR"
if VERSION_OUT="$("${INSTALL_DIR}/dpm" --version 2>/dev/null)"; then
    printf '%s\n' "$VERSION_OUT"
fi

case ":${PATH}:" in
    *":${INSTALL_DIR}:"*) ;;
    *)
        printf '\n%s is not in your PATH. Add it with:\n' "$INSTALL_DIR"
        printf '  export PATH="%s:$%s"\n' "$INSTALL_DIR" "PATH"
        ;;
esac
