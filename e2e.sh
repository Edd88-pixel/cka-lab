#!/bin/bash
# Recette volontaire réservée à un HOME neuf. Pas d'installation dans le compte courant.
set -euo pipefail
umask 077
[[ "$(uname -s)/$(uname -m)" == Darwin/arm64 ]] || { echo 'macOS Apple Silicon requis.' >&2; exit 1; }
[[ $EUID != 0 && "$HOME" == /* && -f tests/mac.py ]] || exit 1
case "${1:-standard}" in standard|manual|upgrade|ha|all) ;; *) echo 'Profil inconnu' >&2; exit 1 ;; esac
command -v python3 >/dev/null || { echo "Python 3.9+ requis pour le pilote PTY." >&2; exit 1; }
python3 -B -c 'import sys; sys.exit(sys.version_info < (3,9))'
for path in "$HOME"/.cka-lab/*/{auto,watch.sock,last-stop}; do
    if [[ -e "$path" || -L "$path" ]]; then
        dir=${path%/*}
        echo "Suivi actif ou incident dans $path. Vérifier avec cka --profile ${dir##*/} status, puis cka --profile ${dir##*/} stop." >&2
        exit 1
    fi
done
trial=$(mktemp -d "$HOME/.ce.XXXXXXXX")
printf 'Essai jetable isolé dans %s\n' "$trial"
printf 'cka-e2e\n' >"$trial/.trial"
HOME="$trial" bash install.sh
python3 -B tests/mac.py "$trial" "${1:-standard}"
