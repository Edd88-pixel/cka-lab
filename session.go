package main

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"
)

type session struct {
	file *os.File
	conn net.Conn
}

func (s *session) close() {
	s.file.Close()
	if s.conn != nil {
		s.conn.Close()
	}
}

var sessionName = regexp.MustCompile(`^(shell|ssh-(base|lb1|cp[1-3]|worker[1-4]))-[0-9a-f]{32}\.live$`)

func (l lab) active() ([]string, error) {
	path := l.path("sessions")
	if err := checkDir(path); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	var active []string
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".live") {
			continue
		}
		if !sessionName.MatchString(e.Name()) || !e.Type().IsRegular() {
			return nil, fmt.Errorf("session étrangère, retrait refusé : %s", e.Name())
		}
		f, err := root.OpenFile(e.Name(), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return nil, err
		}
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		f.Close()
		if err == syscall.EWOULDBLOCK {
			active = append(active, e.Name())
			continue
		}
		if err != nil {
			return nil, err
		}
		if err = root.Remove(e.Name()); err != nil {
			return nil, err
		}
		if err = root.Remove(e.Name() + ".stop"); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return active, nil
}

func (l lab) interrupt(names []string) error {
	for _, name := range names {
		if err := atomicWrite(l.path("sessions", name+".stop"), nil, 0600); err != nil {
			return err
		}
	}
	return l.waitSessions()
}

func (l lab) waitSessions() error {
	deadline := time.Now().Add(10 * time.Second)
	for {
		remaining, err := l.active()
		if err != nil {
			return err
		}
		if len(remaining) == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%d session(s) encore actives", len(remaining))
		}
		select {
		case <-l.ctx.Done():
			return l.ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (l lab) connect() (net.Conn, error) {
	path := l.path("watch.sock")
	conn, err := net.DialTimeout("unix", path, time.Second)
	if err != nil {
		if !errors.Is(err, syscall.ECONNREFUSED) && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if err = l.spawn(path); err != nil {
			return nil, err
		}
		conn, err = net.DialTimeout("unix", path, 2*time.Second)
		if err != nil {
			return nil, err
		}
	}
	if err = conn.SetReadDeadline(time.Now().Add(8 * time.Second)); err != nil {
		conn.Close()
		return nil, err
	}
	var ack [1]byte
	if _, err = conn.Read(ack[:]); err != nil || ack[0] != 1 {
		conn.Close()
		return nil, fmt.Errorf("suivi indisponible, vérifier le port API du profil HA et %s", l.path("last-stop"))
	}
	return conn, nil
}

func (l lab) spawn(path string) error {
	if f, e := os.Lstat(path); e == nil {
		if f.Mode()&os.ModeSocket == 0 {
			return errors.New("chemin du socket occupé")
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return err
	}
	defer ln.Close()
	fd, err := ln.File()
	if err != nil {
		return err
	}
	defer fd.Close()
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "__watch", l.profile())
	cmd.Dir = l.root
	cmd.ExtraFiles = []*os.File{fd}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err = cmd.Start(); err != nil {
		return err
	}
	ln.SetUnlinkOnClose(false)
	return cmd.Process.Release()
}

func (l lab) register(kind string) (*session, error) {
	file, err := os.OpenFile(l.path("sessions", kind+"-"+randomID()+".live"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		file.Close()
		return nil, err
	}
	c, err := l.connect()
	if err != nil {
		file.Close()
		return nil, err
	}
	s := &session{file, c}
	if err = atomicWrite(l.path("auto"), []byte(randomID()), 0600); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}
