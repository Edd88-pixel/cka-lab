package main

import (
	"net"
	"os"
	"testing"
)

func TestSessionPath(t *testing.T) {
	l := testLab(t)
	p := l.path("config")
	if l.sessionFile() == nil {
		t.Fatal("fichier absent ignoré")
	}
	outside := l.shared("ordinaire")
	if err := os.WriteFile(outside, []byte("intact"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, link := range []func(string, string) error{os.Link, os.Symlink} {
		if err := link(outside, p); err != nil {
			t.Fatal(err)
		}
		if l.sessionFile() == nil {
			t.Fatal("lien accepté")
		}
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(p, []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := l.sessionFile(); err != nil {
		t.Fatal(err)
	}
}

func TestSessionCluster(t *testing.T) {
	const valid = `{"server":"https://127.0.0.1:16443","certificate-authority-data":"Y2E="}`
	view := func(s string) []byte {
		return []byte(`{"contexts":[{"context":{"namespace":"projet"}}],"clusters":[{"cluster":` + s + `}]}`)
	}
	if !sameCluster(view(valid), view(valid)) {
		t.Fatal("namespace local refusé")
	}
	for _, other := range []string{`{}`, `{"server":"https://localhost:16443","certificate-authority-data":"Y2E="}`,
		`{"server":"https://127.0.0.1:16443","certificate-authority-data":"YWJj"}`,
		`{"server":"https://127.0.0.1:16443","certificate-authority-data":"Y2E=","proxy-url":"http://other"}`,
		`{"server":"https://127.0.0.1:16443","certificate-authority-data":"Y2E=","insecure-skip-tls-verify":true}`} {
		if sameCluster(view(valid), view(other)) {
			t.Fatal("cluster non vérifié accepté")
		}
	}
}

func TestUsernetWithoutPID(t *testing.T) {
	// Garder le chemin AF_UNIX court, y compris sous TMPDIR sur macOS.
	d, err := os.MkdirTemp("/tmp", "cka-socket-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(d)
	l := lab{t.Context(), d}
	socket := l.path("lima", "_networks", "user-v2", "user-v2_ep.sock")
	if err = os.MkdirAll(l.path("lima", "_networks", "user-v2"), 0700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	if l.networkStopped() == nil {
		ln.Close()
		t.Fatal("socket actif ignoré")
	}
	if err = ln.Close(); err != nil {
		t.Fatal(err)
	}
	if err = l.networkStopped(); err != nil {
		t.Fatal(err)
	}
}

func TestPreparedProofsRequired(t *testing.T) {
	l := testLab(t)
	s, err := l.load()
	if err != nil {
		t.Fatal(err)
	}
	m := &machine{Dir: 2, YAML: "marqueur", Prepared: true}
	s.VMs["cp1"] = m
	for _, variant := range []int{1, 2} {
		m.Disk, m.VZ = 3, "vz"
		if variant == 1 {
			m.Disk = 0
		} else {
			m.VZ = ""
		}
		if err = l.save(s); err != nil {
			t.Fatal(err)
		}
		if _, err = l.load(); err == nil {
			t.Fatal("preuve manquante")
		}
	}
}

func TestDriverProbe(t *testing.T) {
	l, err := openLab(t.Context(), t.TempDir(), "manual")
	if err != nil {
		t.Fatal(err)
	}
	if err = privateDir(l.shared("bin")); err != nil {
		t.Fatal(err)
	}
	path := l.shared("bin", "limactl")
	for _, drivers := range []struct {
		output string
		ok     bool
	}{
		{"qemu", false}, {"qemu vz-test", false}, {"qemu vz", true}, {"vz", true},
	} {
		script := "#!/bin/sh\n[ \"$*\" = \"--tty=false create --list-drivers\" ] || exit 9\necho " + drivers.output + "\n"
		if err = atomicWrite(path, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		if (l.requireDriver("vz") == nil) != drivers.ok {
			t.Fatalf("pilotes : %s", drivers.output)
		}
	}
}

func TestStopReport(t *testing.T) {
	for _, report := range []string{
		`level=warning msg="[hostagent] QEMU did not exit in 3m0s, forcibly killing QEMU"`,
		`level=info msg="[hostagent] QEMU has exited, after killing forcibly"`,
		`{"level":"fatal","msg":"stop failed"}`,
		`{"level": "error", "msg": "stop failed"}`,
		"level=error msg=incident",
		"vz timeout while waiting for stop status",
		"vz: CanRequestStop is not supported",
	} {
		if stopReport([]byte(report)) == nil {
			t.Fatalf("incident ignoré : %s", report)
		}
	}
	for _, report := range []string{"", "level=info msg=\"[hostagent] QEMU has exited\"", `{"level":"info","msg":"Shutting down VZ"}`} {
		if err := stopReport([]byte(report)); err != nil {
			t.Fatalf("faux positif sur %q : %v", report, err)
		}
	}
}
