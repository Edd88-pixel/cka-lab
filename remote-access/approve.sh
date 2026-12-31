#!/usr/bin/env bash
# Run on a trusted computer where ssh cka already works.
set -euo pipefail

host=$(ssh -G cka | awk '$1 == "hostname" {print $2}')
account=$(ssh -n cka 'id -un')
server_key=$(ssh -n cka 'cat /etc/ssh/ssh_host_ed25519_key.pub' | awk '{print $1, $2}')
printf 'Give this private connection line to the new device:\n%s@%s %s\n' "$account" "$host" "$server_key"

read -r -p 'Paste the new device public key: ' key
pattern='^ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI[A-Za-z0-9+/]{43}$'
if [[ ! "$key" =~ $pattern ]]; then
  echo 'Expected one Ed25519 public key without a comment.' >&2
  exit 1
fi
printf '%s\n' "$key" | ssh-keygen -lf -
read -r -p 'Compare SHA256 on both devices. Type yes to grant this account access: ' answer
[[ "$answer" == yes ]] || { echo 'Cancelled.'; exit 1; }

printf '%s\n' "$key" | ssh cka '
  set -eu
  read -r key
  file="$HOME/.ssh/authorized_keys"
  test -f "$file" && test -r "$file" || exit 1
  exec 9>>"$file"
  flock -x 9
  count=$(awk -v key="$key" '"'"'{for(i=1;i<NF;i++) if ($i " " $(i+1)==key) n++} END {print n+0}'"'"' "$file")
  if [ "$count" -gt 0 ]; then
    echo "Key already present. Existing restrictions preserved."
  else
    printf "\n%s cka-device\n" "$key" >&9
    echo "Device approved."
  fi'
