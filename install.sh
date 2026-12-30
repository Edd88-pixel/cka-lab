#!/bin/bash
# Exécuter depuis la racine extraite avec bash install.sh.
set -euo pipefail
umask 077

fail() { printf '%s\n' "$*" >&2; exit 1; }
[[ "$(uname -s)" == Darwin && "$(uname -m)" == arm64 ]] || fail "Un terminal macOS Apple Silicon natif est nécessaire."
[[ $EUID != 0 ]] || fail "Lancer avec le compte utilisateur, sans sudo."
[[ -f ./go.mod && -f ./assets/lima.yaml && -f ./main.go ]] || fail "Se placer dans la racine cka-lab."
[[ "$HOME" == /* && "$HOME" != / ]] || fail "Dossier personnel invalide."
target="$HOME/.local/bin/cka"
for path in "$HOME/.local" "$HOME/.local/bin" "$target"; do
    [[ ! -L "$path" ]] || fail "Lien existant refusé : $path"
done
[[ ! -e "$target" ]] || fail "Rien n’a été remplacé. Destination occupée : $target"
command -v go >/dev/null || fail "Go 1.26 ou 1.27 natif requis."
for tool in zsh vim; do command -v "$tool" >/dev/null || fail "$tool est nécessaire."; done
export GOENV=off GOTOOLCHAIN=local GOWORK=off GOPROXY=off CGO_ENABLED=0
unset GOFLAGS GOOS GOARCH GOROOT GOTMPDIR
unset CKA_VALIDATE_KUBEADM CKA_VALIDATE_OLD CKA_VALIDATE_LIMA CKA_VALIDATE_HAPROXY CKA_ARTIFACTS CKA_RENDER
[[ "$(go env GOHOSTOS)/$(go env GOHOSTARCH)" == darwin/arm64 ]] || fail "Go darwin/arm64 natif requis."
version=$(go env GOVERSION)
[[ "$version" =~ ^go1\.(26|27)\.[0-9]+$ ]] || fail "Version Go non validée : $version"
mkdir -p "$HOME/.local/bin"
tmp=$(mktemp -d "$HOME/.local/bin/.cka-build.XXXXXXXX")
cleanup() {
    case "$tmp" in
        "$HOME"/.local/bin/.cka-build.????????) rm -rf -- "$tmp" ;;
    esac
}
trap cleanup EXIT
trap 'exit 130' INT TERM HUP
export GOCACHE="$tmp/cache" GOPATH="$tmp/go" GOMODCACHE="$tmp/mod" TMPDIR="$tmp"
go test -mod=readonly -buildvcs=false ./...
go build -mod=readonly -trimpath -buildvcs=false -o "$tmp/cka" .
chmod 700 "$tmp/cka"
"$tmp/cka" --version
# Création atomique sans écrasement, y compris si une autre installation vient de finir.
ln "$tmp/cka" "$target" || fail "Destination indisponible : $target"
printf 'Installé dans %s\n' "$target"
printf "Pour ce terminal : export PATH=\"\$HOME/.local/bin:\$PATH\" puis cka start\n"
