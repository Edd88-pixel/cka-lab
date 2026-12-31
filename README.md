# CKA Lab

Practice on a local cluster or reconnect to an existing Kubernetes lab from another computer.

| Mode | Client | Start here |
| --- | --- | --- |
| Local | Apple Silicon Mac | [Install the CLI](#install), then run `cka start` |
| Remote | Windows, Linux or macOS | [Enroll the device](remote-access/README.md), then run `ssh cka` |

## Remote access

Use one lab across devices. An authorized computer approves each new SSH key. The installer verifies access with `kubectl get nodes` and sets up the `cka` SSH alias. The server runs the cluster and keeps your work when you disconnect.

Remote mode requires a running Linux host with SSH and a working Kubernetes context. It does not provision the server. Skip the local installation and follow the [remote setup guide](remote-access/README.md).

## Local lab on Apple Silicon

Practice Kubernetes administration on a Mac with a cluster you can break, repair and resume. The `cka` CLI runs Ubuntu ARM64 virtual machines through Lima and Apple's Virtualization.framework. Each node has its own kernel, systemd, kubelet and containerd.

Start with a working cluster, or build one yourself with kubeadm. You can SSH into a worker, stop its kubelet, watch the node leave `Ready`, then diagnose the failure from the system journal.

[Installation](#install) • [First exercise](#diagnose-a-failed-worker) • [Operations guide](PROFILES.md) • [Versions and tests](VERIFICATION.md)

## Choose a local profile

| Command | What you can practice | VMs | RAM |
| --- | --- | ---: | ---: |
| `cka start standard` | Run workloads, troubleshoot networking and recover nodes on Kubernetes 1.37.4 | 4 | 10 GiB |
| `cka start manual` | Initialize the control plane, install a CNI and join workers yourself | 4 | 10 GiB |
| `cka start upgrade` | Upgrade from 1.36.8 to 1.37.4 one node at a time | 4 | 10 GiB |
| `cka start ha` | Fail over between three API servers and maintain stacked etcd quorum | 7 | 16 GiB |

The standard profile gives you three Kubernetes nodes and a separate Linux workstation.

```text
Mac   cka start → zsh with a dedicated kubeconfig
       │
       ├── base      Linux workstation with SSH access to the nodes
       ├── cp1       kube-apiserver, scheduler, controller manager, etcd
       ├── worker1   kubelet, containerd
       └── worker2   kubelet, containerd
```

The preconfigured clusters include Calico, CoreDNS, MetalLB, Traefik, Gateway API, Metrics Server and local persistent storage. The [network guide](PROFILES.md#networking-and-storage) explains how to reach services from the Mac and from inside the lab.

## Install

Use a native ARM64 terminal on an Apple Silicon Mac with Git, Go 1.26 or 1.27, zsh, Vim and SSH. The lab targets Macs with 32 GiB of memory. Allow several GB of downloads on first start. Each VM has two virtual CPUs and a sparse 30 GiB disk.

**Check your macOS version first.** VZ requires macOS 13 or later. On macOS versions before 26, put a compatible native Lima 2.2.1 installation with the `vz` driver on your PATH. The bundled download option for Lima requires macOS 26 or later.

```bash
git clone https://github.com/Edd88-pixel/cka-lab.git &&
cd cka-lab &&
bash install.sh &&
export PATH="$HOME/.local/bin:$PATH" &&
cka --version
```

Run without sudo or Rosetta. The installer runs the Go tests and builds the CLI locally with Go network access disabled. It refuses to overwrite an existing `~/.local/bin/cka`. It creates no VMs and leaves shell startup files alone. Repeat the PATH export in new terminals if needed. CLI prompts and diagnostics are in French.

## Diagnose a failed worker

Use a disposable standard profile with no important workloads. From your project directory, run `cka start standard`. Wait for the `[cka] %` prompt. The first start provisions the machines. Later starts reuse their disks.

**1. Establish a baseline.** Check that the context is `cka` and all three nodes are Ready before continuing.

```bash
kubectl config current-context
kubectl get nodes -o wide
kubectl create deployment web --image=nginx:alpine --replicas=3
kubectl rollout status deployment/web
kubectl get pods -o wide
```

**2. Interrupt the kubelet.** From a second Mac terminal run `cka ssh worker1`. Inside that VM, run the following command. Keep the SSH session open.

```bash
sudo systemctl stop kubelet
```

Back in the lab shell, run `kubectl get nodes -w`. Wait for the control plane to report `worker1` as `NotReady`. Press Ctrl+C and inspect `kubectl describe node worker1`. Which conditions changed? Compare them with the service state inside the worker.

**3. Repair the node.** In the worker's SSH session, run these commands.

```bash
sudo systemctl status kubelet --no-pager
sudo journalctl -u kubelet -n 30 --no-pager
sudo systemctl start kubelet
exit
```

**4. Verify recovery.** In the lab shell, check readiness and the deployment before removing the exercise.

```bash
kubectl wait --for=condition=Ready node/worker1 --timeout=180s
kubectl get pods -o wide
kubectl rollout status deployment/web
kubectl delete deployment web
exit
```

When the last managed session closes, the lab waits five seconds before shutting down the VMs. Reopen with `cka start` to resume. Run `cka status` from macOS to check progress.

## How the CLI works

- **Provisioning.** [VM creation](vm.go) and [kubeadm configuration](kubeadm.go) live in Go. The CLI checks downloaded artifacts against [SHA-256 pins](assets/downloads.lock).
- **Session isolation.** Each profile has its own Lima inventory, credentials and [session configuration](session_config.go). The lab does not mount your home directory in the VMs. Commands in the Mac shell still run with your user privileges.
- **Recovery.** [Node identity checks](node_identity.go) help prevent deleting a replacement worker with a reused name. The [session watcher](watch.go) coordinates shutdown across terminals.

**Keep `~/.cka-lab` private.** It contains keys, admin credentials and shell history. Use `cka stop` to preserve your work. Both `reset` and `destroy` erase VM disks. Read the [lifecycle guide](PROFILES.md#stop-reset-or-remove-a-lab) before using either command.

## Development

The CLI uses the Go standard library. These checks need neither a running cluster nor a cloud account.

```bash
go test -count=1 ./...
go vet ./...
go test -race -count=1 ./...
```

See [verification](VERIFICATION.md) for the Linux test harness, artifact checks and optional end-to-end tests on real Apple Silicon VMs.

## License

CKA Lab is available under the [MIT License](LICENSE). Third-party tools and images retain their own licenses.
