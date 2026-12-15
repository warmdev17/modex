#!/bin/sh
set -eu
umask 077
version=${MODEX_VERSION:-}
prefix=${HOME:?}/.local/bin
while [ "$#" -gt 0 ]; do
    case "$1" in
        --version) [ "$#" -ge 2 ] || exit 2; version=$2; shift 2 ;;
        --prefix) [ "$#" -ge 2 ] || exit 2; prefix=$2; shift 2 ;;
        *) echo 'Usage: install.sh [--version v0.1.0-dev.91] [--prefix /absolute/bin]' >&2; exit 2 ;;
    esac
done
case "$prefix" in /*) ;; *) echo 'Prefix must be absolute' >&2; exit 2 ;; esac
case "$(uname -s)" in
    Linux) platform=linux ;;
    Darwin) platform=darwin ;;
    MINGW*|MSYS*|CYGWIN*) echo 'Use native PowerShell installer: irm https://modex.io.vn/install.ps1 | iex' >&2; exit 1 ;;
    *) echo 'Unsupported OS; Windows users should run: irm https://modex.io.vn/install.ps1 | iex' >&2; exit 1 ;;
esac
case "$(uname -m)" in x86_64|amd64) arch=amd64 ;; aarch64|arm64) arch=arm64 ;; *) echo 'Unsupported CPU' >&2; exit 1 ;; esac
for tool in curl tar mktemp awk cp chmod mv; do command -v "$tool" >/dev/null || { echo "Missing $tool" >&2; exit 1; }; done
if command -v sha256sum >/dev/null; then hash=sha256sum
elif command -v shasum >/dev/null; then hash=shasum
else echo 'sha256sum or shasum is required' >&2; exit 1; fi
work=$(mktemp -d "${TMPDIR:-/tmp}/modex-install.XXXXXXXX")
staged=
cleanup() { rm -rf "$work"; if [ -n "$staged" ]; then rm -rf "$staged"; fi; }
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

resolve_latest_release() {
    api_url=${MODEX_RELEASES_API:-https://api.github.com/repos/warmdev17/modex/releases?per_page=20}
    curl --fail --silent --show-error --location --proto '=https' --tlsv1.2 \
        -H 'Accept: application/vnd.github+json' \
        -A 'modex-installer' \
        "$api_url" -o "$work/releases.json"
    awk -v os="$platform" -v arch="$arch" '
    function reset_rel() {
        rel_tag = ""; rel_draft = 0; rel_assets = "\n"; in_assets = 0; cur_key = ""; expect_val = 0; last_valid = 0; bare = ""
    }
    function finish_bare() {
        if (expect_val && bare != "") {
            if (bdepth == 1 && cur_key == "draft" && bare == "true") rel_draft = 1
            expect_val = 0; cur_key = ""
        }
        bare = ""
    }
    function check_rel() {
        if (!rel_draft && rel_tag ~ /^v[0-9]/ && rel_tag !~ /[^a-zA-Z0-9.+-]/) {
            want = "modex_" substr(rel_tag, 2) "_" os "_" arch ".tar.gz"
            if (index(rel_assets, "\n" want "\n") > 0) {
                print rel_tag
                exit 0
            }
        }
    }
    BEGIN { bdepth = 0; brdepth = 0; in_str = 0; esc = 0; reset_rel() }
    {
        n = length($0)
        for (i = 1; i <= n; i++) {
            c = substr($0, i, 1)
            if (in_str) {
                if (esc) {
                    if (length(sbuf) < 512) sbuf = sbuf c
                    esc = 0
                } else if (c == "\\") {
                    esc = 1
                } else if (c == "\"") {
                    in_str = 0
                    if (expect_val) {
                        if (bdepth == 1 && cur_key == "tag_name") rel_tag = sbuf
                        else if (in_assets && bdepth == 2 && cur_key == "name") rel_assets = rel_assets sbuf "\n"
                        expect_val = 0; cur_key = ""; last_valid = 0
                    } else {
                        last_str = sbuf; last_valid = 1
                    }
                } else {
                    if (length(sbuf) < 512) sbuf = sbuf c
                }
                continue
            }
            if (c == "\"") {
                bare = ""; in_str = 1; sbuf = ""; esc = 0
            } else if (c == "{") {
                finish_bare()
                expect_val = 0; cur_key = ""; last_valid = 0
                bdepth++
                if (bdepth == 1) reset_rel()
            } else if (c == "}") {
                finish_bare()
                expect_val = 0; cur_key = ""; last_valid = 0
                if (bdepth == 1) check_rel()
                bdepth--
            } else if (c == "[") {
                finish_bare()
                brdepth++
                if (bdepth == 1 && expect_val && cur_key == "assets") {
                    in_assets = 1; assets_br = brdepth
                }
                expect_val = 0; cur_key = ""; last_valid = 0
            } else if (c == "]") {
                finish_bare()
                expect_val = 0; cur_key = ""; last_valid = 0
                if (in_assets && brdepth == assets_br) in_assets = 0
                brdepth--
            } else if (c == ":") {
                bare = ""
                if ((bdepth == 1 || (in_assets && bdepth == 2)) && last_valid) {
                    cur_key = last_str; expect_val = 1
                }
                last_valid = 0
            } else if (c == ",") {
                finish_bare()
                expect_val = 0; cur_key = ""; last_valid = 0
            } else if (c ~ /[ \t\r\n]/) {
                finish_bare()
            } else {
                if (length(bare) < 16) bare = bare c
            }
        }
    }
    ' "$work/releases.json"
}

if [ -z "$version" ]; then
    version=$(resolve_latest_release || true)
    [ -n "$version" ] || { echo "No published release contains modex_${platform}_${arch}.tar.gz; pass --version v..." >&2; exit 1; }
fi
case "$version" in v[0-9]*) ;; *) echo 'An explicit release version (v...) is required.' >&2; exit 2 ;; esac
case "$version" in *[!a-zA-Z0-9.+-]*) echo 'Invalid version' >&2; exit 2 ;; esac

asset="modex_${version#v}_${platform}_${arch}.tar.gz"
dl_root=${MODEX_DOWNLOAD_BASE:-https://github.com/warmdev17/modex/releases/download}
base="$dl_root/$version"
curl --fail --location --proto '=https' --tlsv1.2 "$base/$asset" -o "$work/archive.tar.gz"
if ! curl --fail --silent --location --proto '=https' --tlsv1.2 "$base/checksums.txt" -o "$work/checksums.txt"; then
    rm -f "$work/checksums.txt"
    curl --fail --location --proto '=https' --tlsv1.2 "$base/SHA256SUMS.txt" -o "$work/checksums.txt"
fi
expected=$(awk -v name="$asset" '{ target = $2; sub(/^\*/, "", target); if (target == name) { print $1; count++ } } END { if (count != 1) exit 1 }' "$work/checksums.txt")
[ "${#expected}" = 64 ] || { echo 'Invalid checksum entry' >&2; exit 1; }
case "$expected" in *[!0-9a-fA-F]*) echo 'Invalid checksum' >&2; exit 1 ;; esac
expected_lower=$(printf '%s' "$expected" | tr 'A-F' 'a-f')
if [ "$hash" = sha256sum ]; then actual=$(sha256sum "$work/archive.tar.gz" | awk '{print $1}')
else actual=$(shasum -a 256 "$work/archive.tar.gz" | awk '{print $1}'); fi
actual_lower=$(printf '%s' "$actual" | tr 'A-F' 'a-f')
[ "$actual_lower" = "$expected_lower" ] || { echo 'Checksum mismatch; nothing installed' >&2; exit 1; }
for file in modex modex-host; do
    tar -xOzf "$work/archive.tar.gz" "$file" > "$work/$file"
    [ -s "$work/$file" ] || { echo "Invalid binary $file" >&2; exit 1; }
    [ ! -d "$prefix/$file" ] || { echo "Destination is a directory: $file" >&2; exit 1; }
done
mkdir -p "$prefix"
staged=$(mktemp -d "$prefix/.modex-install.XXXXXXXX")
for file in modex modex-host; do cp "$work/$file" "$staged/$file"; chmod 755 "$staged/$file"; done
for file in modex modex-host; do mv -f "$staged/$file" "$prefix/$file"; done
printf 'Installed %s in %s. Existing services were not restarted.\n' "$version" "$prefix"
case ":$PATH:" in *":$prefix:"*) ;; *) printf 'Add this directory to PATH: %s\n' "$prefix" ;; esac
printf 'Next: modex doctor\nThen configure a project service: modex service install --workspace /absolute/project && modex service start\nOptional Cloud Relay login: modex-host --login\n'
