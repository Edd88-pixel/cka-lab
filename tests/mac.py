"""Recette volontaire sur Mac, dans un répertoire vide créé exclusivement par e2e.sh."""
from pathlib import Path
import hashlib
import json
import os
import shutil
import subprocess
import sys
import time
import uuid

from terminal import Terminal, eventually, require
import scenarios
import platform_checks


def hashfile(p):
    return hashlib.sha256(p.read_bytes()).hexdigest() if p.is_file() else None


def snapshot():
    home = Path.home()
    config = [home / name for name in [".kube/config", ".zshrc", ".bash_profile", ".docker/config.json"]]
    state = {str(p): hashfile(p) for p in config}
    if shutil.which("docker"):
        def docker(*args, socket_url=None):
            env = os.environ.copy()
            target = []
            if socket_url is not None:
                for name in ("DOCKER_CONTEXT", "DOCKER_HOST", "DOCKER_TLS", "DOCKER_TLS_VERIFY"):
                    env.pop(name, None)
                target = ["--host", socket_url]
            r = subprocess.run(["docker", *target, *args], capture_output=True, timeout=12, env=env)
            return sorted(r.stdout.splitlines()) if not r.returncode else None
        state["contextes"] = docker("context", "ls", "--format", "{{.Name}} {{.Current}}")
        host = os.environ.get("DOCKER_HOST", "")
        if not host or os.environ.get("DOCKER_CONTEXT"):
            endpoint = docker("context", "inspect", "--format", "{{.Endpoints.docker.Host}}")
            host = endpoint[0].decode() if endpoint else ""
        if host.startswith("unix:///") and Path(host[7:]).is_socket():
            state["conteneurs"] = docker("ps", "-aq", socket_url=host)
            state["volumes"] = docker("volume", "ls", "-q", socket_url=host)
            state["réseaux"] = docker("network", "ls", "-q", socket_url=host)
            state["images"] = docker("image", "ls", "--no-trunc", "-q", socket_url=host)
        else:
            state["ressources Docker locales"] = None
    r = subprocess.run(["lsof", "-nP", "-iTCP", "-sTCP:LISTEN", "-Fn"], capture_output=True)
    require(r.returncode == 0 or (r.returncode == 1 and not r.stdout and not r.stderr),
            "inventaire lsof indisponible")
    ports = (b":16443", b":16444", b":16445", b":16446")
    state["ports"] = sorted(line for line in r.stdout.splitlines() if line.startswith(b"n") and line.endswith(ports))
    return state


