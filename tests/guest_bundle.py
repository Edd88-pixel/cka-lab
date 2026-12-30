"""Contrôle du flux tar réellement envoyé au guest par le profil manual."""
import base64
import hashlib
from pathlib import Path
import sys
import tarfile
from terminal import require

NODES = ["base", "cp1", "worker1", "worker2", "worker3", "worker4"]


def sha(stream):
    h = hashlib.sha256()
    for block in iter(lambda: stream.read(1024*1024), b""):
        h.update(block)
    return h.hexdigest()


def entries(assets, role):
    manifest = (assets / "downloads.lock").read_text().splitlines()
    locks = {line.split()[0]: line.split()[1] for line in manifest}
    common = ["helm-linux-arm.tgz", "kustomize-linux-arm.tgz", "yq"]
    wanted = {f: locks[f] for f in common}
    packages = ["kubectl"]
    local = ["node.sh"]
    if role == "kube":
        packages += ["cri-tools", "kubernetes-cni", "kubeadm", "kubelet", "containerd.io"]
        local += ["images.sh", "core.lock"]
    for p in packages:
        wanted["debs/"+p+".deb"] = locks[p+".deb"]
    for f in local:
        with (assets/f).open("rb") as stream:
            wanted[f] = sha(stream)
    return wanted


def check_bundle(assets, role):
    wanted = entries(assets, role)
    with tarfile.open(fileobj=sys.stdin.buffer, mode="r|") as archive:
        for entry in archive:
            require(entry.isfile() and entry.name in wanted, "fichier inattendu ou dupliqué")
            with archive.extractfile(entry) as data:
                require(sha(data) == wanted.pop(entry.name), "empreinte incorrecte")
    require(not wanted, "archive incomplète")


def guest(assets, root, args):
    n = args[2]
    node = root / n
    require(n in NODES and (node / "status").read_text() == "Running", "VM absente ou arrêtée")
    require(args[3:5] == ["sudo", "-n"], "sudo sans interaction requis")
    cmd = args[5:]
    if cmd[0] == "ip":
        print('[{"addr_info":[{"local":"192.168.104.%d"}]}]' % (NODES.index(n)+21))
    elif cmd[0] == "cat" and cmd[1].endswith(".pub"):
        require((node / "prepared").exists(), "préparation absente")
        print("ssh-ed25519", base64.b64encode(("double-"+n).encode()).decode())
    elif cmd[:2] == ["bash", "-c"] and cmd[3] == "install":
        role = "host" if n == "base" else "kube"
        require(cmd[4:] == [n, role, "manual"], "rôle ou version inattendus")
        require("flock" in cmd[2], "verrou invité absent")
        check_bundle(assets, role)
        (node / "prepared").touch()
    elif cmd[:2] == ["bash", "-c"] and cmd[3] == "access":
        require(cmd[4] == n, "cible d'accès incorrecte")
        require(cmd[2] == (assets / "access.sh").read_text(), "script SSH non conforme")
        hosts = sys.stdin.read()
        require("base 192.168.104.21" in hosts and n+" 192.168.104." in hosts, "résolution locale absente")
    elif cmd[0] == "sudo" and "ssh" in cmd:
        require(n == "base" and "StrictHostKeyChecking=yes" in cmd and cmd[-2] in NODES, "clé d'hôte non contrôlée")
    else:
        sys.exit("commande guest non attendue")


if __name__ == "__main__":
    guest(Path(sys.argv[1]), Path(sys.argv[2]), sys.argv[3:])
