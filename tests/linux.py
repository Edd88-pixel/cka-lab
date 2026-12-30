#!/usr/bin/env python3
"""Tests de processus réels avec Lima et flux kubectl doublés dans des HOME jetables."""
from pathlib import Path
import os
import json
import hashlib
import shutil
import subprocess
import sys
import tempfile
import time
import unittest
from fixture import seed
from recovery import Recovery
from access import Access
from terminal import Terminal, eventually, editing

BIN = Path(sys.argv.pop(1)).resolve()


class Cycle(Recovery, Access, unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.home = Path(temp.name)
        self.binary = BIN
        self.root, self.env = seed(self.home)
        self.cwd = self.home / "mes yaml"
        self.cwd.mkdir()
        self.lima = self.root / "lima"
        self.env["KUBECONFIG"] = str(self.home / "perso")
        (self.home / "perso").write_text("intact")
        (self.home / ".zshrc").write_text("exit 76\n")
        (self.home / ".zsh_history").write_text("intact")
        self.terms = []

    def tearDown(self):
        for t in self.terms:
            t.abort()
        if (self.root / "watch.sock").exists():
            self.cli("stop", check=False, answer="stop manual")
            eventually(lambda: not (self.root / "watch.sock").exists(), 15, "suivi résiduel")
        for name in ["perso", ".zsh_history"]:
            self.assertEqual((self.home / name).read_text(), "intact")

    def cli(self, *args, check=True, answer=""):
        r = subprocess.run([BIN, *args], input=answer+"\n", env=self.env, cwd=self.cwd,
                           capture_output=True, text=True, timeout=45)
        if check:
            self.assertEqual(r.returncode, 0, r.stderr)
        return r

    def term(self, *args):
        t = Terminal([BIN, *(args or ["start"])], self.env, self.cwd)
        self.terms.append(t)
        return t

    def stopped(self):
        eventually(lambda: not (self.root / "watch.sock").exists(), 22, "arrêt automatique")
        self.assertEqual(len(list(self.lima.glob("*/status"))), 4)
        for status in self.lima.glob("*/status"):
            self.assertEqual(status.read_text(), "Stopped")

    def test_pty(self):
        a, b = self.term(), self.term()
        a.until()
        b.until()
        self.assertEqual((self.root / "calls").read_text().count("start "), 4)
        self.assertIn("2 session(s)", self.cli("status", check=False).stdout)
        self.assertNotEqual(self.cli("destroy", check=False).returncode, 0)
        self.assertNotEqual(self.cli("start", "ha", check=False).returncode, 0)
        a.close(17)
        self.assertIn("tty-ok\n", b.command("test -t 0 && test -t 1 && test -t 2 && echo tty-ok"))
        b.command("echo salut | grep sal > exemple")
        self.assertEqual((self.cwd / "exemple").read_text(), "salut\n")
        b.command("k erreur >out 2>err")
        self.assertIn("rc=19\n", b.command("echo rc=$?"))
        self.assertEqual((self.cwd / "out").stat().st_size, 0)
        self.assertIn("erreur attendue", (self.cwd / "err").read_text())
        for cmd, mark in [("get pods -w", "flux-get"), ("logs -f web", "flux-logs"),
                          ("exec -it web -- sh", "exec-tty"), ("port-forward pod/web 8080:80", "flux-port-forward")]:
            b.send("kubectl "+cmd+"\r")
            b.until(mark.encode())
            b.interrupt()
        shell = os.tcgetpgrp(b.fd)
        b.send("sleep 60\r")
        eventually(lambda: os.tcgetpgrp(b.fd) not in (0, shell), 8, "sleep hors premier plan")
        job = os.tcgetpgrp(b.fd)
        b.send("\x1a")
        b.until()
        self.assertIn("sleep 60", b.command("jobs"))
        b.send("fg\r")
        b.until(b"sleep 60")
        # zsh peut annoncer le job avant de lui céder le terminal et d'envoyer SIGCONT.
        def resumed():
            if os.tcgetpgrp(b.fd) != job:
                return False
            return (Path("/proc") / str(job) / "stat").read_text().split()[2] not in ("T", "t")
        eventually(resumed, 8, "job encore suspendu après fg")
        b.interrupt()
        if shutil.which("vim", path=self.env["PATH"]):
            editing(b, self.cwd)
        b.command("echo HISTORIQUE-CKA")
        b.close()
        c = self.term()
        c.until()
        self.assertIn("HISTORIQUE-CKA", c.command("fc -l -30 2>/dev/null || fc -l 1"))
        self.assertNotIn("stop ", (self.root / "calls").read_text())
        c.close(hangup=True)
        self.stopped()
        self.assertEqual((self.lima / "cp1/disk").read_text(), "témoin")

    def test_ssh_stop(self):
        t = self.term("ssh", "worker1")
        t.until(b"linux% ")
        self.cli("stop", answer="non")
        self.assertEqual((self.lima / "worker1/status").read_text(), "Running")
        self.cli("stop", answer="stop manual")
        t.wait()
        self.stopped()
        u = self.term("ssh", "cp1")
        u.until(b"linux% ")
        u.close()
        self.stopped()

    def test_api_offline(self):
        t = self.term("ssh", "cp1")
        t.until(b"linux% ")
        state = self.root / "state.json"
        data = json.loads(state.read_text())
        (self.root / "admin.json").write_text("config-test")
        data["AdminSHA"] = hashlib.sha256(b"config-test").hexdigest()
        state.write_text(json.dumps(data))
        failure = self.cli("status", check=False)
        self.assertNotEqual(failure.returncode, 0)
        self.assertIn("Running", failure.stdout)
        self.assertIn("API inaccessible", failure.stderr)
        self.assertIn("cka ssh cp1", failure.stderr)
        self.assertIn("erreur attendue", failure.stderr)
        t.close()

    def test_orphan(self):
        (self.root / "state.json").unlink()
        for action in ("status", "start", "destroy"):
            r = self.cli(action, check=False, answer="destroy manual")
            self.assertNotEqual(r.returncode, 0)
            self.assertIn("sans état", r.stderr)
        self.assertFalse((self.root / "calls").exists())

    def test_deliberate_stop(self):
        t = self.term()
        t.until()
        self.cli("node", "stop", "worker1")
        u = self.term()
        u.until()
        self.assertEqual((self.lima / "worker1/status").read_text(), "Stopped")
        self.cli("node", "start", "worker1")
        self.assertEqual((self.lima / "worker1/status").read_text(), "Running")
        self.assertNotEqual(self.cli("node", "remove", "cp1", check=False).returncode, 0)
        t.close()
        u.close()

    def test_reopen_during_stop(self):
        (self.root / "slow-stop").touch()
        t = self.term()
        t.until()
        t.close()
        calls = self.root / "calls"
        eventually(lambda: "stop worker2" in calls.read_text(), 15, "arrêt non commencé")
        u = self.term()
        u.until()
        log = calls.read_text()
        self.assertLess(log.index("stop base"), log.rindex("start base"))
        u.close()

    def test_false_stop(self):
        (self.root / "ignore-stop").touch()
        t = self.term()
        t.until()
        t.close()
        eventually(lambda: (self.root / "last-stop").exists(), 20, "échec non signalé")
        self.assertIn("reste Running", self.cli("status", check=False).stdout)
        (self.root / "ignore-stop").unlink()
        self.cli("stop")

    def test_destroy(self):
        self.cli("destroy", answer="non")
        flag = self.root / "fail-delete-worker1"
        flag.touch()
        r = self.cli("destroy", check=False, answer="destroy manual")
        self.assertIn("panne volontaire", r.stderr)
        self.assertFalse((self.lima / "worker2").exists())
        self.assertTrue((self.lima / "worker1").exists())
        flag.unlink()
        self.assertNotEqual(self.cli("start", check=False).returncode, 0)
        self.cli("destroy", answer="destroy manual")
        self.assertEqual(list(self.lima.glob("*/disk")), [])

    def test_cancel_at_prompt(self):
        t = self.term("destroy")
        t.until(b"pour annuler")
        t.send("\x03")
        t.wait()
        self.assertTrue((self.lima / "worker1/disk").is_file())

    def test_watcher_recovery(self):
        t = self.term()
        t.until()
        watcher = subprocess.check_output(["pgrep", "-P", str(t.pid), "-x", BIN.name], text=True).strip()
        self.assertTrue(watcher.isdigit())
        os.kill(int(watcher), 9)
        time.sleep(.4)
        self.assertIn("1 session(s)", self.cli("status").stdout)
        t.close()
        self.stopped()

    def test_survivor(self):
        (self.root / "ignore-delete").touch()
        self.assertIn("toujours présent", self.cli("destroy", check=False, answer="destroy manual").stderr)
        self.assertTrue((self.root / "state.json").exists())

    def test_foreign(self):
        shutil.copytree(self.lima / "cp1", self.lima / "cp1-copy")
        r = self.cli("destroy", check=False, answer="destroy manual")
        self.assertIn("étrangère", r.stderr)
        self.assertFalse((self.root / "calls").exists())
        self.assertEqual(len(list(self.lima.glob("*/disk"))), 5)

    def test_interrupt(self):
        (self.root / "pause-create").touch()
        t = self.term("reset")
        t.until(b"pour annuler")
        t.send("reset manual\r")
        t.until("Création de base".encode())
        eventually(lambda: (self.lima / "base/status").is_file(), 15, "création")
        t.send("\x03")
        self.assertEqual(t.wait(), 130)
        self.cli("destroy", answer="destroy manual")
        self.assertFalse((self.lima / "base").exists())


if __name__ == "__main__":
    unittest.main(verbosity=2)
