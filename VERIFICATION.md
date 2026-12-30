# Versions and verification

[Installation](README.md#install) • [Operations guide](PROFILES.md)

## Component sources

This snapshot uses Kubernetes 1.37.4. Check the [certification FAQ](https://docs.linuxfoundation.org/tc-docs/certification/faq-cka-ckad-cks) and [Kubernetes releases](https://kubernetes.io/releases/) for your target version. The CLI does not automatically track exam changes.

| Component | Lab version | Source |
| --- | --- | --- |
| Compiler | Go 1.27.1 reference build, standard library | [Go](https://go.dev/dl/) |
| Virtualization | Lima 2.2.1, VZ, private user-v2 network | [Lima](https://github.com/lima-vm/lima/releases/tag/v2.2.1), [networking](https://lima-vm.io/docs/config/network/user-v2/) |
| Guest OS | Ubuntu 24.04 ARM64, December 13, 2026 image | [Canonical](https://cloud-images.ubuntu.com/releases/noble/release-20261213/) |
| Cluster | kubeadm, kubelet and kubectl 1.37.4 or 1.36.8 for upgrade, CNI 1.9.1 | [Kubernetes](https://kubernetes.io/docs/setup/production-environment/tools/kubeadm/install-kubeadm/) |
| Runtime | containerd.io 2.2.6 with systemd cgroups and CRI, crictl 1.37.0 or 1.36.0 | [Docker packages](https://download.docker.com/linux/ubuntu/), [cri-tools](https://github.com/kubernetes-sigs/cri-tools) |
| Networking | Calico 3.33.1 and MetalLB 0.16.2 | [Calico](https://docs.tigera.io/calico/latest/getting-started/kubernetes/requirements), [MetalLB](https://metallb.io/installation/) |
| Storage and metrics | Local Path Provisioner 0.0.39 and Metrics Server 0.9.2 | [Rancher](https://github.com/rancher/local-path-provisioner), [Metrics Server](https://github.com/kubernetes-sigs/metrics-server) |
| HTTP | Gateway API standard 1.7.1 and Traefik 3.8.3 via chart 43.4.0 | [Gateway API](https://github.com/kubernetes-sigs/gateway-api), [Traefik](https://github.com/traefik/traefik-helm-chart) |
| Clients | Helm 4.3.3, Kustomize 5.8.3 and Linux yq 4.55.1 | [Helm](https://helm.sh/), [Kustomize](https://github.com/kubernetes-sigs/kustomize), [yq](https://github.com/mikefarah/yq) |

The CLI accepts native Lima 2.2.1, kubectl 1.36.x or 1.37.x, Helm 4.x and Kustomize 5.x. See the [version skew policy](https://kubernetes.io/releases/version-skew-policy/). Missing tools can be installed privately in `~/.cka-lab/bin` on compatible hosts. Private binaries take priority on subsequent starts. The official fallback Lima archive requires macOS 26 or later. Check with `sw_vers -productVersion`. The lab installs neither Homebrew nor Docker.

- [downloads.lock](assets/downloads.lock) pairs each download with an HTTPS URL and SHA-256 digest. Cache reads repeat verification. The CLI extracts named tool archive members individually.
- [lima.yaml](assets/lima.yaml) pins the Ubuntu image and digest. Lima verifies the image after the CLI renders the template.
- [core.lock](assets/core.lock) lists OCI index and ARM64 manifest digests by Kubernetes version. The final column uses `all` for shared references. [images.sh](assets/images.sh) checks containerd's k8s.io inventory against either digest, including imports with empty CRI repoDigests.
- [images.lock](assets/images.lock) and [traefik.yaml](assets/traefik.yaml) pin add-on images. Ubuntu utility packages and dependencies, including HAProxy, come from signed Noble repositories at creation time. Patch versions can change. Workloads you deploy have their own image policies.

## Local checks

From the repository root, run the following checks. Ordinary Go tests do not contact a cluster. The race detector may require a C compiler.

```bash
go test -count=1 ./...
go vet ./...
go test -race -count=1 ./...
for f in install.sh e2e.sh assets/*.sh tests/*.sh; do bash -n "$f" || exit 1; done
zsh -n assets/zshrc
shellcheck install.sh e2e.sh assets/*.sh tests/*.sh
```

For optional checks, pass absolute paths via `CKA_VALIDATE_LIMA`, `CKA_VALIDATE_KUBEADM`, `CKA_VALIDATE_OLD` and `CKA_VALIDATE_HAPROXY` to `go test -v -count=1 ./...`. Set `CKA_ARTIFACTS` to a local mirror using the first column of downloads.lock as filenames. Set `CKA_RENDER` to a separate empty directory to inspect rendered manifests. A skipped test provides no validation.

## Linux harness

With Python 3.9+, zsh, Vim and pgrep installed, test processes, terminal handling and infrastructure failures without virtualization.

```bash
tmp=$(mktemp -d) &&
go build -trimpath -buildvcs=false -o "$tmp/cka" . &&
python3 -B tests/linux.py "$tmp/cka"
```

The harness uses temporary command doubles alongside real shells, Vim, pipes, signals and CLI processes. The doubles are excluded from the compiled binary. These tests cannot validate Apple virtualization or a live cluster.

### Offline bootstrap

With kubectl 1.36 or 1.37 on PATH and a local artifact mirror, reuse the temporary binary above. Replace the mirror path before running.

```bash
CKA_ARTIFACTS="/path/to/mirror" python3 -B tests/bootstrap.py "$tmp/cka"
```

This test pairs the real CLI with a Lima double for manual mode. It verifies packages, corrupts a disposable cache copy to exercise integrity checks, resumes creation and inspects tar entries. It tests adding, rebuilding and removing a worker, then stopping, resetting and destroying the profile while preserving an external YAML file. It runs no ARM64 packages or Kubernetes API server.

## Apple Silicon end-to-end tests

**Use a disposable environment.** Close personal lab sessions, verify shutdown and check free space. Active watchers and unresolved stop incidents block the test. Inspect the affected profile with `cka --profile NAME status` and then `cka --profile NAME stop`.

The harness builds its own CLI under `~/.ce.XXXXXXXX` and stores test keys and profiles there. It creates, disrupts, repairs and deletes real VMs. Budget time, disk and bandwidth accordingly. With Python 3.9+ and the installation prerequisites, choose one command.

```bash
bash e2e.sh standard
bash e2e.sh manual
bash e2e.sh upgrade
bash e2e.sh ha
bash e2e.sh all
```

The all option runs profiles sequentially. These are expected checks, not a record of a particular run.

| Area | What to verify |
| --- | --- |
| All profiles | SSH, sudo, tools, manuals, context isolation, Lima state, boot time and free disk |
| Standard | Three ready nodes, taints, concurrent sessions, Vim, apply, edit, Nginx scaling, local HTTP, logs, exec and interrupts |
| Networking | Cross-worker traffic, DNS, ClusterIP, NetworkPolicy denial and recovery, NodePort, LoadBalancer, Ingress and HTTPRoute |
| Operations | Metrics, RBAC, drain, kubelet failure, logs, recovery and worker membership |
| Persistence | PVC marker after pod replacement and full stop, deployment recovery, marker removal after reset, intact local YAML and disk cleanup |
| Manual | No initial cluster, containerd running, kubeadm initialization and access import |
| Upgrade | Rolling upgrade from 1.36.8 to 1.37.4 and return to Ready |
| HA | Loss of lb1 and then cp1, alternate access for reads and writes with quorum, restart |

Compare timings, disk changes, ports and personal configuration before and after testing. Process RSS may omit virtualization memory. Check VM memory and pressure in Activity Monitor before creation, under load and after shutdown. Docker checks only inspect a local daemon when available.

### Recover a failed test

Keep the first diagnostic private. The harness preserves the trial directory on failure. Never share that directory or its configuration files. Replace the path and profile below with those printed by the harness. Do not run destroy from your ordinary environment.

```bash
trial="$HOME/.ce.XXXXXXXX"
profile="standard"
test -d "$trial" && test ! -L "$trial" &&
test "$(cat "$trial/.trial")" = cka-e2e &&
HOME="$trial" "$trial/.local/bin/cka" --profile "$profile" status
```

After checking the marker, profile and paths, use the same prefix `HOME="$trial" "$trial/.local/bin/cka" --profile "$profile"` with stop and then destroy. Confirm explicitly. Verify VM removal before deleting only the matching trial directory. Successful runs verify cleanup before removing their directory.
