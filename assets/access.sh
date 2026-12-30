#!/bin/bash
set -euo pipefail
# Mise à jour bornée aux entrées réservées aux VM du lab.
node=$1
shift
sed -i -E '/ # cka-(base|lb1|cp[123]|worker[1-4]|api\.cka\.internal)$/d' /etc/hosts
while read -r name ip type key; do
    if [[ "$ip" != - ]]; then
        printf '%s %s # cka-%s\n' "$ip" "$name" "$name" >> /etc/hosts
    fi
    if [[ "$node" = base ]]; then
        known=/home/cka/.ssh/known_hosts
        touch "$known"
        chown cka: "$known"
        sed -i "/^$name /d" "$known"
        if [[ "$type" = ssh-ed25519 ]]; then printf '%s %s %s\n' "$name" "$type" "$key" >> "$known"; fi
    fi
done
if [[ "$node" != base ]]; then
    authorized=/home/cka/.ssh/authorized_keys
    if ! grep -Fq "$1" "$authorized"; then printf '\n%s cka-base\n' "$1" >>"$authorized"; fi
fi
