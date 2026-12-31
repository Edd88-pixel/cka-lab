#!/usr/bin/env bash
set -euo pipefail
umask 077
cd "$(dirname "$0")"
dir="$HOME/.ssh"
key="$dir/cka_remote"
hosts="$dir/cka_remote_hosts"
config="$dir/config"
fail() { echo "$1" >&2; exit 1; }

for tool in ssh ssh-keygen; do
  command -v "$tool" >/dev/null || fail "OpenSSH required ($tool missing)."
done
mkdir -p "$dir"
if [[ -f "$config" ]]; then
  ssh -G -F "$config" cka >/dev/null
  if grep -Eiq '^[[:space:]]*Host[[:space:]=]+([^#]*[[:space:]])?cka([[:space:]]|$)' "$config"; then
    fail "Host cka already exists. Try ssh cka or review $config."
  fi
fi

read -r -p 'Paste the connection line from approve.sh: ' line
pattern='^([a-z_][a-z0-9_-]*)@([A-Za-z0-9][A-Za-z0-9.-]*) (ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI[A-Za-z0-9+/]{43})$'
[[ "$line" =~ $pattern ]] || fail 'Invalid connection line.'
user=${BASH_REMATCH[1]}
host=${BASH_REMATCH[2]}
pin="cka-remote ${BASH_REMATCH[3]}"
if [[ -e "$hosts" ]]; then
  [[ "$(cat "$hosts")" == "$pin" ]] || fail 'Different server key. No changes made.'
else
  printf '%s\n' "$pin" > "$hosts"
fi

if [[ ! -e "$key" && ! -e "$key.pub" ]]; then
  echo 'Choose a passphrase for this device.'
  ssh-keygen -q -t ed25519 -f "$key" -C cka-device
fi
[[ -f "$key" && -f "$key.pub" ]] || fail 'Incomplete key pair. Refusing to overwrite.'
ssh-keygen -lf "$key.pub"
echo 'Copy only the following public key to approve.sh on the trusted computer.'
awk '{print $1, $2}' "$key.pub"
read -r -p 'Press Enter after approval. ' _

# Test the dedicated identity and pinned host before adding the alias.
ssh -F none -i "$key" -o IdentitiesOnly=yes -o IdentityAgent=none \
  -o HostKeyAlias=cka-remote -o "UserKnownHostsFile=\"$hosts\"" \
  -o StrictHostKeyChecking=yes -o ConnectTimeout=10 "$user@$host" kubectl get nodes
block=$(sed -e "s/REMOTE_USER/$user/" -e "s/REMOTE_HOST/$host/" cka.conf.example)
printf '\n%s\n' "$block" >> "$config"
echo 'Checking the installed alias. If this fails, review earlier Host or Include settings.'
settings=$(ssh -G -F "$config" cka)
for option in "hostname $host" "user $user" 'port 22' 'hostkeyalias cka-remote' 'stricthostkeychecking true'; do
  grep -Fxiq "$option" <<< "$settings" || fail "Conflicting SSH option ($option)."
done
ssh -o ConnectTimeout=10 cka kubectl get nodes
echo 'Connected. Run ssh cka to open your lab.'
