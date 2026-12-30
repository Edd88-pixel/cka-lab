package main

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// "limactl shell" attend un enfant OpenSSH. Limiter la propagation au
// groupe créé pour cette commande, sans jamais viser le terminal appelant,
// le suivi, le processus des VM ou le serveur de réseau de Lima.
func shellGroup(cmd *exec.Cmd, interactive bool) {
	attr := &syscall.SysProcAttr{Setpgid: true}
	if interactive {
		// SSH lit directement le terminal, le shell appelant récupère le
		// premier plan à la fin de la commande cka ssh.
		if f, err := os.Stdin.Stat(); err == nil && f.Mode()&os.ModeCharDevice != 0 {
			attr.Foreground = true
			attr.Ctty = int(os.Stdin.Fd())
		}
	} else {
		cmd.Cancel = func() error { return signalChild(cmd, syscall.SIGKILL) }
	}
	cmd.SysProcAttr = attr
}

func signalChild(c *exec.Cmd, sig syscall.Signal) error {
	if c.SysProcAttr == nil || !c.SysProcAttr.Setpgid {
		return c.Process.Signal(sig)
	}
	if c.Process.Pid <= 1 {
		return os.ErrProcessDone
	}
	err := syscall.Kill(-c.Process.Pid, sig)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}
