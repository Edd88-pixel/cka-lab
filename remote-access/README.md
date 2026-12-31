# Remote access

Use `ssh cka` to reach an existing Linux practice environment. The client only needs OpenSSH (`ssh` and `ssh-keygen`) and Bash or PowerShell 5.1+. No local Kubernetes installation is required.

## Before you start

On a trusted Mac or Linux computer, verify that `ssh cka kubectl get nodes` lists the intended cluster. The alias must connect directly on port 22. The server must have an Ed25519 host key, a readable `/etc/ssh/ssh_host_ed25519_key.pub`, `flock`, and a writable `~/.ssh/authorized_keys` for the lab account. Bootstrap the first trusted account separately.

Every approved device gets the same shell and Kubernetes permissions as this account. Only authorize your own trusted devices. Keep the connection line private. Never send a private key.

On both computers, open the extracted repository ZIP or clone the repository and enter the directory.

```sh
git clone https://github.com/Edd88-pixel/cka-lab.git
cd cka-lab/remote-access
```

## Connect a new device

1. On the **trusted computer**, run `bash approve.sh`. Send the displayed connection line to the new device over a trusted channel. Leave this terminal open.
2. On the **new device**, run the command below for your platform. Paste the connection line and choose a passphrase when prompted.

   | Platform | Command |
   | --- | --- |
   | Windows PowerShell | `.\install-cka.ps1` |
   | macOS or Linux | `bash install-cka.sh` |

3. Copy the new device's single `ssh-ed25519` public key line into the waiting terminal on the trusted computer. Compare the SHA256 fingerprints on both screens. Type `yes` only if they match.
4. Press Enter on the new device. The installer checks the server key and lists nodes before adding the alias. It then tests the alias. You may need to enter the passphrase twice.

From any directory on the new device, run `ssh cka`. In the remote shell, try the following commands.

```sh
kubectl get nodes -o wide
kubectl get pods -A
exit
```

If the server already defines node aliases, use commands such as `ssh cp1` or `ssh worker1` inside the remote shell. The local CLI's start, stop and destroy commands only manage local VMs.

## Troubleshooting and removal

- The installer keeps the device key (`cka_remote` and `cka_remote.pub`), pinned server key (`cka_remote_hosts`) and SSH `config` under your user's `.ssh` directory. The repository contains a template only.
- If approval was interrupted before the alias was added, rerun the installer. It reuses the key pair. If the server key differs, confirm the change independently before replacing any pin.
- If `Host cka` already exists, check `ssh -G cka`. Review any earlier wildcard or included settings that affect this alias. If the final check fails after installation, the new block remains available for inspection.
- To revoke a device, identify its public key by fingerprint with `ssh-keygen -lf ~/.ssh/authorized_keys` on the server. Remove only the matching line from that file. This blocks new logins. Close existing sessions separately.
