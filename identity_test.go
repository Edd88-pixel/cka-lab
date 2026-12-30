package main

import (
	"net"
	"os"
	"strings"
	"testing"
)

func TestIdentity(t *testing.T) {
	for _, file := range []string{"lima.yaml", "disk", "vz-identifier"} {
		t.Run(file, func(t *testing.T) {
			l := testLab(t)
			s, e := l.load()
			if e != nil {
				t.Fatal(e)
			}
			n := "worker1"
			dir := l.path("lima", n)
			if e = os.MkdirAll(dir, 0700); e != nil {
				t.Fatal(e)
			}
			for _, f := range []string{"lima.yaml", "disk", "vz-identifier"} {
				if e = atomicWrite(l.path("lima", n, f), []byte(l.renderVM(s.ID, n)), 0600); e != nil {
					t.Fatal(e)
				}
			}
			if l.identify(s, n) == nil {
				t.Fatal("adoption par nom")
			}
			s.Pending = n
			if e = l.identify(s, n); e != nil {
				t.Fatal(e)
			}
			if e = atomicWrite(l.path("lima", n, file), []byte("autre"), 0600); e != nil {
				t.Fatal(e)
			}
			if l.identify(s, n) == nil {
				t.Fatal("remplacement ignoré")
			}
		})
	}
}
func TestPreflight(t *testing.T) {
	l := testLab(t)
	if checkSpace(1, true) == nil || checkSpace(21<<30, true) != nil {
		t.Fatal("espace")
	}
	_, ip, _ := net.ParseCIDR("192.168.104.0/24")
	if overlap([]net.Addr{ip}) == nil {
		t.Fatal("conflit ignoré")
	}
	for _, n := range nodes {
		yaml := l.renderVM(randomID(), n)
		if strings.Contains(yaml, "@") || strings.Contains(yaml, "16443") != (n == "cp1") {
			t.Fatal(n)
		}
	}
}

func TestMissingStateOrForeignDirectory(t *testing.T) {
	l := testLab(t)
	s, e := l.load()
	if e != nil {
		t.Fatal(e)
	}
	n := "cp1"
	path := l.path("lima", n)
	if e = os.MkdirAll(path, 0700); e != nil {
		t.Fatal(e)
	}
	if _, e = l.load(); e == nil {
		t.Fatal("état manquant ignoré")
	}
	if l.checkDirectories(s) == nil {
		t.Fatal("adoption par nom")
	}
	s.Pending = n
	if e = l.checkDirectories(s); e != nil {
		t.Fatal(e)
	}
	if e = atomicWrite(l.path("lima", n, "lima.yaml"), []byte("# "+s.ID+"-"+n), 0600); e != nil {
		t.Fatal(e)
	}
	if l.identify(s, n) == nil {
		t.Fatal("simple ressemblance acceptée")
	}
}
