package main

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestProfiles(t *testing.T) {
	for _, p := range profiles {
		t.Run(p, func(t *testing.T) {
			l, err := openLab(context.Background(), t.TempDir(), p)
			if err != nil {
				t.Fatal(err)
			}
			s, err := l.load()
			if err != nil || s.validate(l) != nil {
				t.Fatal(s, err)
			}
			if (len(s.Plan) == 7) != (p == "ha") {
				t.Fatal(s.Plan)
			}
			for _, n := range s.Plan {
				m := l.packages(n)
				if (m["old-kubectl.deb"] != "") != (p == "upgrade") || (m["containerd.io.deb"] != "") != kubeNode(n) {
					t.Fatal(p, n, m)
				}
				if p == "upgrade" && m["kubeadm.deb"] != "upgrade/kubeadm.deb" && kubeNode(n) {
					t.Fatal(m)
				}
				text := l.renderVM(s.ID, n)
				if !strings.Contains(text, "mounts: []") || strings.Contains(text, "@") {
					t.Fatal(text)
				}
			}
			path := l.path("lima", "_config", "networks.yaml")
			if err = os.WriteFile(path, []byte("foreign"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err = openLab(l.ctx, l.shared(), p); err == nil {
				t.Fatal("réseau étranger accepté")
			}
		})
	}
}
func TestNetwork(t *testing.T) {
	for _, s := range []string{"[]", `[{"addr_info":[{"local":"10.0.0.1"}]}]`, `[{"addr_info":[{"local":"192.168.104.2"},{"local":"192.168.104.5"}]}]`} {
		if _, err := userIP([]byte(s)); err == nil {
			t.Fatal(s)
		}
	}
	ip, err := userIP([]byte(`[{"addr_info":[{"local":"10.244.1.2"},{"local":"192.168.104.4"}]}]`))
	if err != nil || ip != "192.168.104.4" {
		t.Fatal(ip, err)
	}
}

func TestNetworkStopEvidence(t *testing.T) {
	l := testLab(t)
	dir := l.path("lima", "_networks", "user-v2")
	if e := os.MkdirAll(dir, 0700); e != nil {
		t.Fatal(e)
	}
	if err := l.networkStopped(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "0", "-1", strconv.Itoa(os.Getpid())} {
		if err := atomicWrite(dir+"/usernet_user-v2.pid", []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if err := l.networkStopped(); err == nil {
			t.Fatal("réseau actif ou PID non vérifiable accepté", bad)
		}
	}
}

func TestLimaScopes(t *testing.T) {
	root := t.TempDir()
	for _, p := range profiles {
		l, err := openLab(t.Context(), root, p)
		if err != nil {
			t.Fatal(err)
		}
		c := l.command("limactl", "list")
		env := map[string]string{}
		for _, v := range c.Env {
			key, value, _ := strings.Cut(v, "=")
			env[key] = value
		}
		if env["HOME"] != root+"/lima-client" || c.Dir != root+"/"+p+"/home" || env["LIMA_HOME"] != root+"/"+p+"/lima" || env["KUBECONFIG"] != root+"/"+p+"/config" {
			t.Fatal(p)
		}
	}
}
