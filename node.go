package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

func (r *request) node(args []string) error {
	l, s, live := r.lab, r.s, r.live
	action, n := args[0], args[1]
	if !s.Ready || s.Deleting {
		return errors.New("préparation incomplète")
	}
	repair := s.Changing != "" && s.Changing != n && action == "start"
	if s.Changing != "" && !repair && (s.Changing != n || (action != s.Action && action != "remove")) {
		return fmt.Errorf("terminer l’opération sur %s", s.Changing)
	}
	for _, id := range live {
		if strings.HasPrefix(id, "ssh-"+n+"-") {
			return fmt.Errorf("fermer la session SSH de %s", n)
		}
	}
	if action == "add" || action == "remove" || action == "reset" {
		if err := l.topologyReady(s, n); err != nil {
			return err
		}
	}
	if action == "add" {
		return l.add(s, n)
	}
	if !slices.Contains(s.Plan, n) {
		return fmt.Errorf("%s absent", n)
	}
	if action == "remove" || action == "reset" {
		if !worker(n) {
			return errors.New("retrait réservé aux workers, quorum protégé")
		}
		l.showIncident()
		fmt.Printf("%s/%s : perte du disque, des volumes locaux et des pods. Drainer le nœud au préalable.\n", l.profile(), n)
		if ok, err := r.confirm(action + " " + n); err != nil || !ok {
			return err
		}
		if err := l.topologyReady(s, n); err != nil {
			return err
		}
		if err := l.remove(s, n); err != nil {
			return err
		}
		if action == "reset" {
			return l.add(s, n)
		}
		return nil
	}
	if s.Changing != "" && !repair {
		return errors.New("opération de nœud incomplète")
	}
	if action != "start" {
		if err := l.halt(s, n); err != nil {
			return err
		}
		if action == "stop" {
			if worker(n) && l.profile() != "manual" && !s.Off["base"] {
				if err := l.lbRoute(s); err != nil {
					fmt.Println("Routage LoadBalancer :", err)
				}
			}
			return nil
		}
	}
	if err := l.boot(s, n, resumeNode); err != nil {
		return err
	}
	if err := l.address(s, n); err != nil {
		return err
	}
	delete(s.Off, n)
	if err := l.save(s); err != nil {
		return err
	}
	if s.VMs[n].Refresh {
		if err := l.access(s, ""); err != nil {
			return err
		}
		if err := l.save(s); err != nil {
			return err
		}
	}
	if (worker(n) || n == "base") && l.profile() != "manual" && !s.Off["base"] {
		return l.lbRoute(s)
	}
	return nil
}

func (l lab) halt(s *state, n string) error {
	v, err := l.inspect(s)
	if err != nil {
		return err
	}
	if v[n] != "Stopped" {
		if err = l.stopOne(n); err != nil {
			return l.remember(fmt.Errorf("arrêt %s : %w", n, err))
		}
	}
	v, err = l.inspect(s)
	if err != nil {
		return err
	}
	if v[n] != "Stopped" {
		return fmt.Errorf("%s encore %s", n, v[n])
	}
	s.Off[n] = true
	return l.save(s)
}

func (l lab) remove(s *state, n string) error {
	if l.profile() != "manual" {
		// Ne fermer ni l'ajout en attente ni la VM si l'objet Kubernetes est ambigu.
		if _, err := l.removalTarget(n, s.VMs[n]); err != nil {
			return err
		}
		if err := l.lbRouteExcept(s, n); err != nil {
			return err
		}
	}
	s.Changing = n
	s.Action = "remove"
	if err := l.save(s); err != nil {
		return err
	}
	v, err := l.inspect(s)
	if err != nil {
		return err
	}
	if v[n] != "" {
		if err = l.halt(s, n); err != nil {
			return err
		}
	}
	if l.profile() != "manual" {
		if err = l.deleteNode(n, s.VMs[n]); err != nil {
			return err
		}
	}
	if err = l.access(s, n); err != nil {
		return err
	}
	if v[n] != "" {
		if err = l.identify(s, n); err != nil {
			return err
		}
		if _, err = l.lima(2*time.Minute, nil, "delete", n); err != nil {
			return err
		}
	}
	if v, err = l.inspect(s); err != nil {
		return err
	}
	if v[n] != "" {
		return fmt.Errorf("%s toujours présent", n)
	}
	delete(s.Off, n)
	delete(s.VMs, n)
	if s.Pending == n {
		s.Pending = ""
	}
	s.Plan = slices.DeleteFunc(s.Plan, func(name string) bool { return name == n })
	s.Changing = ""
	s.Action = ""
	return l.save(s)
}

func (l lab) lbRouteExcept(s *state, n string) error {
	copy := *s
	copy.Changing = n
	return l.lbRoute(&copy)
}
