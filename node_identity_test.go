package main

import (
	"encoding/json"
	"testing"
)

func TestNodeIdentity(t *testing.T) {
	var node kubeObject
	const input = `{"metadata":{"name":"worker3","uid":"original"},"status":{"addresses":[{"type":"InternalIP","address":"192.168.104.45"}],"conditions":[{"type":"Ready","status":"True"}]}}`
	if e := json.Unmarshal([]byte(input), &node); e != nil {
		t.Fatal(e)
	}
	m := &machine{Joined: true, UID: "original", IP: "192.168.104.45"}
	if !node.matches("worker3", m) || !node.isReady() {
		t.Fatal("objet valide refusé")
	}
	for _, other := range []*machine{nil, {IP: m.IP, UID: m.UID}, {Joined: true, IP: m.IP, UID: "autre"}, {Joined: true, IP: "192.168.104.5", UID: m.UID}} {
		if node.matches("worker3", other) {
			t.Fatal("objet non vérifié accepté")
		}
	}
	node.Status.Conditions[0].Status = "Unknown"
	if node.isReady() || node.matches("worker4", m) {
		t.Fatal("nœud indisponible ou homonyme accepté")
	}
}

func TestInterruptedAdmissionDoesNotAuthorizeRemoval(t *testing.T) {
	const name = "worker3"
	m := &machine{Joined: true, IP: "192.168.104.43"}
	var o kubeObject
	o.Metadata.Name, o.Metadata.UID = name, "initial"
	o.Status.Addresses = append(o.Status.Addresses, struct{ Type, Address string }{"InternalIP", m.IP})
	if removalAllowed(name, m, &o) == nil || removalAllowed(name, nil, &o) == nil {
		t.Fatal("adoption d'un objet par nom ou IP")
	}
	if removalAllowed(name, nil, nil) != nil {
		t.Fatal("abandon d'un ajout sans objet bloqué")
	}
	m.UID = o.Metadata.UID
	if err := removalAllowed(name, m, &o); err != nil {
		t.Fatal(err)
	}
	o.Metadata.UID = "remplacement"
	if removalAllowed(name, m, &o) == nil {
		t.Fatal("remplacement accepté")
	}
}

func TestAddNotReady(t *testing.T) {
	const n = "worker3"
	m := &machine{Prepared: true, IP: "192.168.104.32"}
	var o kubeObject
	o.Metadata.Name = n
	o.Metadata.UID = "premier"
	o.Status.Addresses = append(o.Status.Addresses, struct{ Type, Address string }{"InternalIP", m.IP})
	o.Status.NodeInfo.MachineID = randomID()
	if confirmJoin(n, m, &o, randomID()) == nil || m.Joined || m.UID != "" {
		t.Fatal("identité machine non contrôlée")
	}
	if err := confirmJoin(n, m, &o, o.Status.NodeInfo.MachineID); err != nil {
		t.Fatal(err)
	}
	if o.isReady() || !m.Joined || m.UID != "premier" || removalAllowed(n, m, &o) != nil {
		t.Fatal("UID perdu avant Ready")
	}
	s := &state{Plan: []string{"worker1", "worker2", n}, VMs: map[string]*machine{n: m}, Off: map[string]bool{"worker1": true, "worker2": true}, Changing: n}
	if s.routeWorker() != "" {
		t.Fatal("route prématurée")
	}
	s.Changing = ""
	if s.routeWorker() != m.IP {
		t.Fatal("nouveau worker ignoré")
	}
	o.Metadata.UID = "autre"
	if confirmJoin(n, m, &o, o.Status.NodeInfo.MachineID) == nil || m.UID != "premier" {
		t.Fatal("remplacement accepté")
	}
}
