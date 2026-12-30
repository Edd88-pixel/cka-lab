package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

var profiles = []string{"standard", "manual", "upgrade", "ha"}
var nodes = []string{"base", "lb1", "cp1", "cp2", "cp3", "worker1", "worker2", "worker3", "worker4"}
var shutdown = []string{"worker4", "worker3", "worker2", "worker1", "cp3", "cp2", "cp1", "lb1", "base"}

func (l lab) profile() string { return filepath.Base(l.root) }
func (l lab) shared(parts ...string) string {
	return filepath.Join(filepath.Dir(l.root), filepath.Join(parts...))
}
func (l lab) version() string {
	if l.profile() == "upgrade" {
		return "v1.36.8"
	}
	return "v1.37.4"
}

func (l lab) initial() []string {
	if l.profile() == "ha" {
		return slices.Clone(nodes[:7])
	}
	return []string{"base", "cp1", "worker1", "worker2"}
}

func (s *state) validate(l lab) error {
	if s.Pending != "" && !slices.Contains(s.Plan, s.Pending) {
		return fmt.Errorf("création hors plan")
	}
	if (s.Changing == "" && s.Action != "") || (s.Changing != "" && s.Action != "add" && s.Action != "remove") {
		return fmt.Errorf("opération interrompue invalide")
	}
	if len(s.Plan) == 0 || s.Off == nil {
		return fmt.Errorf("plan absent")
	}
	seen := map[string]bool{}
	for _, n := range s.Plan {
		if !slices.Contains(nodes, n) || seen[n] || (!worker(n) && !slices.Contains(l.initial(), n)) {
			return fmt.Errorf("plan invalide : %s", n)
		}
		if s.Ready && !s.Deleting && s.VMs[n] == nil && s.Changing != n {
			return fmt.Errorf("%s manquant : recréation refusée", n)
		}
		seen[n] = true
	}
	for _, n := range l.initial() {
		if !worker(n) && !seen[n] {
			return fmt.Errorf("infrastructure incomplète : %s", n)
		}
	}
	for n := range s.VMs {
		if !seen[n] {
			return fmt.Errorf("VM hors plan : %s", n)
		}
	}
	if s.Changing != "" && (!worker(s.Changing) || !seen[s.Changing]) {
		return fmt.Errorf("opération de nœud invalide")
	}
	return nil
}

func worker(n string) bool   { return strings.HasPrefix(n, "worker") }
func control(n string) bool  { return strings.HasPrefix(n, "cp") }
func kubeNode(n string) bool { return worker(n) || control(n) }

func (l lab) forward(n string) (int, int) {
	if l.profile() == "ha" {
		switch n {
		case "lb1":
			return 8443, 16444
		case "base":
			return 8443, 16445
		}
	} else if n == "cp1" {
		return 6443, 16443
	}
	return 0, 0
}

func (l lab) renderVM(id, n string) string {
	ram := "2"
	if control(n) {
		ram = "4"
		if l.profile() == "ha" {
			ram = "3"
		}
	}
	if n == "lb1" {
		ram = "1"
	}
	api := ""
	if guest, host := l.forward(n); host != 0 {
		api = fmt.Sprintf("  - guestPort: %d\n    proto: tcp\n    static: true\n    hostIP: \"127.0.0.1\"\n    hostPort: %d\n", guest, host)
	}
	return strings.NewReplacer("@TAG@", id+"-"+n, "@RAM@", ram, "@API@", api).Replace(templateVM)
}
