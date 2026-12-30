"""Pseudo-terminal POSIX réel, sans interpréteur intermédiaire."""
import errno
import fcntl
import os
import pty
import re
import select
import signal
import struct
import termios
import time

PROMPT = b"[cka] % "
ESC = re.compile(rb"\x1b(?:\[[?0-9:;><!]*[A-Za-z~]|\][^\x07]*\x07|\(.|[=>])")


def require(condition, reason):
    if not condition:
        raise AssertionError(reason)


def eventually(test, timeout, reason):
    end = time.monotonic() + timeout
    while time.monotonic() < end:
        if test():
            return
        time.sleep(.25)
    raise TimeoutError(reason)


class Terminal:
    def __init__(self, argv, env, cwd):
        self.data = b""
        self.pid, self.fd = pty.fork()
        if not self.pid:
            os.chdir(cwd)
            fcntl.ioctl(0, termios.TIOCSWINSZ, struct.pack("HHHH", 38, 150, 0, 0))
            os.execve(str(argv[0]), list(map(str, argv)), env)

    def send(self, text):
        b = text.encode()
        require(os.write(self.fd, b) == len(b), "écriture PTY incomplète")

    def until(self, marker=PROMPT, timeout=25):
        end = time.monotonic()+timeout
        while marker not in self.data:
            delay = end - time.monotonic()
            if delay <= 0 or not select.select([self.fd], [], [], delay)[0]:
                raise TimeoutError(f"PTY en attente de {marker!r} • {self.tail()}")
            try:
                block = os.read(self.fd, 16384)
            except OSError:
                block = b""
            if not block:
                raise RuntimeError(f"PTY fermé avant {marker!r} • {self.tail()}")
            self.data = (self.data+block)[-120000:]
        before, self.data = self.data.split(marker, 1)
        return ESC.sub(b"", before).replace(b"\r", b"").decode(errors="replace")

    def tail(self):
        text = ESC.sub(b"", self.data[-500:]).decode(errors="replace")
        return re.sub(r"[\w+/.=-]{45,}", "[masqué]", text)

    def command(self, text, timeout=25):
        self.send(text+"\r")
        return self.until(timeout=timeout)

    def interrupt(self):
        require(PROMPT not in self.data, "retour prématuré au shell")
        self.send("\x03")
        self.until()
        require("vivant\n" in self.command("printf 'viv%s\\n' ant"), "shell perdu après Ctrl+C")

    def vim(self, command, actions):
        self.send(command+"\r")
        self.until(b"\x1b[?1049h", 45)
        for action in actions:
            time.sleep(.25)
            self.send(action)
        return self.until(timeout=60)

    def wait(self, timeout=18):
        def finished():
            # Sur macOS, zsh peut attendre la lecture de ses derniers octets avant de sortir.
            if self.fd is not None and select.select([self.fd], [], [], 0)[0]:
                try:
                    self.data = (self.data + os.read(self.fd, 16384))[-120000:]
                except OSError as exc:
                    if exc.errno != errno.EIO:  # Fin du PTY sous Linux
                        raise
            pid, status = os.waitpid(self.pid, os.WNOHANG)
            if pid:
                self.code = os.waitstatus_to_exitcode(status)
                self.pid = 0
                return True
        eventually(finished, timeout, "processus cka encore présent")
        return self.code

    def close(self, code=0, hangup=False):
        if not self.pid:
            return
        if hangup:
            os.close(self.fd)
            self.fd = None
        else:
            self.send("exit "+str(code)+"\r")
        result = self.wait()
        if not hangup:
            os.close(self.fd)
            require(result == code, f"statut du shell {result} au lieu de {code}")

    def abort(self):
        if self.pid:
            try:
                os.kill(self.pid, signal.SIGHUP)
                self.wait()
            except ProcessLookupError:
                pass


def editing(t, cwd):
    path = cwd / "app.yaml"
    doc = "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: vim-test\n"
    t.vim("vim app.yaml", [":set paste\r", "i"+doc.rstrip().replace("\n", "\r"), "\x1b", ":wq\r"])
    require(path.read_text() == doc, "Vim :wq, contenu différent")
    t.vim("vim app.yaml", ["Goabandon", "\x1b", ":q!\r"])
    require(path.read_text() == doc, "Vim :q! a modifié le YAML")
    t.vim("vim app.yaml", [":set paste\r", "Go# final", "\x1b", ":w\r", ":q\r"])
    require(path.read_text() == doc+"# final\n", "Vim :w puis :q")
