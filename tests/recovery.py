"""Confirmations optimistes et intervention si le processus de suivi tombe."""
import os
import json
import signal
import subprocess
from pathlib import Path
from terminal import eventually


class Recovery:
    def test_prompt_leaves_monitor_free(self):
        a = self.term()
        a.until()
        pending = self.term("stop")
        pending.until(b"pour annuler")
        a.close()
        self.stopped()
        pending.send("stop manual\r")
        self.assertNotEqual(pending.wait(), 0)

    def test_changed_sessions_cancel_confirmation(self):
        a = self.term()
        a.until()
        pending = self.term("stop")
        pending.until(b"pour annuler")
        b = self.term("ssh", "worker1")
        b.until(b"linux% ", 12)
        pending.send("stop manual\r")
        self.assertNotEqual(pending.wait(), 0)
        self.assertIn("2 session(s)", self.cli("status").stdout)
        b.close()
        a.close()

    def test_stale_destroy(self):
        pending = self.term("destroy")
        pending.until(b"pour annuler")
        a = self.term()
        a.until(timeout=12)
        pending.send("destroy manual\r")
        self.assertNotEqual(pending.wait(), 0)
        self.assertTrue((self.lima / "cp1/disk").is_file())
        a.close()

    def test_stop_without_watcher(self):
        a = self.term()
        a.until()
        exe = Path(os.readlink(f"/proc/{a.pid}/exe")).name
        pid = subprocess.check_output(["pgrep", "-P", str(a.pid), "-x", exe], text=True).strip()
        self.assertTrue(pid.isdigit())
        os.kill(int(pid), signal.SIGKILL)
        state = Path(f"/proc/{pid}/stat")
        eventually(lambda: not state.exists() or state.read_text().split()[2] == "Z",
                   5, "suivi non terminé")
        sock = self.root / "watch.sock"
        sock.unlink(missing_ok=True)
        sock.write_text("intact")
        try:
            r = self.cli("status", check=False)
            self.assertIn("Running", r.stdout)
            self.assertIn("suivi", r.stderr)
            self.cli("stop", answer="stop manual")
            a.wait()
            self.assertEqual(sock.read_text(), "intact")
        finally:
            sock.unlink(missing_ok=True)
        self.stopped()

    def test_session_link(self):
        t = self.term("ssh", "worker2")
        t.until(b"linux% ")
        home = self.root / "sessions"
        moved = self.root / "authentic"
        other = self.home / "autre"
        other.mkdir(mode=0o700)
        foreign = other / ("shell-" + "b" * 32 + ".live")
        foreign.write_text("intact")
        home.rename(moved)
        home.symlink_to(other, target_is_directory=True)
        try:
            eventually(lambda: not foreign.exists() or not (self.root / "watch.sock").exists(),
                       8, "substitution non détectée")
            self.assertTrue(foreign.is_file(), "fichier hors du lab supprimé")
            self.assertEqual(foreign.read_text(), "intact")
            self.assertEqual((self.lima / "worker2/status").read_text(), "Running")
        finally:
            home.unlink()
            moved.rename(home)
        self.cli("stop", answer="stop manual")
        t.wait()

    def test_modified_network(self):
        t = self.term("ssh", "cp1")
        t.until(b"linux% ")
        network = self.lima / "_config" / "networks.yaml"
        expected = network.read_bytes()
        try:
            network.write_bytes(expected+b"\n# substitution\n")
            t.close()
            eventually(lambda: not (self.root / "watch.sock").exists(), 17, "suivi encore présent")
            self.assertEqual((self.lima / "cp1/status").read_text(), "Running")
        finally:
            network.write_bytes(expected)
        self.cli("stop")

    def test_stale_access(self):
        self.cli("destroy", answer="destroy manual")
        self.assertFalse((self.root / "state.json").exists())
        for name in ("config", "admin.json", "lima/_config/user", "lima/_config/user.pub"):
            p = self.root / name
            p.write_text("intact")
            r = self.cli("destroy", check=False, answer="destroy manual")
            self.assertNotEqual(r.returncode, 0, name)
            self.assertEqual(p.read_text(), "intact")
            p.unlink()

    def test_refused_node_halt(self):
        t = self.term()
        t.until()
        flag = self.root / "fail-stop-worker1"
        flag.touch()
        try:
            self.assertNotEqual(self.cli("node", "stop", "worker1", check=False).returncode, 0)
            self.assertNotIn("arrêt volontaire", self.cli("status").stdout)
            a = self.term("ssh", "worker1")
            a.until(b"linux% ")
            a.close()
        finally:
            flag.unlink()
        t.close()

    def test_stale_after_close(self):
        t = self.term()
        t.until()
        t.close()
        self.stopped()
        pending = self.term("destroy")
        pending.until(b"pour annuler")
        new = self.term()
        new.until()
        new.close()
        self.stopped()
        pending.send("destroy manual\r")
        self.assertNotEqual(pending.wait(), 0)
        self.assertTrue((self.lima / "cp1/disk").is_file())

    def test_personal_config(self):
        config = self.root / "config"
        config.unlink(missing_ok=True)
        for link in (os.link, os.symlink):
            link(self.home / "perso", config)
            rejected = self.cli("start", check=False)
            self.assertNotEqual(rejected.returncode, 0)
            self.assertIn("kubeconfig", rejected.stderr)
            self.assertEqual((self.home / "perso").read_text(), "intact")
            config.unlink()
        self.assertNotEqual(self.cli("start", check=False).returncode, 0)
        self.assertFalse((self.root / "calls").exists())

    def test_missing_during_add(self):
        state = self.root / "state.json"
        data = json.loads(state.read_text())
        data.update(Changing="worker2", Action="add")
        state.write_text(json.dumps(data))
        t = self.term()
        t.until()
        (self.lima / "worker2").rename(self.home / "disque absent")
        r = self.cli("node", "add", "worker2", check=False)
        self.assertNotEqual(r.returncode, 0)
        self.assertNotIn("create worker2", (self.root / "calls").read_text())
        self.assertFalse((self.lima / "worker2").exists())
        t.close()

    def nested(self, *args):
        (self.root / "grandchild").touch()
        t = self.term(*args)
        pidfile = self.root / "grandchild.pid"
        eventually(lambda: pidfile.exists() and pidfile.read_text().isdigit(), 15, "SSH absent")
        return t, int(pidfile.read_text())

    def check_child_exit(self, pid):
        proc = Path(f"/proc/{pid}/stat")

        def gone():
            try:
                return proc.read_text().split()[2] == "Z"
            except FileNotFoundError:
                return True
        eventually(gone, 3, "sous-processus SSH toujours actif")

    def test_guest_interrupt(self):
        (self.root / "grandchild").touch()
        pidfile = self.root / "grandchild.pid"
        with subprocess.Popen([self.binary, "start"], env=self.env, cwd=self.cwd,
                              stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                              stderr=subprocess.PIPE) as proc:
            eventually(lambda: pidfile.exists() and pidfile.read_text().isdigit(), 15, "SSH absent")
            proc.terminate()
            self.assertEqual(proc.wait(10), 130)
            self.check_child_exit(int(pidfile.read_text()))

    def test_nested_ssh(self):
        t, child = self.nested("ssh", "worker1")
        self.assertNotEqual(os.getpgid(child), os.getpgid(t.pid))
        self.assertEqual(os.tcgetpgrp(t.fd), os.getpgid(child))
        self.cli("stop", answer="stop manual")
        t.wait()
        self.check_child_exit(child)
        self.stopped()

    def test_manual_copy(self):
        config = self.root / "config"
        config.write_text('{"apiVersion":"v1","kind":"Config","current-context":"ailleurs"}')
        denied = self.cli("start", check=False)
        self.assertNotEqual(denied.returncode, 0)
        self.assertIn("cka config", denied.stderr)
        self.assertFalse((self.root / "calls").exists())

    def test_credential_after_prompt(self):
        self.cli("destroy", answer="destroy manual")
        t = self.term("destroy")
        t.until(b"pour annuler")
        p = self.root / "config"
        p.write_text("intact")
        t.send("destroy manual\r")
        self.assertNotEqual(t.wait(), 0)
        self.assertEqual(p.read_text(), "intact")
