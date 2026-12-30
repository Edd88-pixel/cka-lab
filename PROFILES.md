# Operating the lab

[Quick start](README.md) • [Versions and verification](VERIFICATION.md)

## Profiles and sessions

`cka start` resumes the last profile, initially `standard`. Use `cka start manual` or prefix any management command with `cka --profile NAME` to select one explicitly. Check `cka status` before changing anything. Profiles can coexist on disk. To switch, close all sessions and wait for every VM to reach `Stopped`, or run `cka --profile NAME stop`.

| Profile | Machines | Memory allocation |
| --- | --- | --- |
| standard, manual, upgrade | base, cp1, worker1, worker2 | 4 GiB for cp1, 2 GiB each for base and the workers |
| ha | base, lb1, cp1, cp2, cp3, worker1, worker2 | 3 GiB per control plane, 1 GiB for lb1, 2 GiB each for base and the workers |

Each VM has two vCPUs and a sparse 30 GiB disk. Actual memory and disk usage depend on your workload.

### Work from the Mac

Start the lab in the directory where you keep manifests. The `[cka] %` shell keeps your current directory, pipes, redirection and job control. Use `k` for kubectl, tab completion, Helm, Kustomize and Vim. In Vim, press `i` to edit, then Escape and `:wq` followed by Enter to save and quit. Use `:q!` to discard edits.

Confirm `kubectl config current-context` returns `cka` before running cluster commands. The profile supplies a dedicated KUBECONFIG. On reopening, the CLI checks the session file, server and certificate authority. It rejects symlinks and mismatched targets. You can change the current namespace with `kubectl config set-context --current --namespace=my-project`. Explicit context changes and `--kubeconfig` overrides inside a session remain your responsibility.

