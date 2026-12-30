package main

import (
	"fmt"
	"strings"
	"time"
)

func (l lab) wait(step string, limit time.Duration, f func() error) error {
	end := time.Now().Add(limit)
	for {
		err := f()
		if err == nil {
			return nil
		}
		if time.Now().After(end) {
			return fmt.Errorf("%s : délai %s dépassé : %w", step, limit, err)
		}
		select {
		case <-l.ctx.Done():
			return l.ctx.Err()
		case <-time.After(4 * time.Second):
		}
	}
}

func (l lab) bootstrap(s *state) error {
	if err := l.enroll(s, "cp1"); err != nil {
		return err
	}
	if err := l.credentials(s); err != nil {
		return err
	}
	if err := l.wait("API Kubernetes", 2*time.Minute, l.api); err != nil {
		return err
	}
	fmt.Println("Réseau • Calico VXLAN")
	if err := l.manifest("calico"); err != nil {
		return fmt.Errorf("Calico : %w", err)
	}
	for _, n := range s.Plan {
		if kubeNode(n) && n != "cp1" {
			if err := l.enroll(s, n); err != nil {
				return err
			}
		}
	}
	if err := l.wait("nœuds Ready", 8*time.Minute, func() error {
		if err := l.approve(s); err != nil {
			return err
		}
		return l.ready(s)
	}); err != nil {
		return err
	}
	if err := l.rollout("kube-system", "deployment/coredns"); err != nil {
		return err
	}
	if err := l.wait("résolution DNS", 90*time.Second, func() error {
		data, err := l.guest("worker1", nil, "dig", "+tries=1", "+time=3", "+short", "@10.96.0.10", "kubernetes.default.svc.cluster.local", "A")
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(data)) != "10.96.0.1" {
			return fmt.Errorf("résolution Kubernetes inattendue")
		}
		return nil
	}); err != nil {
		return err
	}
	if err := l.addons(s); err != nil {
		return err
	}
	return nil
}

func resumedMetrics(plan []string, report []byte) error {
	measured := make(map[string]bool)
	for row := range strings.Lines(string(report)) {
		// kubectl top nodes sans en-tête fournit nom, CPU, %, mémoire, %.
		if fields := strings.Fields(row); len(fields) >= 5 && !strings.Contains(row, "<unknown>") {
			measured[fields[0]] = true
		}
	}
	for _, n := range plan {
		if kubeNode(n) && !measured[n] {
			return fmt.Errorf("mesures indisponibles sur %s", n)
		}
	}
	return nil
}

func (l lab) resume(s *state, cold bool) error {
	if err := l.wait("reprise de l’API", 60*time.Second, l.api); err != nil {
		return err
	}
	if cold {
		fmt.Println("Reprise • attente des nœuds et de leurs métriques")
	}
	return l.wait("reprise des nœuds", 90*time.Second, func() error {
		if err := l.ready(s); err != nil || !cold {
			return err
		}
		// Le dernier état Ready peut précéder le retour du réseau et de Metrics Server.
		data, err := l.kube(nil, "top", "nodes", "--no-headers", "--request-timeout=5s")
		if err != nil {
			return err
		}
		return resumedMetrics(s.Plan, data)
	})
}

func (l lab) start(s *state) error {
	if s.Deleting {
		return fmt.Errorf("suppression en cours : cka destroy")
	}
	if s.Changing != "" {
		fmt.Printf("Opération interrompue • reprendre avec cka node %s %s\n", s.Action, s.Changing)
	}
	v, err := l.inspect(s)
	if err != nil {
		return err
	}
	if err = l.preflight(s, v); err != nil {
		return err
	}
	for _, t := range tools[1:] {
		if err = l.ensure(t); err != nil {
			return err
		}
	}
	if err = l.infrastructure(s); err != nil {
		return err
	}
	if s.Ready {
		if s.Changing != "" || s.Off["cp1"] && l.profile() != "ha" {
			return nil
		}
		if l.profile() != "manual" {
			if err = l.resume(s, v["cp1"] == "Stopped" && len(s.Off) == 0); err != nil {
				fmt.Println("Diagnostic •", err)
			}
		}
		return nil
	}
	if l.profile() != "manual" {
		if err = l.bootstrap(s); err != nil {
			return err
		}
	}
	if l.profile() == "manual" {
		if err = atomicWrite(l.path("config"), []byte(waitingConfig), 0600); err != nil {
			return err
		}
	}
	s.Ready = true
	return l.save(s)
}
