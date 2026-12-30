#!/usr/bin/env python3
"""Double limité au cycle de vie Linux, sans appeler Lima."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import time

def require(condition, message):
    if not condition:
        sys.exit(message)


root = Path(os.environ["LIMA_HOME"])
require(root.parent.parent.name == ".cka-lab", "LIMA_HOME hors essai")
require(Path.home() == root.parent.parent / "lima-client", "HOME partagé indésirable")
require(Path.cwd() == root.parent / "home", "dossier incorrect")
args = sys.argv[1:]
if args[0] == "--tty=false":
    args.pop(0)
op = args[0]
if op == "--version":
    print("limactl version 2.2.1")
    sys.exit()
if op == "list":
    for vm in sorted(root.iterdir()):
        if (vm / "status").exists():
            print(json.dumps(dict(name=vm.name, dir=str(vm), status=(vm / "status").read_text())))
    sys.exit()
node = args[1].split("=")[1] if op == "create" else args[-1]
vm = root / node
with (root.parent / "calls").open("a") as f:
    f.write(op+" "+node+"\n")
if (root.parent / ("fail-"+op+"-"+node)).exists():
    sys.exit("panne volontaire")
if op == "shell" and (root.parent / "grandchild").exists():
    child = subprocess.Popen(["sleep", "18"])
    (root.parent / "grandchild.pid").write_text(str(child.pid))
    sys.exit(child.wait())
if op == "create":
    vm.mkdir()
    (vm / "lima.yaml").write_bytes(sys.stdin.buffer.read())
    (vm / "status").write_text("Stopped")
    (vm / "disk").write_text("témoin")
    (vm / "vz-identifier").write_text(node)
    if (root.parent / "pause-create").exists():
        time.sleep(40)
elif op == "start":
    (vm / "status").write_text("Running")
elif op == "stop":
    if (root.parent / "slow-stop").exists():
        time.sleep(0.7)
    if not (root.parent / "ignore-stop").exists():
        (vm / "status").write_text("Stopped")
    if (root.parent / ("forced-stop-"+node)).exists():
        print('level=warning msg="[hostagent] QEMU did not exit in 3m0s, forcibly killing QEMU"', file=sys.stderr)
    if (vm / "ha.stderr.log").exists():
        with (vm / "ha.stderr.log").open("a") as f:
            if (root.parent / ("fatal-stop-"+node)).exists():
                print(json.dumps(dict(level="fatal", msg="vz timeout while waiting for stop status")), file=f)
            else:
                print('{"level":"info","msg":"Shutting down VZ"}', file=f)
elif op == "delete":
    require((vm / "status").read_text() == "Stopped", "VM encore active")
    if not (root.parent / "ignore-delete").exists():
        shutil.rmtree(vm)
elif op == "shell" and os.getenv("CKA_TEST_BUNDLE") and "--start=false" not in args:
    tests = Path(os.environ["CKA_TEST_BUNDLE"])
    os.execv(sys.executable, [sys.executable, "-B", str(tests/"guest_bundle.py"),
                             str(tests.parent/"assets"), str(root), *args])
elif op == "shell" and "ip" in args:
    data = json.loads((root.parent / "state.json").read_text())
    ip = data["VMs"][args[2]]["IP"]
    print(json.dumps([{"addr_info": [{"local": ip}]}]))
elif op == "shell" and "--start=false" in args:
    os.environ["PS1"] = "linux% "
    os.execv("/bin/bash", ["bash", "--noprofile", "--norc", "-i"])
else:
    sys.exit("commande de test inattendue")
