package main

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Un worker peut avoir rejoint avant que le processus côté Mac ne soit
// interrompu. Une correspondance de nom ou d'adresse seule ne suffit pas.
func confirmJoin(n string, m *machine, o *kubeObject, guestID string) error {
	if m == nil || !m.Prepared || o == nil || len(guestID) != 32 || o.Status.NodeInfo.MachineID != guestID {
		return fmt.Errorf("%s : identité de la VM absente ou différente de l’objet Node", n)
	}
	probe := *m
	probe.Joined = true
	if !o.matches(n, &probe) {
		return fmt.Errorf("%s : identité Kubernetes différente", n)
	}
	m.Joined = true
	m.UID = o.Metadata.UID
	return nil
}

func (l lab) recordWorker(s *state, n string, beforeJoin bool) error {
	m := s.VMs[n]
	o, err := l.nodeObject(n)
	if err != nil {
		return err
	}
	if o == nil {
		if beforeJoin && !m.Joined && m.UID == "" {
			return nil
		}
		return fmt.Errorf("objet Node %s absent", n)
	}
	if m.UID != "" && o.matches(n, m) {
		return nil
	}
	proof, err := l.guest(n, nil, "bash", "-ec", "test -f /opt/cka/joined && cat /etc/machine-id")
	if err != nil {
		return fmt.Errorf("objet Node %s déjà présent, vérifier la jonction : %w", n, err)
	}
	if err = confirmJoin(n, m, o, strings.TrimSpace(string(proof))); err != nil {
		return err
	}
	// L'UID doit survivre à une panne de réseau ou à un autre nœud NotReady.
	return l.save(s)
}

func (l lab) add(s *state, n string) error {
	if !worker(n) {
		return fmt.Errorf("ajout réservé aux workers worker1 à worker4")
	}
	if s.Changing == "" && slices.Contains(s.Plan, n) {
		return fmt.Errorf("%s déjà présent", n)
	}
	if l.profile() != "manual" && s.VMs[n] == nil {
		o, err := l.nodeObject(n)
		if err != nil {
			return err
		}
		if o != nil {
			return fmt.Errorf("objet Node %s déjà présent, ajout refusé", n)
		}
	}
	if s.Changing == "" {
		s.Plan = append(s.Plan, n)
		s.Changing, s.Action = n, "add"
		if err := l.save(s); err != nil {
			return err
		}
	}
	if err := l.boot(s, n, createOrResume); err != nil {
		return err
	}
	if err := l.address(s, n); err != nil {
		return err
	}
	if err := l.prepare(s, n); err != nil {
		return err
	}
	if l.profile() != "manual" {
		if err := l.recordWorker(s, n, true); err != nil {
			return err
		}
	}
	if err := l.access(s, ""); err != nil {
		return err
	}
	if l.profile() != "manual" {
		if err := l.enroll(s, n); err != nil {
			return err
		}
		if err := l.wait("jonction "+n, 6*time.Minute, func() error {
			if s.VMs[n].UID == "" {
				if err := l.recordWorker(s, n, false); err != nil {
					return err
				}
			}
			if err := l.approve(s); err != nil {
				return err
			}
			return l.ready(s)
		}); err != nil {
			return err
		}
	}
	s.Changing, s.Action = "", ""
	if l.profile() != "manual" {
		if err := l.lbRoute(s); err != nil {
			return err
		}
	}
	return l.save(s)
}
