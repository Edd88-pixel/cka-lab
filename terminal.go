package main

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

//go:embed assets/zshrc
var rc []byte

func (l lab) shell(node string) (*exec.Cmd, error) {
	if node != "" {
		return l.command("limactl", "shell", "--workdir=/home/cka", "--start=false", node), nil
	}
	if err := atomicWrite(l.path("zsh", ".zshrc"), rc, 0600); err != nil {
		return nil, err
	}
	return l.command("zsh", "-d", "-i"), nil
}

func (l lab) terminal(s *session, node string) error {
	c, err := l.shell(node)
	if err != nil {
		return err
	}
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	if node != "" {
		shellGroup(c, true)
	}
	sig := make(chan os.Signal, 4)
	signal.Notify(sig, syscall.SIGHUP, syscall.SIGTERM, os.Interrupt)
	defer signal.Stop(sig)
	if err = c.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	check := time.NewTicker(250 * time.Millisecond)
	defer check.Stop()
	for {
		select {
		case err = <-done:
			return err
		case signal := <-sig:
			if signal == os.Interrupt {
				continue
			}
		case <-check.C:
			if _, e := os.Lstat(s.file.Name() + ".stop"); errors.Is(e, os.ErrNotExist) {
				continue
			}
			fmt.Fprintln(os.Stderr, "\nArrêt demandé par cka stop.")
		}
		// Le shell interactif propage SIGHUP à ses jobs.
		if err = signalChild(c, syscall.SIGHUP); err != nil && !errors.Is(err, os.ErrProcessDone) {
			return err
		}
		select {
		case err = <-done:
			return err
		case <-time.After(4 * time.Second):
			if err = signalChild(c, syscall.SIGKILL); err != nil && !errors.Is(err, os.ErrProcessDone) {
				return err
			}
			return <-done
		}
	}
}
