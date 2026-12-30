package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"
)

type kubeObject struct {
	Metadata struct{ Name, UID string }
	Status   struct {
		NodeInfo   struct{ MachineID string }
		Addresses  []struct{ Type, Address string }
		Conditions []struct{ Type, Status string }
	}
}

func (o kubeObject) matches(name string, m *machine) bool {
	if m == nil || !m.Joined || o.Metadata.Name != name || o.Metadata.UID == "" || m.IP == "" {
		return false
	}
	if m.UID != "" && o.Metadata.UID != m.UID {
		return false
	}
	for _, a := range o.Status.Addresses {
		if a.Type == "InternalIP" && a.Address == m.IP {
			return true
		}
	}
	return false
}

func (o kubeObject) isReady() bool {
	for _, cond := range o.Status.Conditions {
		if cond.Type == "Ready" {
			return cond.Status == "True"
		}
	}
	return false
}

func (l lab) ready(s *state) error {
	data, err := l.kube(nil, "get", "nodes", "-o", "json", "--request-timeout=8s")
	if err != nil {
		return err
	}
	var list struct{ Items []kubeObject }
	if err = json.Unmarshal(data, &list); err != nil {
		return err
	}
	found := map[string]kubeObject{}
	for _, o := range list.Items {
		found[o.Metadata.Name] = o
	}
	dirty := false
	for _, n := range s.Plan {
		if !kubeNode(n) || s.Off[n] {
			continue
		}
		o, m := found[n], s.VMs[n]
		if !o.matches(n, m) {
			return fmt.Errorf("%s absent ou identité Kubernetes différente (cka ssh %s)", n, n)
		}
		if !o.isReady() {
			return fmt.Errorf("%s non Ready (cka ssh %s)", n, n)
		}
		if m.UID == "" {
			if s.Ready {
				return fmt.Errorf("identité Kubernetes inconnue : %s", n)
			}
			dirty = true
		}
	}
	if dirty {
		for n, o := range found {
			if m := s.VMs[n]; !s.Off[n] && o.matches(n, m) && kubeNode(n) {
				m.UID = o.Metadata.UID
			}
		}
		return l.save(s)
	}
	return nil
}

func (l lab) nodeObject(n string) (*kubeObject, error) {
	data, err := l.kube(nil, "get", "node", n, "--ignore-not-found", "-o", "json", "--request-timeout=8s")
	if err != nil || len(bytes.TrimSpace(data)) == 0 {
		return nil, err
	}
	var o kubeObject
	if err = json.Unmarshal(data, &o); err != nil {
		return nil, err
	}
	return &o, nil
}

func removalAllowed(n string, m *machine, o *kubeObject) error {
	if o == nil {
		return nil
	}
	if !o.matches(n, m) || m.UID == "" {
		return fmt.Errorf("suppression refusée : identité Kubernetes non établie pour %s, vérifier l’UID et l’IP avant de reprendre", n)
	}
	return nil
}

func (l lab) removalTarget(n string, m *machine) (*kubeObject, error) {
	o, err := l.nodeObject(n)
	if err != nil {
		return nil, err
	}
	return o, removalAllowed(n, m, o)
}

// La précondition est vérifiée par l'API, même si le nom est réutilisé entre GET et DELETE.
func (l lab) deleteNode(n string, m *machine) error {
	o, err := l.removalTarget(n, m)
	if err != nil || o == nil {
		return err
	}
	body, err := json.Marshal(map[string]any{"apiVersion": "v1", "kind": "DeleteOptions", "preconditions": map[string]string{"uid": m.UID}})
	if err != nil {
		return err
	}
	if _, err = l.kube(bytes.NewReader(body), "delete", "--raw", "/api/v1/nodes/"+n, "-f", "-"); err != nil {
		return err
	}
	return l.wait("retrait Kubernetes de "+n, 30*time.Second, func() error {
		o, err := l.nodeObject(n)
		if err != nil {
			return err
		}
		if o != nil {
			return fmt.Errorf("objet Node %s toujours présent", n)
		}
		return nil
	})
}
