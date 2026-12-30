#!/bin/bash
# Exécuter avant kubeadm, sur un nœud du lab. Les tags restent ceux de kubeadm.
set -euo pipefail
version=$1
node=$2
case "$version" in v1.36.8|v1.37.4) ;; *) echo 'Version non référencée' >&2; exit 1 ;; esac
here=$(dirname "$0")
list=$(kubeadm config images list --kubernetes-version "$version")
# kubeadm doit annoncer une fois chaque composant, avant de filtrer les workers.
expected=$(awk -v version="$version" '$4==version || $4=="all" {print $1}' "$here/core.lock" | LC_ALL=C sort)
reported=$(LC_ALL=C sort <<<"$list")
if [[ -z "$expected" || "$reported" != "$expected" ]]; then
    echo 'Inventaire des images kubeadm incomplet ou inattendu' >&2
    exit 1
fi
while read -r image; do
    if [[ "$node" == worker* ]]; then
        case "$image" in */pause:*|*/kube-proxy:*|*/coredns:*) ;; *) continue ;; esac
    fi
    read -r ref index arm < <(awk -v key="$image" '$1==key {print $1,$2,$3}' "$here/core.lock")
    [[ "$image" == "$ref" && -n "$arm" && -n "$index" ]] || exit 1
    if ! crictl inspecti "$image" >/dev/null 2>&1; then
        crictl pull "$image"
    fi
    # Les imports OCI ne remplissent pas systématiquement repoDigests côté CRI.
    # Vérifier le manifeste ou l'index réellement associé au tag dans containerd.
    actual=$(ctr -n k8s.io images list | awk -v key="$image" '$1==key {print $3}')
    if [[ "$actual" != "$index" && "$actual" != "$arm" ]]; then
        printf 'Empreinte OCI non reconnue pour %s\n' "$image" >&2
        exit 1
    fi
done <<<"$list"
