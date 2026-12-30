"""Réservé à un HOME temporaire explicitement fourni."""
import hashlib
import json
import os
from pathlib import Path
import shutil
import sys

if sys.platform != "linux":
    sys.exit("Ces tests à doubles de commandes sont réservés à Linux. Voir VERIFICATION.md.")


def seed(home, real=False, profile="manual"):
    home = Path(home).resolve()
    base = home / ".cka-lab"
    base.mkdir(mode=0o700)
    (base / ".owner").write_text("cka-lab/v1\n")
    (base / "current").write_text(profile)
    root = base / profile
    root.mkdir(mode=0o700)
    lima = root / "lima"
    lima.mkdir(mode=0o700)
    names = ["base", "cp1", "worker1", "worker2"]
    state = dict(ID="a"*32, VMs={}, Plan=names, Off={}, Ready=True)
    for i, name in enumerate(names):
        vm = lima / name
        vm.mkdir()
        (vm / "lima.yaml").write_text(name)
        (vm / "vz-identifier").write_text(name)
        (vm / "status").write_text("Stopped")
        (vm / "disk").write_text("témoin")
        digest = hashlib.sha256(name.encode()).hexdigest()
        state["VMs"][name] = dict(Dir=vm.stat().st_ino, Disk=(vm / "disk").stat().st_ino,
                                  YAML=digest, VZ=digest, IP="192.168.104."+str(i+10),
                                  Prepared=True, Joined=True)
    (root / "state.json").write_text(json.dumps(state))
    (root / "config").write_text('{"apiVersion":"v1","kind":"Config","current-context":"attente-kubeadm"}')
    (root / "config").chmod(0o600)
    return root, environment(home, real)


def environment(home, real):
    tools = home / "tools-test"
    tools.mkdir()
    fake = tools / "limactl"
    shutil.copyfile(Path(__file__).with_name("fake_lima.py"), fake)
    fake.chmod(0o700)
    for tool, version in [("helm", "v4.3.3"), ("kustomize", "v5.8.3")]:
        path = tools / tool
        path.write_text("#!/bin/sh\necho "+version+"\n")
        path.chmod(0o700)
    if not real:
        shutil.copyfile(Path(__file__).with_name("streams.sh"), tools / "kubectl")
        (tools / "kubectl").chmod(0o700)
    return dict(os.environ, PATH=str(tools)+":"+os.environ["PATH"], HOME=str(home),
                      TERM="xterm-256color", LANG="C.UTF-8", INPUTRC="/dev/null")
