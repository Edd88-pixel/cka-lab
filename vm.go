package main

import (
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"syscall"
	"time"
)

//go:embed assets/lima.yaml
var templateVM string

type bootMode int

const (
	createOrResume bootMode = iota
	resumeNode
	rescueSSH
)

func (l lab) boot(s *state, n string, mode bootMode) error {
	if s.Deleting {
		return errors.New("suppression interrompue : reprendre avec cka destroy")
	}
	v, err := l.inspect(s)
	if err != nil {
		return err
	}
	if v[n] == "" {
		if s.VMs[n] != nil {
			return fmt.Errorf("%s manquant : recréation refusée", n)
		}
		if mode != createOrResume || (s.Ready && s.Changing != n) {
			return fmt.Errorf("%s absent : cka start", n)
		}
		s.Pending = n
		if err = l.save(s); err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "Création de", n)
		input := strings.NewReader(l.renderVM(s.ID, n))
		if _, err = l.lima(25*time.Minute, input, "create", "--name="+n, "-"); err != nil {
			return fmt.Errorf("création %s : %w", n, err)
		}
		if v, err = l.inspect(s); err != nil {
			return err
		}
	}
	if err = l.save(s); err != nil {
		return err
	}
	if v[n] == "Stopped" {
		if err = l.freePort(n); err != nil {
			if mode != rescueSSH {
				return err
			}
			fmt.Fprintln(os.Stderr, "Accès SSH de secours. Libérer le port puis redémarrer le nœud pour rétablir le transfert :", err)
		}
		fmt.Fprintln(os.Stderr, "Démarrage de", n)
		if _, err = l.lima(18*time.Minute, nil, "start", "--timeout=15m", n); err != nil {
			return fmt.Errorf("démarrage %s : %w", n, err)
		}
		if v, err = l.inspect(s); err != nil {
			return err
		}
	}
	if v[n] != "Running" {
		return fmt.Errorf("%s : état Lima %q", n, v[n])
	}
	return l.save(s)
}

// Lima 2.2.1 peut renvoyer zéro après un arrêt forcé. Le pilote VZ peut
// aussi écrire une erreur fatale après l'événement de fin du hostagent.
var stopFailure = regexp.MustCompile(`(?i)(forcibly killing QEMU|after killing forcibly|vz timeout while waiting for stop status|CanRequestStop is not supported|level=(error|fatal|panic)\b|"level"\s*:\s*"(error|fatal|panic)")`)

func stopReport(data []byte) error {
	if stopFailure.Match(data) {
		return errors.New("Lima signale un arrêt forcé ou une erreur du pilote. Vérifier le disque avant de poursuivre")
	}
	return nil
}

func (l lab) stopOne(n string) error {
	log := l.path("lima", n, "ha.stderr.log")
	var f *os.File
	var offset int64
	if _, err := inode(log, false); err == nil {
		f, err = os.OpenFile(log, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		defer f.Close()
		if offset, err = f.Seek(0, io.SeekEnd); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := l.lima(7*time.Minute, nil, "stop", n); err != nil {
		return err
	}
	if f == nil {
		return nil
	}
	// Ne consulter que les nouvelles lignes, sans jamais exposer le contenu du journal.
	st, err := f.Stat()
	if err != nil {
		return err
	}
	const maxLog = 4 << 20
	if st.Size() < offset || st.Size()-offset > maxLog {
		return errors.New("journal d'arrêt Lima incomplet ou anormalement volumineux")
	}
	data, err := io.ReadAll(io.LimitReader(f, st.Size()-offset))
	if err != nil {
		return err
	}
	return stopReport(data)
}

func (l lab) stopVMs(s *state) error {
	v, err := l.inspect(s)
	if err != nil {
		return err
	}
	var issues []error
	for _, n := range shutdown {
		if v[n] == "" || v[n] == "Stopped" {
			continue
		}
		if err = l.identify(s, n); err != nil {
			return err
		}
		if err = l.stopOne(n); err != nil {
			issues = append(issues, fmt.Errorf("arrêt %s : %w", n, err))
		}
	}
	v, err = l.inspect(s)
	if err != nil {
		return errors.Join(append(issues, err)...)
	}
	for n, status := range v {
		if status != "Stopped" {
			issues = append(issues, fmt.Errorf("%s reste %s", n, status))
		}
	}
	if len(issues) > 0 {
		return errors.Join(issues...)
	}
	return l.wait("arrêt du réseau Lima", 10*time.Second, l.networkStopped)
}

func (l lab) destroy(s *state) error {
	before, err := available(l.root)
	if err != nil {
		return err
	}
	if err = l.stopVMs(s); err != nil {
		return l.remember(err)
	}
	s.Deleting = true
	if err = l.save(s); err != nil {
		return err
	}
	for _, n := range shutdown {
		v, e := l.inspect(s)
		if e != nil {
			return e
		}
		if v[n] != "" {
			if v[n] != "Stopped" {
				return fmt.Errorf("%s non arrêté", n)
			}
			if _, err = l.lima(2*time.Minute, nil, "delete", n); err != nil {
				return fmt.Errorf("suppression %s : %w", n, err)
			}
			v, e = l.inspect(s)
			if e != nil {
				return e
			}
			if v[n] != "" {
				return fmt.Errorf("%s toujours présent", n)
			}
		}
		delete(s.VMs, n)
		if err = l.save(s); err != nil {
			return err
		}
	}
	v, err := l.inspect(s)
	if err != nil {
		return err
	}
	if len(v) != 0 {
		return fmt.Errorf("VM restantes : %v", v)
	}
	for _, file := range append(accessFiles, "last-stop", "state.json") {
		if err = os.Remove(l.path(file)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	after, err := available(l.root)
	if err != nil {
		return err
	}
	fmt.Printf("VM et disques absents. Variation de l’espace libre : %+.2f Gio (caches conservés).\n", float64(after-before)/(1<<30))
	return nil
}
