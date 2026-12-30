#!/bin/bash
set -euo pipefail
node=$1
role=$2
profile=$3
export DEBIAN_FRONTEND=noninteractive
cd /opt/cka
if [[ -f prepared ]]; then exit 0; fi
test "$(dpkg --print-architecture)" = arm64
grep -q '^VERSION_ID="24.04"' /etc/os-release
hostnamectl set-hostname "$node"
# La première initialisation a déjà créé des clés SSH propres à cette VM.
printf 'preserve_hostname: true\nmanage_etc_hosts: false\nssh_deletekeys: false\n' >/etc/cloud/cloud.cfg.d/99-cka.cfg
printf '127.0.1.1 %s\n' "$node" >> /etc/hosts

# Les sources APT Ubuntu restent authentifiées. Les .deb locaux ont été épinglés sur le Mac.
# Limiter cet approvisionnement aux dépôts officiels signés de Noble.
cat > /opt/cka/ubuntu.list <<'APT'
deb [arch=arm64 signed-by=/usr/share/keyrings/ubuntu-archive-keyring.gpg] https://ports.ubuntu.com/ubuntu-ports noble main universe
deb [arch=arm64 signed-by=/usr/share/keyrings/ubuntu-archive-keyring.gpg] https://ports.ubuntu.com/ubuntu-ports noble-updates main universe
deb [arch=arm64 signed-by=/usr/share/keyrings/ubuntu-archive-keyring.gpg] https://ports.ubuntu.com/ubuntu-ports noble-security main universe
APT
apt=(apt-get -o Dir::Etc::sourcelist=/opt/cka/ubuntu.list -o Dir::Etc::sourceparts=- -o Acquire::Retries=3 -o DPkg::Lock::Timeout=180)
"${apt[@]}" update --error-on=any
packages=(bash-completion curl wget man-db manpages vim ca-certificates openssl jq dnsutils
          iputils-ping netcat-openbsd iproute2 openssh-client less)
if [[ "$role" = kube ]]; then
    packages+=(conntrack socat iptables ebtables ethtool)
fi
if [[ "$profile" = ha ]]; then packages+=(haproxy); fi
"${apt[@]}" install -y --no-install-recommends "${packages[@]}" ./debs/*.deb
install -m 0755 yq /usr/local/bin/yq
tar --no-same-owner -xzf helm-linux-arm.tgz -C /usr/local/bin --strip-components=1 linux-arm64/helm
tar --no-same-owner -xzf kustomize-linux-arm.tgz -C /usr/local/bin kustomize
chmod 0755 /usr/local/bin/{helm,kustomize}
mkdir -p /etc/bash_completion.d
kubectl completion bash >/etc/bash_completion.d/kubectl
cat >/etc/cka.bash <<'BASH'
alias k=kubectl
export EDITOR=vim KUBE_EDITOR=vim VISUAL=vim
if ! declare -F _init_completion >/dev/null; then source /usr/share/bash-completion/bash_completion; fi
source /etc/bash_completion.d/kubectl
complete -o default -F __start_kubectl k
BASH
for rc in /home/cka/.bashrc /root/.bashrc; do
    if ! grep -q 'source /etc/cka.bash' "$rc"; then echo 'source /etc/cka.bash' >> "$rc"; fi
done
if [[ "$node" = base && ! -e /home/cka/.ssh/id_ed25519 ]]; then
    sudo -u cka ssh-keygen -q -t ed25519 -N '' -f /home/cka/.ssh/id_ed25519
fi
if [[ "$role" = kube ]]; then
    swapoff -a
    sed -i '/^[^#].*[[:space:]]swap[[:space:]]/s/^/#/' /etc/fstab
    printf 'overlay\nbr_netfilter\nvxlan\n' >/etc/modules-load.d/cka.conf
    for module in overlay br_netfilter vxlan; do modprobe "$module"; done
    cat >/etc/sysctl.d/99-cka.conf <<'SYS'
net.bridge.bridge-nf-call-iptables=1
net.bridge.bridge-nf-call-ip6tables=1
net.ipv4.ip_forward=1
SYS
    sysctl -p /etc/sysctl.d/99-cka.conf
    mkdir -p /etc/containerd
    cat >/etc/containerd/config.toml <<'TOML'
version = 3
[plugins."io.containerd.cri.v1.images".pinned_images]
  sandbox = "registry.k8s.io/pause:3.10.2"
[plugins."io.containerd.cri.v1.runtime".containerd.runtimes.runc]
  runtime_type = "io.containerd.runc.v2"
[plugins."io.containerd.cri.v1.runtime".containerd.runtimes.runc.options]
  SystemdCgroup = true
TOML
    # Les scopes du runtime désactivent les dépendances d'arrêt par défaut.
    # Les arrêter avant la phase finale de systemd et la limite de 30 s de VZ.
    install -d -m 0755 /etc/systemd/system/cri-containerd-.scope.d
    cat >/etc/systemd/system/cri-containerd-.scope.d/50-cka-vz.conf <<'SCOPE'
[Unit]
Conflicts=shutdown.target
Before=shutdown.target
[Scope]
TimeoutStopSec=12s
SCOPE
    systemctl daemon-reload
    systemctl enable containerd kubelet
    systemctl restart containerd
    echo 'runtime-endpoint: unix:///run/containerd/containerd.sock' >/etc/crictl.yaml
    crictl info >/dev/null
    if [[ "$profile" != manual ]]; then
        version=v1.37.4
        if [[ "$profile" = upgrade ]]; then version=v1.36.8; fi
        bash /opt/cka/images.sh "$version" "$node"
    fi
fi
if [[ "$profile" = ha ]]; then
    install -m 0644 haproxy.cfg /etc/haproxy/haproxy.cfg
    haproxy -c -f /etc/haproxy/haproxy.cfg
    systemctl enable haproxy
    systemctl restart haproxy
fi
touch prepared