While the [example deployment](README.md#diagnose-a-failed-worker) exists, try these commands individually.

```bash
kubectl logs -f deployment/web
kubectl exec -it deployment/web -- sh
kubectl port-forward deployment/web 8080:80
```

Use Ctrl+C to stop following logs or forwarding a port. Use `exit` to leave a container shell. While forwarding, open [localhost](http://127.0.0.1:8080). Restart port forwards after resuming the lab.

### Work from Linux

Run `cka ssh base` to enter a Bash workstation with a separate home directory and SSH key. Host keys come from Lima. Try `ssh cp1` or `ssh worker2` from base. From macOS, use `cka ssh cp1` directly. A targeted SSH session can start just that VM when the lab is idle.

Use `sudo -i` for system administration and `exit` to return. Guests include Vim, man, curl, wget, jq, yq, dig, kubectl, Helm and Kustomize. On initialization, the cka and root accounts on base and control planes receive cluster administrator access. Workers do not receive admin credentials.

### Session lifetime

Each `cka start` or `cka ssh` keeps the profile active. Ordinary terminals, direct SSH connections and status queries do not. Closing a tab counts only if the session terminates. Starting a managed session within five seconds of the last disconnect cancels shutdown. Once shutdown starts, the next session waits for it to finish.

After a full stop, the first session waits for the API, then up to 90 seconds for nodes and metrics. Persistent failures leave a diagnostic and a shell for repairs. Additional sessions, manual labs and resumes with deliberately stopped nodes skip the metrics wait. During shutdown, systemd gives container processes 12 seconds to exit so Linux has time to flush disks within Lima VZ's 30-second limit. Disks, Kubernetes objects and persistent volumes survive a normal stop. Ephemeral pod data may disappear.

## Change the node pool

In the lab shell, verify the context is `cka`. Run `cka node list` to see addresses, status and SSH commands.

```bash
cka node add worker3
kubectl get nodes -o wide
cka node restart worker3
cka node stop worker3
cka node start worker3
```

A deliberate stop persists across sessions until you run `cka node start NAME`. Stopping cp1 makes the API unavailable in single-control-plane profiles.

Add, remove and reset apply to worker1 through worker4. Keep at least one worker for service routing on preconfigured clusters. Close SSH sessions to the target and start base and cp1 before changing membership. The CLI checks Linux identity, node name and internal IP, then records the Kubernetes UID before waiting for readiness. Removal uses that UID as a precondition to protect a replacement node.

Before `cka node reset worker3` or `cka node remove worker3`, review local volumes and disruption budgets. Drain the worker with `kubectl drain worker3 --ignore-daemonsets`. Resolve any refusal before proceeding. Confirmation deletes the disk. Reset then creates a replacement with the same name. In manual mode, you handle cluster joins and Node object removal.

## Manual bootstrap

Keep `cka start manual` open so base and all three future nodes stay online. The Mac starts with a placeholder context. In `cka ssh cp1`, include the loopback SAN for local TLS forwarding.

```bash
sudo bash /opt/cka/images.sh v1.37.4 cp1
sudo kubeadm init --kubernetes-version=v1.37.4 \
  --pod-network-cidr=10.244.0.0/16 \
  --apiserver-cert-extra-sans=127.0.0.1 --skip-token-print
```

On the Mac, run `cka --profile manual config` and confirm with `config manual`. This imports cp1 credentials into the profile without changing `~/.kube/config` or overwriting existing Linux configurations. Install a CNI and [join the workers](https://kubernetes.io/docs/setup/production-environment/tools/kubeadm/create-cluster-kubeadm/). On cp1, `sudo kubeadm token create --ttl 15m --print-join-command` produces a sensitive command. Use it only inside the profile VMs. Nodes may stay NotReady until networking is installed.

## Upgrade from 1.36.8 to 1.37.4

Start with `cka start upgrade`. Review the [kubeadm upgrade procedure](https://kubernetes.io/docs/tasks/administer-cluster/kubeadm/kubeadm-upgrade/) and back up etcd if the data matters. Work through cp1, worker1 and worker2 individually.

1. On the target, run `sudo dpkg -i /opt/cka/upgrade/kubeadm.deb` and `sudo bash /opt/cka/images.sh v1.37.4 "$(hostname -s)"`.
2. On cp1, check `sudo kubeadm upgrade plan v1.37.4`, then run `sudo kubeadm upgrade apply v1.37.4`. On each worker, use `sudo kubeadm upgrade node` instead.
3. Drain the target from the lab shell and resolve any blockers. On the target, run `sudo dpkg -i /opt/cka/upgrade/*.deb`, `sudo systemctl daemon-reload` and `sudo systemctl restart kubelet`.
4. The API may go offline briefly when static pods restart. On cp1, inspect `sudo crictl ps`. Wait for `kubectl get --raw=/readyz` to return `ok` and `kubectl get pods -n kube-system -l tier=control-plane` to show four ready pods.
5. Verify Ready and version 1.37.4 with `kubectl get nodes`. Check pods and networking, then run `kubectl uncordon NAME` before moving on. Optionally update the client on base.

Restarts preserve the upgrade. New workers in this profile start on 1.36.8. Reset returns the cluster to 1.36.8. For a fresh 1.37.4 cluster, choose standard.

## High availability

Each node uses local HAProxy at `api.cka.internal:8443` to balance connections across three API servers. The Mac watcher listens on `127.0.0.1:16446` and selects a working TLS path through lb1 or base. Reconnect interrupted clients after failover.

Keep two etcd members healthy. Take only one control plane offline at a time. All VMs share one host, so this exercise covers VM failures. Keep separate backups.

## Networking and storage

- **Guests.** Lima user-v2 uses `192.168.104.0/24`. Duplicate or changed IPv4 leases halt preparation. The guests have no Mac directory mounts.
- **API.** Single control planes use `https://127.0.0.1:16443`. HA uses local ports 16444 and 16445 behind the watcher. The API certificate includes loopback. Automatic Lima port discovery is disabled.
- **Cluster.** Pods use `10.244.0.0/16`, services use `10.96.0.0/12`. Prepared clusters use Calico VXLAN with MTU 1400, CoreDNS and a NoSchedule taint on control planes.
- **Services.** MetalLB allocates `172.28.255.10` through `172.28.255.240`. From base, a route via a worker reaches these IPs through kube-proxy. Use `externalTrafficPolicy: Cluster`. Test NodePort from base or port-forward to the Mac. No physical LAN advertisement is required.
- **HTTP.** Traefik manages the `traefik` IngressClass and the HTTP Gateway named `lab` in namespace `traefik`. Include both name and namespace in HTTPRoute parentRefs for cross-namespace routes.
- **Volumes.** The default `local-path` StorageClass keeps unreplicated data on one node. Deleting the node, profile or a PVC with Delete reclaim policy can destroy it. You can install a CSI driver.
- **Metrics.** Metrics Server verifies kubelet certificates. Inspect rotation with `kubectl get csr`. Run `cka certs` to approve pending serving requests only for enrolled nodes with matching identity, IP, signature and usages.

## Recover access

Back up any session settings you need. From an ordinary Mac terminal, run these commands.

```bash
cka --profile standard status
cka --profile standard config restore
```

Confirm with `restore standard`. This replaces only the profile's config, discarding namespace and user changes. It uses a verified local copy even with VMs stopped. A modified admin.json blocks restoration. Before the first manual import, restoration recreates the placeholder context.

To reimport credentials from cp1, use `cka config` during a session with base and cp1 running, plus cp2 and cp3 for HA. If the shell cannot open, keep separate `cka ssh NAME` sessions to these machines open during import.

## Troubleshooting

| Symptom | Next check |
| --- | --- |
| Missing tool, low disk space or address conflict | Check the reported tool or prefix, `df -h "$HOME"`, `ifconfig`, `netstat -rn` and `lsof -nP -iTCP:16443`. IPv4 interface checks may miss VPN routes. |
| API port in use | Leave the existing service alone. SSH can warn and use an alternate path for Lima ports 16443–16445. HA still needs 16446. Once free, close SSH to the affected node before restarting it. |
| Download or digest rejected | Check the connection and assets/downloads.lock. Isolate only the affected cache file. Keep TLS and checksum checks enabled. |
| Interrupted creation | Resume with `cka start`. Inspect partial kubeadm state inside the VM before considering a destructive reset. |
| Interrupted worker change | Resume the reported command. Finish add to capture a missing UID before removal. Finish an interrupted remove before adding a replacement. |
| API or node down | Run `cka status`, then `cka ssh cp1`. Inspect `sudo crictl ps -a`, `sudo systemctl status kubelet containerd` and `sudo journalctl -u kubelet -n 80`. |
| Slow SSH login | In the affected VM inspect `sudo journalctl -b -u ssh -n 50`, `ps -C systemd-logind -o %cpu=` and `timeout 5s loginctl list-sessions`. If repeated PAM delays coincide with high CPU and loginctl timeouts, run `sudo systemctl restart systemd-logind` there and retest. |
| VM still active after exit | Check `cka status`, then `cka stop`. Host crashes or watcher termination can interrupt shutdown. |
| Driver error or forced stop | Inspect status and the VM's Lima ha.stderr.log. Stopped does not guarantee that writes finished. After inspection, a successful manual stop clears the diagnostic. |
| user-v2 still running | Verify VM ownership, run `cka --profile NAME ssh base`, exit and check status after shutdown. Never kill a process based only on a PID. |
| Identity or directory mismatch | Preserve the VM and its name. Check the profile inventory and restore consistent state from a private backup. |

Infrastructure commands run serially. Confirmation prompts release the lock. The watcher installs no permanent login agent or scheduled task. Status and stop remain available if the watcher cannot start.

## Stop, reset or remove a lab

From a normal Mac terminal, inspect `cka --profile standard status` first. Replace standard with your intended profile.

| Command | Result |
| --- | --- |
| `cka --profile standard stop` | Stops VMs and keeps disks. Active sessions require confirmation. |
| `cka --profile standard reset` | Deletes VMs and data, then opens a fresh lab with the same profile. |
| `cka --profile standard destroy` | Removes VMs, disks, Lima SSH credentials and cluster access files. |

**Reset and destroy are irreversible.** Close sessions, check the displayed directory and VM list, and type the exact confirmation, such as `destroy standard`. Empty input cancels. A concurrent operation, new session or automatic shutdown can invalidate confirmation. Check status again. A forced stop or driver error blocks disk removal. Inspect data before retrying. After a partial destroy, check status and resume destroy.

The private `~/.cka-lab` directory holds inventories, keys, session config, admin.json and shell history, which can contain secrets. Destroy retains history, tool preferences and caches. Each profile has its own Lima home. The Lima client shares Ubuntu downloads through `~/.cka-lab/lima-client`. APFS snapshots and concurrent writes can affect reported disk savings.

To uninstall, check and destroy only unwanted profiles. Verify VM removal before running `rm -i "$HOME/.local/bin/cka"`. Inspect residual lab data before deleting anything. Keep personal manifests and shared directories.
