package main

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

//go:embed assets/access.sh
var accessScript string

func userIP(data []byte) (string, error) {
	var links []struct {
		Info []struct{ Local string } `json:"addr_info"`
	}
	if err := json.Unmarshal(data, &links); err != nil {
		return "", err
	}
	var addresses []string
	for _, link := range links {
		for _, a := range link.Info {
			ip, err := netip.ParseAddr(a.Local)
			if err == nil && netip.MustParsePrefix("192.168.104.0/24").Contains(ip) {
				addresses = append(addresses, ip.String())
			}
		}
	}
	if len(addresses) != 1 {
		return "", fmt.Errorf("user-v2 : une seule IPv4 attendue, obtenu %v", addresses)
	}
	return addresses[0], nil
}

func (l lab) address(s *state, n string) error {
	data, err := l.guest(n, nil, "ip", "-j", "-4", "addr", "show", "scope", "global")
	if err != nil {
		return err
	}
	ip, err := userIP(data)
	if err != nil {
		return fmt.Errorf("%s : %w", n, err)
	}
	m := s.VMs[n]
	if m.IP != "" && m.IP != ip {
		return fmt.Errorf("%s : bail user-v2 modifié (%s → %s), arrêt de la préparation ; cka ssh %s", n, m.IP, ip, n)
	}
	for other, vm := range s.VMs {
		if other != n && vm.IP == ip {
			return fmt.Errorf("collision IP %s et %s", n, other)
		}
	}
	m.IP = ip
	return l.save(s)
}

func (s *state) balancer(n string) string {
	addr := "127.0.0.1"
	if !kubeNode(n) {
		addr = "0.0.0.0"
	}
	cfg := `global
  maxconn 4096
defaults
  mode tcp
  timeout connect 3s
  timeout client 1h
  timeout server 1h
listen kubernetes
  bind ` + addr + `:8443
  balance roundrobin
  option tcp-check
  default-server inter 2s fall 2 rise 2
`
	for _, cp := range []string{"cp1", "cp2", "cp3"} {
		cfg += fmt.Sprintf("  server %s %s:6443 check\n", cp, s.VMs[cp].IP)
	}
	return cfg
}

func (l lab) key(n, path string) (string, error) {
	b, err := l.guest(n, nil, "cat", path)
	if err != nil {
		return "", err
	}
	f := strings.Fields(string(b))
	if len(f) < 2 || f[0] != "ssh-ed25519" {
		return "", fmt.Errorf("clé SSH %s inattendue", n)
	}
	if _, err = base64.StdEncoding.DecodeString(f[1]); err != nil {
		return "", err
	}
	return f[0] + " " + f[1], nil
}

func (l lab) access(s *state, removed string) error {
	pub, err := l.key("base", "/home/cka/.ssh/id_ed25519.pub")
	if err != nil {
		return err
	}
	var hosts bytes.Buffer
	if removed != "" {
		fmt.Fprintln(&hosts, removed, "- - -")
	}
	if l.profile() == "ha" {
		fmt.Fprintln(&hosts, "api.cka.internal 127.0.0.1 - -")
	}
	for _, n := range s.Plan {
		if n == removed || s.Off[n] {
			continue
		}
		key, err := l.key(n, "/etc/ssh/ssh_host_ed25519_key.pub")
		if err != nil {
			return err
		}
		fmt.Fprintln(&hosts, n, s.VMs[n].IP, key)
	}
	for _, n := range s.Plan {
		if n == removed {
			continue
		}
		if s.Off[n] {
			s.VMs[n].Refresh = true
			continue
		}
		if _, err = l.guest(n, bytes.NewReader(hosts.Bytes()), "bash", "-c", accessScript, "access", n, pub); err != nil {
			return err
		}
		s.VMs[n].Refresh = false
		if n != "base" {
			if _, err = l.guest("base", nil, "sudo", "-u", "cka", "-H", "ssh", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", "ConnectTimeout=6", n, "sudo -n true"); err != nil {
				return fmt.Errorf("SSH base → %s : %w", n, err)
			}
		}
	}
	return nil
}

// Une connexion SSH seule peut n'avoir démarré qu'une VM.
func (l lab) topologyReady(s *state, target string) error {
	if !worker(target) {
		return fmt.Errorf("opération réservée aux workers, quorum protégé")
	}
	v, err := l.inspect(s)
	if err != nil {
		return err
	}
	for _, n := range s.Plan {
		if target == n {
			continue
		}
		if s.Off[n] {
			if n == "base" || n == "cp1" && l.profile() != "manual" {
				return fmt.Errorf("démarrer d’abord %s avec cka node start %s", n, n)
			}
			continue
		}
		if v[n] != "Running" {
			return fmt.Errorf("%s hors ligne, ouvrir cka start avant cette opération", n)
		}
	}
	return nil
}

// Le PID est une indication d'activité, jamais une cible de terminaison.
func (l lab) networkStopped() error {
	// Un PID perdu ne prouve pas la fin du service DHCP de Lima.
	ep := l.path("lima", "_networks", "user-v2", "user-v2_ep.sock")
	if f, err := os.Lstat(ep); err == nil {
		if f.Mode()&os.ModeSocket == 0 {
			return fmt.Errorf("socket réseau Lima inattendu : %s", ep)
		}
		conn, err := net.DialTimeout("unix", ep, 500*time.Millisecond)
		if err == nil {
			conn.Close()
			return fmt.Errorf("réseau user-v2 encore actif sur %s", ep)
		}
		if !errors.Is(err, syscall.ECONNREFUSED) && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	p := l.path("lima", "_networks", "user-v2", "usernet_user-v2.pid")
	if _, err := inode(p, false); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	data, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 1 {
		return fmt.Errorf("PID réseau Lima indéterminé : %s", p)
	}
	if err = syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("contrôle réseau Lima : %w", err)
	}
	return fmt.Errorf("réseau user-v2 encore actif, vérifier %s", p)
}
