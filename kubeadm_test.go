package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func sample(t *testing.T, p string) (lab, *state) {
	t.Helper()
	l, err := openLab(t.Context(), t.TempDir(), p)
	if err != nil {
		t.Fatal(err)
	}
	s, err := l.load()
	if err != nil {
		t.Fatal(err)
	}
	for i, n := range s.Plan {
		s.VMs[n] = &machine{IP: fmt.Sprintf("192.168.104.%d", i+10)}
	}
	return l, s
}
func TestKubeadm(t *testing.T) {
	for _, p := range profiles {
		l, s := sample(t, p)
		for _, n := range s.Plan {
			if !kubeNode(n) {
				continue
			}
			cfg := l.initConfig(s)
			if n != "cp1" {
				join := []byte("--token abcdef.0123456789abcdef --discovery-token-ca-cert-hash sha256:" + strings.Repeat("1", 64))
				var err error
				cfg, err = l.joinConfig(s, n, join, []byte(strings.Repeat("a", 64)))
				if err != nil {
					t.Fatal(err)
				}
			}
			if !strings.Contains(cfg, l.endpoint(s)) || !strings.Contains(cfg, s.VMs[n].IP) {
				t.Fatal(n)
			}
			tool := os.Getenv("CKA_VALIDATE_KUBEADM")
			if p == "upgrade" {
				tool = os.Getenv("CKA_VALIDATE_OLD")
			}
			if tool != "" {
				path := l.path(n + ".yaml")
				if err := os.WriteFile(path, []byte(cfg), 0600); err != nil {
					t.Fatal(err)
				}
				if out, err := exec.Command(tool, "config", "validate", "--config", path).CombinedOutput(); err != nil {
					t.Fatal(n, err, string(out))
				}
			}
		}
	}
}
func TestNoInvalidCreds(t *testing.T) {
	if _, err := localConfig([]byte("{}"), "host"); err == nil {
		t.Fatal("configuration vide")
	}
	l, s := sample(t, "ha")
	if _, err := l.joinConfig(s, "cp2", nil, nil); err == nil {
		t.Fatal("secret absent")
	}
}
