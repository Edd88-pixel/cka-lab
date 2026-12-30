package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdminBoundary(t *testing.T) {
	l, s := sample(t, "standard")
	for i, m := range s.VMs {
		m.Dir = 2
		m.YAML = i
	}
	admin := []byte("local")
	s.AdminSHA = digest(admin)
	if err := l.save(s); err != nil {
		t.Fatal(err)
	}
	if err := atomicWrite(l.path("config"), []byte("foreign"), 0600); err != nil {
		t.Fatal(err)
	}
	if l.checkAdmin() == nil {
		t.Fatal("configuration de session acceptée")
	}
	for _, v := range []string{"local", "foreign"} {
		if err := atomicWrite(l.path("admin.json"), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
		if (l.checkAdmin() == nil) != (v == "local") {
			t.Fatal(v)
		}
	}
}

func TestManifests(t *testing.T) {
	metrics, err := metricsManifest([]byte("      volumes:\n        volumeMounts:\n        - --cert-dir=/tmp\n  insecureSkipTLSVerify: true"))
	if err != nil || bytes.Contains(metrics, []byte("insecure")) || !bytes.Contains(metrics, []byte("tls.crt:")) {
		t.Fatal("TLS metrics")
	}
	for _, cmd := range [][]string{{"start", "ha"}, {"--profile", "manual", "ssh", "base"}, {"node", "reset", "worker2"}} {
		if _, _, err := parse(cmd); err != nil {
			t.Fatal(err)
		}
	}
	for _, cmd := range [][]string{{"ssh", "../x"}, {"node", "add", "--help"}, {"reset", "--yes"}, {"--profile", "..", "destroy"}} {
		if _, _, err := parse(cmd); err == nil {
			t.Fatal(cmd)
		}
	}
}

// Validation optionnelle contre un miroir local exact. Aucun téléchargement par les tests.
func TestArtifacts(t *testing.T) {
	dir := os.Getenv("CKA_ARTIFACTS")
	if dir == "" {
		t.Skip("miroir local absent")
	}
	for _, a := range catalogue() {
		b, err := os.ReadFile(filepath.Join(dir, a.name))
		if err != nil {
			t.Fatal(err)
		}
		if err = a.verify(b); err != nil {
			t.Fatal(err)
		}
		for _, tool := range tools {
			if tool.archive == a.name && tool.member != "" {
				if _, err = unpack(b, tool.member, tool.name == "limactl"); err != nil {
					t.Fatal(err)
				}
			}
		}
		if !strings.HasSuffix(a.name, ".yaml") {
			continue
		}
		switch a.name {
		case "metrics.yaml":
			b, err = metricsManifest(b)
			if err != nil {
				t.Fatal(err)
			}
			_, b, _ = bytes.Cut(b, []byte("\n---\n"))
		case "calico.yaml":
			b = calicoManifest(b)
			if bytes.Contains(b, []byte("--bird-")) || bytes.Count(b, []byte("kubernetes-internal-ip")) != 1 {
				t.Fatal("sélection Calico")
			}
		case "storage.yaml":
			b = storageManifest(b)
		}
		b = pinImages(b)
		for line := range strings.Lines(string(b)) {
			if strings.HasPrefix(strings.TrimSpace(line), "image: ") && !strings.Contains(line, "@sha256:") {
				t.Fatal("image sans empreinte", line)
			}
		}
		if out := os.Getenv("CKA_RENDER"); out != "" {
			f, err := os.OpenFile(filepath.Join(out, a.name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.Write(b); err != nil {
				t.Fatal(err)
			}
			if err = f.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestLimaTemplates(t *testing.T) {
	tool := os.Getenv("CKA_VALIDATE_LIMA")
	if tool == "" {
		t.Skip("limactl absent")
	}
	for _, p := range profiles {
		l, s := sample(t, p)
		var args = []string{"validate"}
		for _, n := range s.Plan {
			file := l.path(n + ".yaml")
			if err := os.WriteFile(file, []byte(l.renderVM(s.ID, n)), 0600); err != nil {
				t.Fatal(err)
			}
			args = append(args, file)
		}
		cmd := exec.Command(tool, args...)
		cmd.Env = append(os.Environ(), "LIMA_HOME="+l.path("lima"), "HOME="+l.path("home"))
		if data, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(p, err, string(data))
		}
	}
}

func TestClientConfigRejectsPlugins(t *testing.T) {
	ca, secret, err := metricsTLS()
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]string{}
	for _, line := range strings.Split(string(secret), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), ": "); ok {
			values[k] = v
		}
	}
	input := map[string]any{"clusters": []any{map[string]any{"cluster": map[string]any{"certificate-authority-data": ca, "insecure-skip-tls-verify": true}}},
		"users": []any{map[string]any{"user": map[string]any{"exec": map[string]string{"command": "foreign"}, "client-certificate-data": values["tls.crt"], "client-key-data": values["tls.key"]}}}, "contexts": []any{map[string]any{}}}
	data, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	out, err := localConfig(data, "127.0.0.1:16443")
	if err != nil || bytes.Contains(out, []byte("foreign")) || bytes.Contains(out, []byte("insecure")) || !bytes.Contains(out, []byte("127.0.0.1:16443")) {
		t.Fatal("kubeconfig non isolé", err)
	}
}
