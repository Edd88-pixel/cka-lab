package main

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

type clientConfig struct {
	Kind     string         `json:"kind"`
	Version  string         `json:"apiVersion"`
	Current  string         `json:"current-context"`
	Clusters []clusterEntry `json:"clusters"`
	Users    []userEntry    `json:"users"`
	Contexts []contextEntry `json:"contexts"`
}
type clusterEntry struct {
	Name    string `json:"name"`
	Cluster struct {
		Server string `json:"server"`
		CA     []byte `json:"certificate-authority-data"`
	} `json:"cluster"`
}
type userEntry struct {
	Name string `json:"name"`
	User struct {
		Cert []byte `json:"client-certificate-data"`
		Key  []byte `json:"client-key-data"`
	} `json:"user"`
}
type contextEntry struct {
	Name    string `json:"name"`
	Context struct {
		Cluster string `json:"cluster"`
		User    string `json:"user"`
	} `json:"context"`
}

// Reconstruction volontaire : aucun plugin, fichier externe ou proxy du guest sur le Mac.
func localConfig(data []byte, endpoint string) ([]byte, error) {
	var c clientConfig
	if json.Unmarshal(data, &c) != nil || len(c.Clusters) != 1 || len(c.Users) != 1 || len(c.Contexts) != 1 {
		return nil, errors.New("admin.conf invalide")
	}
	cert := c.Users[0].User
	if _, err := tls.X509KeyPair(cert.Cert, cert.Key); err != nil {
		return nil, errors.New("paire de certificats administrateur invalide")
	}
	if !x509.NewCertPool().AppendCertsFromPEM(c.Clusters[0].Cluster.CA) {
		return nil, errors.New("autorité du cluster invalide")
	}
	c.Kind, c.Version, c.Current = "Config", "v1", "cka"
	c.Clusters[0].Cluster.Server = "https://" + endpoint
	c.Users[0].Name, c.Clusters[0].Name, c.Contexts[0].Name = "cka", "cka", "cka"
	c.Contexts[0].Context.Cluster, c.Contexts[0].Context.User = "cka", "cka"
	return json.Marshal(c)
}

func (l lab) credentials(s *state) error {
	data, err := l.guest("cp1", nil, "kubectl", "config", "view", "--kubeconfig=/etc/kubernetes/admin.conf", "--raw", "--minify", "-o", "json")
	if err != nil {
		return err
	}
	endpoint := "127.0.0.1:16443"
	if l.profile() == "ha" {
		endpoint = "127.0.0.1:16446"
	}
	mac, err := localConfig(data, endpoint)
	if err != nil {
		return err
	}
	ep := s.VMs["cp1"].IP + ":6443"
	if l.profile() == "ha" {
		ep = "api.cka.internal:8443"
	}
	linux, err := localConfig(data, ep)
	if err != nil {
		return err
	}
	for _, n := range s.Plan {
		if n != "base" && !control(n) {
			continue
		}
		const write = `set -eu
umask 077
install -d -m 0700 -o cka /home/cka/.kube
install -d -m 0700 /root/.kube
cat > /opt/cka/admin.json
for user in root cka; do
  home=$(getent passwd "$user" | cut -d: -f6)
  file="$home/.kube/config"
  if [ ! -e "$file" ]; then install -o "$user" -m 0600 /opt/cka/admin.json "$file"; fi
done`
		if _, err = l.guest(n, bytes.NewReader(linux), "bash", "-c", write); err != nil {
			return err
		}
	}
	if err = atomicWrite(l.path("admin.json"), mac, 0600); err != nil {
		return err
	}
	s.AdminSHA = digest(mac)
	if err = l.save(s); err != nil {
		return err
	}
	return atomicWrite(l.path("config"), mac, 0600)
}

func (l lab) api() error {
	if _, err := os.Stat(l.path("admin.json")); err != nil {
		return fmt.Errorf("kubeconfig : %w", err)
	}
	out, err := l.kube(nil, "get", "--raw=/readyz", "--request-timeout=5s")
	if err != nil {
		return fmt.Errorf("API inaccessible (cka ssh cp1) : %w", err)
	}
	if string(bytes.TrimSpace(out)) != "ok" {
		return errors.New("API non prête (cka ssh cp1)")
	}
	return nil
}

// Les opérations du CLI ignorent tous les contextes modifiables de la session.
func (l lab) checkAdmin() error {
	_, err := l.adminData()
	return err
}

func (l lab) adminData() ([]byte, error) {
	s, err := l.load()
	if err != nil {
		return nil, err
	}
	path := l.path("admin.json")
	if _, err := inode(path, false); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if digest(data) != s.AdminSHA {
		return nil, errors.New("configuration administrative modifiée : opération refusée")
	}
	return data, nil
}
