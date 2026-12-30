"""Conflit de port et récupération sans ouvrir de cluster étranger."""
import hashlib
import json
import os
from pathlib import Path
import socket

from terminal import eventually


class Access:
    def test_occupied_port(self):
        t = self.term()
        t.until()
        self.cli("node", "stop", "cp1")
        with socket.socket(socket.AF_INET) as other:
            other.bind(("127.0.0.1", 16443))
            other.listen()
            r = self.cli("node", "start", "cp1", check=False)
            self.assertNotEqual(r.returncode, 0)
            self.assertIn("16443", r.stderr)
            self.assertEqual((self.lima / "cp1/status").read_text(), "Stopped")
            more = self.term()
            more.until()
            more.close()
        self.cli("node", "start", "cp1")
        t.close()

    def test_manual_restore(self):
        config = self.root / "config"
        original = config.read_bytes()
        config.write_text("ailleurs")
        self.cli("config", "restore", answer="non")
        self.assertEqual(config.read_text(), "ailleurs")
        self.cli("config", "restore", answer="restore manual")
        self.assertEqual(config.read_bytes(), original)
        self.assertFalse((self.root / "calls").exists())

    def test_admin_restore(self):
        config = self.root / "config"
        config.unlink()
        state = self.root / "state.json"
        data = json.loads(state.read_text())
        admin = self.root / "admin.json"
        admin.write_bytes(b"authentique")
        data["AdminSHA"] = hashlib.sha256(admin.read_bytes()).hexdigest()
        state.write_text(json.dumps(data))
        self.cli("config", "restore", answer="restore manual")
        self.assertEqual(config.read_bytes(), admin.read_bytes())
        admin.write_text("remplacement")
        r = self.cli("config", "restore", answer="restore manual", check=False)
        self.assertNotEqual(r.returncode, 0)
        self.assertEqual(config.read_bytes(), b"authentique")
        self.assertFalse((self.root / "calls").exists())

    def test_ha_monitor_port(self):
        with socket.socket(socket.AF_INET) as other:
            other.bind(("127.0.0.1", 16446))
            other.listen()
            r = self.cli("--profile", "ha", "start", check=False)
            self.assertNotEqual(r.returncode, 0)
            ha = self.root.parent/"ha"
            self.assertIn("16446", (ha/"last-stop").read_text())
            self.assertFalse((ha/"state.json").exists())
            self.assertFalse((ha/"calls").exists())
            self.assertEqual(other.getsockname(), ("127.0.0.1", 16446))

    def test_foreground_shutdown(self):
        for hangup in (False, True):
            with self.subTest(hangup=hangup):
                t = self.term()
                t.until()
                shell = os.tcgetpgrp(t.fd)
                t.send("sleep 60\r")
                eventually(lambda: os.tcgetpgrp(t.fd) not in (0, shell), 8, "job hors premier plan")
                stat = Path("/proc") / str(os.tcgetpgrp(t.fd)) / "stat"
                eventually(lambda: "(sleep)" in stat.read_text(), 4, "sleep non lancé")
                if hangup:
                    t.close(hangup=True)
                else:
                    self.cli("stop", answer="stop manual")
                    t.wait()
                    os.close(t.fd)
                self.stopped()
                eventually(lambda: not stat.exists() or stat.read_text().split()[2] == "Z",
                           5, "job encore actif après la fin de la session")

    def test_forced_shutdown(self):
        t = self.term()
        t.until()
        forced = self.root / "forced-stop-worker1"
        forced.touch()
        t.close()
        self.stopped()
        status = self.cli("status").stdout
        self.assertIn("forcé", status)
        self.assertIn("arrêt worker1", status)
        self.assertNotIn("Running", status)
        forced.unlink()

        node = self.lima / "worker2"
        (node / "status").write_text("Running")
        log = node / "ha.stderr.log"
        log.write_text('{"level":"fatal","msg":"ancien incident"}\n')
        fatal = self.root / "fatal-stop-worker2"
        fatal.touch()
        r = self.cli("destroy", answer="destroy manual", check=False)
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("worker2", r.stderr)
        self.assertNotIn("delete ", (self.root / "calls").read_text())
        self.assertEqual((node / "disk").read_text(), "témoin")
        self.assertIn("worker2", (self.root / "last-stop").read_text())
        self.assertFalse(json.loads((self.root / "state.json").read_text())["Deleting"])
        fatal.unlink()
        (node / "status").write_text("Running")
        self.cli("stop")
        self.assertFalse((self.root / "last-stop").exists())

    def test_incident_during_confirmation(self):
        t = self.term()
        t.until()
        (self.root / "forced-stop-worker1").touch()
        t.close()
        pending = self.term("destroy")
        pending.until(b"pour annuler")
        self.stopped()
        self.assertIn("forcé", (self.root / "last-stop").read_text())
        pending.send("destroy manual\r")
        self.assertNotEqual(pending.wait(), 0)
        self.assertTrue((self.lima / "worker1/disk").is_file())
        self.assertIn("forcé", self.cli("destroy", answer="non").stdout)
        self.assertNotIn("delete ", (self.root / "calls").read_text())

    def test_manual_incident(self):
        t = self.term()
        t.until()
        (self.root / "forced-stop-worker2").touch()
        r = self.cli("stop", answer="stop manual", check=False)
        self.assertNotEqual(r.returncode, 0)
        self.assertIn("forcé", r.stderr)
        t.wait()
        os.close(t.fd)
        self.stopped()
        self.assertIn("forcé", self.cli("status").stdout)
        self.assertFalse((self.root / "auto").exists())
        self.cli("stop")
        self.assertNotIn("forcé", self.cli("status").stdout)
