package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// Le descripteur 3 est créé par le parent sous le verrou global, avant détachement.
func watcher(p string) error {
	if !slices.Contains(profiles, p) {
		return errors.New("profil invalide")
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	if filepath.Base(dir) != p || filepath.Base(filepath.Dir(dir)) != ".cka-lab" {
		return errors.New("répertoire de suivi invalide")
	}
	l := lab{context.Background(), dir}
	fd := os.NewFile(3, "watch")
	if fd == nil {
		return errors.New("socket absent")
	}
	ln, err := net.FileListener(fd)
	fd.Close()
	if err != nil {
		return err
	}
	var finalLock *os.File
	defer func() {
		if finalLock != nil {
			finalLock.Close()
		}
	}()
	defer ln.Close()
	if ln.Addr().Network() != "unix" || ln.Addr().String() != l.path("watch.sock") {
		return errors.New("socket privé invalide")
	}
	socket, err := os.Lstat(l.path("watch.sock"))
	if err != nil {
		return err
	}
	defer l.unlinkSocket(socket)
	if p == "ha" {
		proxy, err := l.proxy()
		if err != nil {
			return l.remember(err)
		}
		defer proxy.Close()
	}
	events := make(chan struct{}, 1)
	go accept(ln, events)
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	var since time.Time
	var generation string
	for {
		select {
		case <-events:
			since = time.Time{}
		case <-ticker.C:
		}
		ctx, cancel := context.WithTimeout(l.ctx, 120*time.Millisecond)
		f, err := lock(ctx, l.shared())
		cancel()
		if errors.Is(err, context.DeadlineExceeded) {
			continue
		}
		if err != nil {
			return l.remember(err)
		}
		if err = l.watchScope(); err != nil {
			finalLock = f
			return err
		}
		names, err := l.active()
		if err != nil {
			finalLock = f
			return l.remember(err)
		}
		b, err := os.ReadFile(l.path("auto"))
		if errors.Is(err, os.ErrNotExist) && len(names) == 0 {
			finalLock = f
			return nil
		}
		if err != nil {
			finalLock = f
			return l.remember(err)
		}
		if len(names) > 0 {
			since = time.Time{}
		} else if since.IsZero() || generation != string(b) {
			since = time.Now()
			generation = string(b)
		} else if time.Since(since) >= 5*time.Second {
			finalLock = f
			return l.automatic()
		}
		f.Close()
	}
}

func accept(ln net.Listener, events chan<- struct{}) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer conn.Close()
			if _, err := conn.Write([]byte{1}); err == nil {
				io.Copy(io.Discard, conn)
			}
			select {
			case events <- struct{}{}:
			default:
			}
		}()
	}
}

func (l lab) automatic() error {
	if err := l.watchScope(); err != nil {
		return err
	}
	// Consommer le marqueur sous verrou avant d'agir. Une confirmation ouverte
	// pendant le délai de grâce devient caduque, même si l'arrêt échoue.
	if err := l.removeMarker("auto"); err != nil {
		return l.remember(err)
	}
	s, err := l.load()
	if err == nil && (len(s.VMs) > 0 || s.Pending != "") {
		err = l.stopVMs(s)
	}
	if err != nil {
		return l.remember(err)
	}
	// Un passage du suivi ne vaut pas acquittement d'un incident précédent.
	return nil
}

func (l lab) remember(err error) error {
	return errors.Join(err, atomicWrite(l.path("last-stop"), []byte(diagnostic(err.Error())), 0600))
}

func (l lab) removeMarker(name string) error {
	if err := os.Remove(l.path(name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("nettoyage %s : %w", name, err)
	}
	return nil
}
