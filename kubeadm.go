package main

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

func (l lab) endpoint(s *state) string {
	if l.profile() == "ha" {
		return "api.cka.internal:8443"
	}
	return s.VMs["cp1"].IP + ":6443"
}

func registration(n, ip string) string {
	return fmt.Sprintf(`nodeRegistration:
  name: %s
  criSocket: unix:///run/containerd/containerd.sock
  kubeletExtraArgs:
  - name: node-ip
    value: "%s"
  - name: hostname-override
    value: "%s"
`, n, ip, n)
}

func (l lab) initConfig(s *state) string {
	ip := s.VMs["cp1"].IP
	return fmt.Sprintf(`apiVersion: kubeadm.k8s.io/v1beta4
kind: InitConfiguration
localAPIEndpoint:
  advertiseAddress: "%s"
%s---
apiVersion: kubeadm.k8s.io/v1beta4
kind: ClusterConfiguration
kubernetesVersion: "%s"
controlPlaneEndpoint: "%s"
apiServer:
  certSANs:
  - "127.0.0.1"
  - "api.cka.internal"
networking:
  podSubnet: 10.244.0.0/16
  serviceSubnet: 10.96.0.0/12
---
apiVersion: kubelet.config.k8s.io/v1beta1
kind: KubeletConfiguration
cgroupDriver: systemd
serverTLSBootstrap: true
`, ip, registration("cp1", ip), l.version(), l.endpoint(s))
}

func (l lab) joinConfig(s *state, n string, join, key []byte) (string, error) {
	token := regexp.MustCompile(`--token ([a-z0-9]{6}\.[a-z0-9]{16})\b`).FindSubmatch(join)
	hash := regexp.MustCompile(`sha256:[a-f0-9]{64}\b`).Find(join)
	if token == nil || hash == nil {
		return "", errors.New("paramètres de jonction manquants")
	}
	ip := s.VMs[n].IP
	cfg := fmt.Sprintf(`apiVersion: kubeadm.k8s.io/v1beta4
kind: JoinConfiguration
discovery:
  bootstrapToken:
    apiServerEndpoint: "%s"
    token: "%s"
    caCertHashes: ["%s"]
%s`, l.endpoint(s), token[1], hash, registration(n, ip))
	if control(n) {
		secret := regexp.MustCompile(`(?m)^[a-f0-9]{64}$`).Find(bytes.TrimSpace(key))
		if secret == nil {
			return "", errors.New("clé de transfert kubeadm absente")
		}
		cfg += fmt.Sprintf("controlPlane:\n  certificateKey: \"%s\"\n  localAPIEndpoint:\n    advertiseAddress: \"%s\"\n", secret, ip)
	}
	return cfg, nil
}

func (l lab) admission(s *state, n string) (string, error) {
	if n == "cp1" {
		return l.initConfig(s), nil
	}
	var key []byte
	var err error
	if control(n) {
		key, err = l.guest("cp1", nil, "kubeadm", "init", "phase", "upload-certs", "--upload-certs")
		if err != nil {
			return "", err
		}
	}
	join, err := l.guest("cp1", nil, "kubeadm", "token", "create", "--ttl", "15m", "--print-join-command")
	if err != nil {
		return "", err
	}
	return l.joinConfig(s, n, join, key)
}

func (l lab) enroll(s *state, n string) error {
	m := s.VMs[n]
	if m.Joined {
		return nil
	}
	fmt.Println("kubeadm •", n)
	cfg, err := l.admission(s, n)
	if err != nil {
		return err
	}
	phase := "join"
	if n == "cp1" {
		phase = "init"
	}
	const script = `set -eu
exec 9>/run/cka-install.lock
flock -w 60 9 || { echo "Une préparation précédente est toujours active dans cette VM" >&2; exit 1; }
umask 077
cfg=$(mktemp /run/cka-XXXXXX)
trap 'rm -f "$cfg"' EXIT
cat > "$cfg"
if test -e /opt/cka/joined; then exit 0; fi
if test -e /etc/kubernetes/kubelet.conf || test -e /etc/kubernetes/manifests/kube-apiserver.yaml; then
  echo "kubeadm partiel. Vérifier la VM avant une réinitialisation explicite." >&2
  exit 1
fi
kubeadm config validate --config "$cfg"
if [[ $1 = init ]]; then
  kubeadm init --config "$cfg" --skip-token-print
else
  kubeadm join --config "$cfg"
fi
touch /opt/cka/joined`
	if _, err = l.guest(n, strings.NewReader(cfg), "bash", "-c", script, "kubeadm", phase); err != nil {
		return fmt.Errorf("kubeadm %s : %w", phase, err)
	}
	m.Joined = true
	return l.save(s)
}