class Lab:
    def __init__(self, trial, profile):
        self.home = trial
        self.profile = profile
        self.bin = trial / ".local/bin/cka"
        self.root = trial / ".cka-lab" / profile
        require(not self.root.exists(), "le profil d'essai existe déjà")
        self.cwd = trial / ("work-"+profile)
        self.cwd.mkdir()
        self.sentinel = self.cwd / "perso.yaml"
        self.sentinel.write_text("kind: Config\napiVersion: v1\n")
        self.original = hashfile(self.sentinel)
        self.env = {k: v for k, v in os.environ.items() if not k.startswith(("KUBE", "HELM_", "LIMA_", "SSH_"))}
        self.env.update(HOME=str(trial), KUBECONFIG=str(self.sentinel), TERM="xterm-256color",
                        TMPDIR=str(trial), PATH=str(self.bin.parent)+":"+os.environ["PATH"])
        self.terms = []
        self.tag = uuid.uuid4().hex

    def identity(self):
        require(self.root.resolve() == self.root, "racine remplacée")
        state = json.loads((self.root/"state.json").read_text())
        require(state["ID"] == self.id, "identité du lab d'essai modifiée")
        require((self.home/".trial").read_text() == "cka-e2e\n", "marqueur absent")

    def run(self, *args, data=None, timeout=180, lab=False, expected=0):
        env = self.env.copy()
        if lab:
            env.update(KUBECONFIG=str(self.root/"config"), KUBECACHEDIR=str(self.root/"kube-cache"),
                       LIMA_HOME=str(self.root/"lima"), HOME=str(self.root/"home"),
                       PATH=str(self.home/".cka-lab/bin")+":"+env["PATH"])
            if args[0] == "limactl":
                env.update(HOME=str(self.home/".cka-lab/lima-client"))
        r = subprocess.run(args, input=data or "", env=env, cwd=self.cwd, text=True,
                           timeout=timeout, capture_output=True)
        require(r.returncode == expected, f"statut {r.returncode} pour {args[:3]} • {r.stderr[-450:]}")
        return (r.stdout + (r.stderr if expected else "")).strip()

    def cli(self, *args, **kwargs):
        self.identity()
        return self.run(self.bin, "--profile", self.profile, *args, **kwargs)

    def k(self, *args, **kwargs):
        self.identity()
        return self.run("kubectl", "--request-timeout=120s", *args, lab=True, **kwargs)

    def guest(self, node, *args, **kwargs):
        self.identity()
        return self.run("limactl", "--tty=false", "shell", "--workdir=/", node, *args, lab=True, **kwargs)

    def open(self, reset=False):
        start = time.monotonic()
        op = "reset" if reset else "start"
        if reset:
            self.identity()
        t = Terminal([self.bin, "--profile", self.profile, op], self.env, self.cwd)
        self.terms.append(t)
        if reset:
            t.until(b"pour annuler", 90)
            t.send("reset "+self.profile+"\r")
        t.until(timeout=7200)
        new = json.loads((self.root/"state.json").read_text())
        if hasattr(self, "id"):
            require((self.id != new["ID"]) == reset, "identité après reprise/reset")
        self.id = new["ID"]
        self.identity()
        require(new["Ready"], "préparation incomplète")
        require(str(self.root/"config") in t.command("echo $KUBECONFIG"), "mauvais contexte")
        require(str(self.cwd) in t.command("pwd"), "mauvais dossier courant")
        print(self.profile, op, round(time.monotonic()-start, 1), "s", flush=True)
        return t

    def inventory(self):
        rows = self.run("limactl", "list", "--json", "--all-fields", lab=True)
        return [json.loads(line) for line in rows.splitlines()]

    def measure(self, rows):
        pids = {r[key] for r in rows for key in ("hostAgentPID", "driverPID") if r.get(key, 0) > 0}
        rss = sum(int(self.run("ps", "-o", "rss=", "-p", str(pid))) for pid in pids)
        if not pids and any(r["status"] == "Running" for r in rows):
            rss = "indisponible"
        print("RSS des processus Lima identifiés (hors mémoire VZ non attribuée)", rss, "Kio",
              "• libres", shutil.disk_usage(self.home).free // (1 << 20), "Mio", flush=True)

    def stopped(self):
        eventually(lambda: not (self.root/"watch.sock").exists(), 600, "le suivi ne se termine pas")
        rows = self.inventory()
        require(rows and all(x["status"] == "Stopped" for x in rows), "arrêt Lima incomplet")
        require(not (self.root/"last-stop").exists(), "incident d'arrêt")
        self.measure(rows)

    def destroy(self):
        self.stopped()
        names = [row["name"] for row in self.inventory()]
        print(self.cli("destroy", data="destroy "+self.profile+"\n", timeout=480))
        require(not self.inventory(), "VM résiduelles")
        for n in names:
            require(not (self.root/"lima"/n).exists(), "disque résiduel "+n)
        require(hashfile(self.sentinel) == self.original, "fichier personnel de test altéré")


def main():
    trial = Path(sys.argv[1]).resolve(strict=True)
    require(trial.parent == Path.home().resolve() and trial.name.startswith(".ce."), "répertoire interdit")
    require((trial/".trial").read_text() == "cka-e2e\n" and not (trial/".cka-lab").exists(), "essai non vierge")
    before = snapshot()
    require(not before["ports"], "ports API occupés")
    profiles = ["standard", "manual", "upgrade", "ha"] if sys.argv[2] == "all" else [sys.argv[2]]
    for profile in profiles:
        lab = Lab(trial, profile)
        try:
            term = lab.open()
            lab.measure(lab.inventory())
            platform_checks.linux(lab)
            if profile == "standard":
                scenarios.standard(lab, term)
            else:
                platform_checks.extra(lab, term)
            lab.destroy()
        finally:
            for term in lab.terms:
                term.abort()
    after = snapshot()
    changed = [k for k in before.keys() | after.keys() if k not in before or k not in after or before[k] != after[k]]
    require(not changed, "écart après test : "+str(sorted(changed)))
    print("Recette réussie", profiles, "• contrôles comparés", [k for k,v in before.items() if v is not None])
    print("Non mesurables ou absents", [k for k,v in before.items() if v is None])
    require((trial/".trial").read_text() == "cka-e2e\n" and not list(trial.glob(".cka-lab/*/state.json")), "état restant")
    shutil.rmtree(trial)


if __name__ == "__main__":
    main()
