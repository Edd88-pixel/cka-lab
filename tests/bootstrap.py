"""Recette Linux hors ligne. Seuls les paquets authentifiés du miroir sont lus."""
from pathlib import Path
import json
import os
import shutil
import subprocess
import sys
import tempfile

from guest_bundle import sha
from terminal import Terminal, eventually, require
from fixture import environment


class Trial:
    def __init__(self, binary, home):
        self.bin = binary
        self.home = home
        self.cwd = self.home / "yaml de travail"
        self.cwd.mkdir(mode=0o700)
        self.root = home / ".cka-lab/manual"
        self.yaml = self.cwd / "manifest.yaml"
        self.yaml.write_text("kind: ConfigMap\n")
        self.env = environment(self.home, real=True)
        self.env.update(CKA_TEST_BUNDLE=str(Path(__file__).resolve().parent), PYTHONDONTWRITEBYTECODE="1",
                        HTTPS_PROXY="http://127.0.0.1:1", NO_PROXY="", no_proxy="")
        self.terms = []

    def cli(self, *args, answer="", code=0):
        r = subprocess.run([self.bin, "--profile", "manual", *args], input=answer+"\n", env=self.env,
                           cwd=self.cwd, capture_output=True, text=True, timeout=240)
        require(r.returncode == code, f"code {r.returncode} ({args}) • {r.stderr[-400:]}")
        return r.stdout+r.stderr

    def cache(self, mirror):
        self.cli("status")
        target = self.root.parent / "cache"
        target.mkdir(mode=0o700)
        manifest = Path(__file__).resolve().parents[1]/"assets/downloads.lock"
        for row in manifest.read_text().splitlines():
            name, checksum, url = row.split()
            require(url.startswith("https://"), "URL non vérifiée")
            with (mirror/name).open("rb") as src:
                require(sha(src) == checksum, "miroir incorrect pour "+name)
            shutil.copyfile(mirror/name, target/checksum)
            if name == "yq":
                self.probe = target/checksum
        self.probe.write_bytes(b"incomplet")
        result = self.cli("start", code=1)
        require("SHA-256 incorrect" in result, "cache corrompu accepté")
        self.stopped()
        require(not self.state()["Ready"], "préparation incomplète annoncée prête")
        shutil.copyfile(mirror/"yq", self.probe)

    def state(self):
        return json.loads((self.root/"state.json").read_text())

    def stopped(self):
        eventually(lambda: not (self.root/"watch.sock").exists(), 35, "arrêt automatique")
        for vm in self.state()["Plan"]:
            require((self.root/"lima"/vm/"status").read_text() == "Stopped", "VM active "+vm)

    def open(self, reset=False):
        t = Terminal([self.bin, "--profile", "manual", "reset" if reset else "start"], self.env, self.cwd)
        self.terms.append(t)
        if reset:
            t.until(b"pour annuler")
            t.send("reset manual\r")
        t.until(timeout=240)
        s = self.state()
        require(s["Ready"] and len(s["VMs"]) == 4, "profil incomplet")
        require(all(m["Prepared"] for m in s["VMs"].values()), "paquet manquant")
        return t

    def cycle(self, mirror):
        self.cache(mirror)
        initial = self.state()["ID"]
        t = self.open()
        require(self.state()["ID"] == initial, "identité perdue à la reprise")
        require((self.root/"calls").read_text().count("create ") == 4, "création en double")
        print("OK création, intégrité, reprise et contrôle des archives ARM64", flush=True)
        self.cli("node", "add", "worker3")
        worker = self.root/"lima/worker3"
        note = worker/"témoin"
        note.touch()
        self.cli("node", "reset", "worker3", answer="reset worker3")
        require(not note.exists() and (worker/"prepared").exists(), "reconstruction incomplète")
        self.cli("node", "remove", "worker3", answer="remove worker3")
        require(not worker.exists() and "worker3" not in self.state()["Plan"], "retrait incomplet")
        print("OK ajout, reset, retrait de worker3", flush=True)
        t.close()
        self.stopped()
        t = self.open(reset=True)
        require(self.state()["ID"] != initial, "ancien cluster après reset")
        t.close()
        self.stopped()
        self.cli("destroy", answer="destroy manual")
        require(not list(self.root.glob("lima/*/disk")), "disque résiduel")
        require(not (self.root/"state.json").exists() and not (self.root/"config").exists(), "état résiduel")
        require(self.yaml.read_text() == "kind: ConfigMap\n", "fichier de travail modifié")
        print("OK arrêt, reset, destroy et fichier externe préservé", flush=True)


if __name__ == "__main__":
    if not shutil.which("kubectl"):
        sys.exit("kubectl 1.36 ou 1.37 réel requis")
    with tempfile.TemporaryDirectory() as folder:
        lab = Trial(Path(sys.argv[1]).resolve(), Path(folder))
        try:
            lab.cycle(Path(os.environ["CKA_ARTIFACTS"]).resolve(strict=True))
        finally:
            for session in lab.terms:
                session.abort()
            if (lab.root/"watch.sock").exists():
                lab.cli("stop", answer="stop manual")
                eventually(lambda: not (lab.root/"watch.sock").exists(), 15, "suivi résiduel")
