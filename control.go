package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

func selectLab(ctx context.Context, root, p, op string) (lab, error) {
	path := filepath.Join(root, "current")
	data, err := os.ReadFile(path)
	current := string(data)
	if errors.Is(err, os.ErrNotExist) {
		current = "standard"
	} else if err != nil {
		return lab{}, err
	}
	if !slices.Contains(profiles, current) {
		return lab{}, errors.New("profil courant illisible")
	}
	if p == "" {
		p = current
	}
	l, err := openLab(ctx, root, p)
	if err != nil {
		return l, err
	}
	if op != "start" && op != "reset" && op != "ssh" {
		return l, nil
	}
	for _, other := range profiles {
		if other == p {
			continue
		}
		if _, e := os.Lstat(filepath.Join(root, other)); errors.Is(e, os.ErrNotExist) {
			continue
		}
		prev, e := openLab(ctx, root, other)
		if e != nil {
			return l, e
		}
		names, e := prev.active()
		if e != nil {
			return l, e
		}
		if len(names) > 0 {
			return l, fmt.Errorf("sessions actives sur %s, les fermer d’abord", other)
		}
		s, e := prev.load()
		if e != nil {
			return l, e
		}
		if len(s.VMs) == 0 && s.Pending == "" {
			continue
		}
		v, e := prev.inspect(s)
		if e != nil {
			return l, e
		}
		for n, status := range v {
			if status != "Stopped" {
				return l, fmt.Errorf("%s/%s %s : cka --profile %s stop avant de changer", other, n, status, other)
			}
		}
	}
	if op == "reset" || op == "ssh" {
		return l, nil
	}
	return l, atomicWrite(path, []byte(p), 0600)
}

func (l lab) ask(action string) bool {
	fmt.Printf("Saisir %s pour confirmer, Entrée pour annuler : ", action)
	reply := make(chan string, 1)
	go func() {
		line, e := bufio.NewReader(os.Stdin).ReadString('\n')
		if e != nil {
			line = ""
		}
		reply <- line
	}()
	var line string
	select {
	case <-l.ctx.Done():
		return false
	case line = <-reply:
	}
	if strings.TrimSpace(line) != action {
		fmt.Println("Annulé.")
		return false
	}
	return true
}

func (r *request) erase() (bool, error) {
	l, s, live, op := r.lab, r.s, r.live, r.op
	if len(live) > 0 {
		return false, fmt.Errorf("fermer les %d sessions de %s avant %s", len(live), l.profile(), op)
	}
	v, err := l.inspect(s)
	if err != nil {
		return false, err
	}
	l.showIncident()
	fmt.Printf("%s • %s • %s\nVM : %v\nPerte des disques, volumes, déploiements et accès du lab.\n", op, l.profile(), l.path("lima"), v)
	if ok, err := r.confirm(op + " " + l.profile()); err != nil || !ok {
		return false, err
	}
	if err = l.removeMarker("auto"); err != nil {
		return false, err
	}
	if err = l.destroy(s); err != nil {
		return false, err
	}
	if op == "reset" {
		err = atomicWrite(l.shared("current"), []byte(l.profile()), 0600)
	}
	return true, err
}

func (r *request) stop() error {
	l, s, live := r.lab, r.s, r.live
	if len(live) > 0 {
		fmt.Printf("%s • %d sessions à interrompre : %s\n", l.profile(), len(live), strings.Join(live, ", "))
		if ok, err := r.confirm("stop " + l.profile()); err != nil || !ok {
			return err
		}
		if err := l.interrupt(live); err != nil {
			return err
		}
	}
	err := l.stopVMs(s)
	// En cas d'interruption, laisser le suivi terminer dès la libération du verrou.
	if l.ctx.Err() == nil {
		err = errors.Join(err, l.removeMarker("auto"))
	}
	if err != nil {
		return l.remember(err)
	}
	if err = l.removeMarker("last-stop"); err != nil {
		return err
	}
	fmt.Println("Arrêt vérifié •", l.profile())
	return nil
}

func (l lab) showIncident() {
	path := l.path("last-stop")
	if _, err := inode(path, false); err == nil {
		if b, err := os.ReadFile(path); err == nil {
			fmt.Println("Dernier incident •", diagnostic(string(b)))
		}
	}
}

func (l lab) status(s *state, live []string) error {
	fmt.Printf("Profil %s • %d session(s) active(s)\n", l.profile(), len(live))
	for _, id := range live {
		fmt.Println(" ", id)
	}
	l.showIncident()
	if s.Deleting {
		fmt.Println("Suppression incomplète • cka destroy")
	}
	if s.Changing != "" {
		fmt.Printf("Opération sur %s incomplète • reprendre la commande de nœud\n", s.Changing)
	}
	if len(s.VMs) == 0 && s.Pending == "" {
		fmt.Println("Aucune VM enregistrée.")
		return nil
	}
	v, err := l.inspect(s)
	if err != nil {
		return err
	}
	running := false
	for _, n := range s.Plan {
		status := v[n]
		if status == "" {
			status = "absent"
		}
		if status == "Running" {
			running = true
		}
		ip := ""
		if m := s.VMs[n]; m != nil {
			ip = m.IP
		}
		if s.Off[n] {
			status += " (arrêt volontaire)"
		}
		fmt.Printf("%-8s %-16s %-30s cka ssh %s\n", n, ip, status, n)
	}
	if !running {
		fmt.Println("API hors ligne • toutes les VM sont éteintes ou indisponibles.")
		return l.networkStopped()
	}
	if l.profile() == "manual" && s.AdminSHA == "" {
		fmt.Println("API non configurée • cka config après kubeadm init")
		return nil
	}
	if err = l.api(); err != nil {
		return err
	}
	fmt.Println("API disponible")
	out, err := l.kube(nil, "get", "nodes", "-o", "wide", "--request-timeout=5s")
	fmt.Print(string(out))
	return err
}

func (r *request) importConfig() error {
	l, s := r.lab, r.s
	if !s.Ready {
		return errors.New("préparation incomplète")
	}
	if ok, err := r.confirm("config " + l.profile()); err != nil || !ok {
		return err
	}
	if err := l.credentials(s); err != nil {
		return err
	}
	return l.wait("configuration de l’API", 15*time.Second, l.api)
}
