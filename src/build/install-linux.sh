#!/bin/sh
set -eu

downloads=$(cd "${1:-.}" && pwd -P)
case "${2:-stable}" in
    stable) stem=GAsset; command=gasset ;;
    development) stem=GAsset-Dev; command=gasset-dev ;;
    *) echo 'Use stable or development as the second argument.' >&2; exit 1 ;;
esac
case "$(uname -m)" in
    x86_64) target=linux-amd64 ;;
    aarch64|arm64) target=linux-arm64 ;;
    *) echo 'This installation requires Linux x64 or ARM64.' >&2; exit 1 ;;
esac

data=${XDG_DATA_HOME:-"$HOME/.local/share"}
installation="$data/$command"
bin="$HOME/.local/bin"
mkdir -p "$data" "$bin" "$data/applications" "$data/icons/hicolor/256x256/apps"
if [ -L "$installation" ]; then
    echo "The installation directory must be a real directory: $installation" >&2
    exit 1
fi
command -v flock >/dev/null || { echo 'Installing GAsset requires flock from util-linux.' >&2; exit 1; }
stage=$(mktemp -d "$data/.gasset-install.XXXXXXXX")
mkdir "$stage/new" "$stage/previous"
published=''
completed=false

cleanup() {
    status=$?
    trap - EXIT HUP INT TERM
    if [ "$completed" = false ]; then
        for entry in $published; do
            if ! mv -- "$installation/$entry" "$stage/new/$entry"; then
                echo "Keep the previous installation at $stage/previous" >&2
                exit 1
            fi
        done
        for original in "$stage/previous/"*; do
            [ -e "$original" ] || [ -L "$original" ] || continue
            if ! mv -- "$original" "$installation/"; then
                echo "Keep the previous installation at $stage/previous" >&2
                exit 1
            fi
        done
    fi
    rm -rf -- "$stage"
    exit "$status"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

verify() {
    name=$1
    checksum=$(grep -F "  $name" "$downloads/SHA256SUMS" | awk -v name="$name" '$0 == $1 "  " name { print }')
    [ -n "$checksum" ] || { echo "Missing release checksum for $name" >&2; exit 1; }
    (cd "$downloads" && printf '%s\n' "$checksum" | sha256sum -c -)
}

host="$stem-host-$target.tar.gz"
runtime="$stem-runtime-$target.zip"
assets="$stem-assets-$target.zip"
verify "$host"
verify "$runtime"
verify "$assets"
tar -xzf "$downloads/$host" -C "$stage/new"
unzip -q "$downloads/$runtime" -d "$stage/new"
unzip -q "$downloads/$assets" -d "$stage/new"
mkdir "$stage/new/plugins"
for plugin in "$downloads/"*"-$target.zip"; do
    [ -f "$plugin" ] || continue
    name=${plugin##*/}
    case "$name" in
        GAsset*-runtime-*|GAsset*-assets-*) continue ;;
    esac
    verify "$name"
    cp -- "$plugin" "$stage/new/plugins/"
done

mkdir -p "$installation"
installation=$(cd "$installation" && pwd -P)
# Match the installation lock used by desktop and headless readers.
lock_key=$(printf '%s' "$installation/$command" | sha256sum)
lock_dir="${XDG_CACHE_HOME:-"$HOME/.cache"}/GAsset/update-locks/${lock_key%% *}"
(umask 077; mkdir -p "$lock_dir"; touch "$lock_dir/.host-lock")
exec 9<>"$lock_dir/.host-lock"
if ! flock -n 9; then
    echo "The application installation is busy: $installation" >&2
    exit 1
fi
for entry in "$command" "$command.desktop" "$command.png" runtime assets plugins; do
    [ -e "$stage/new/$entry" ] || { echo "Missing installation component $entry" >&2; exit 1; }
    if [ -e "$installation/$entry" ] || [ -L "$installation/$entry" ]; then
        mv -- "$installation/$entry" "$stage/previous/"
    fi
    mv -- "$stage/new/$entry" "$installation/"
    published="$published $entry"
done
completed=true
ln -sfn "$installation/$command" "$bin/$command"
install -m 644 "$installation/$command.desktop" "$data/applications/"
install -m 644 "$installation/$command.png" "$data/icons/hicolor/256x256/apps/"
printf 'Installed %s in %s\n' "$command" "$installation"
