package main

import (
	"archive/tar"
	"bytes"
	_ "embed"
	"fmt"
	"strings"
)

//go:embed assets/node.sh
var nodeScript []byte

//go:embed assets/core.lock
var coreLock []byte

//go:embed assets/images.sh
var imageScript []byte

func (l lab) packages(n string) map[string]string {
	files := map[string]string{}
	old := l.profile() == "upgrade"
	for _, a := range catalogue() {
		name := a.name
		switch name {
		case "yq", "helm-linux-arm.tgz", "kustomize-linux-arm.tgz":
			files[name] = name
		case "containerd.io.deb", "kubernetes-cni.deb":
			if kubeNode(n) {
				files[name] = "debs/" + name
			}
		default:
			if !strings.HasSuffix(name, ".deb") {
				continue
			}
			base := strings.TrimPrefix(name, "old-")
			if !kubeNode(n) && base != "kubectl.deb" {
				continue
			}
			if old && base == name {
				files[name] = "upgrade/" + base
			} else if old == (base != name) {
				files[name] = "debs/" + base
			}
		}
	}
	return files
}

func (l lab) bundle(s *state, n string) (*bytes.Buffer, error) {
	b := new(bytes.Buffer)
	tw := tar.NewWriter(b)
	put := func(file string, data []byte) error {
		if err := tw.WriteHeader(&tar.Header{Name: file, Mode: 0644, Size: int64(len(data))}); err != nil {
			return err
		}
		_, err := tw.Write(data)
		return err
	}
	if err := put("node.sh", nodeScript); err != nil {
		return nil, err
	}
	if kubeNode(n) {
		if err := put("core.lock", coreLock); err != nil {
			return nil, err
		}
		if err := put("images.sh", imageScript); err != nil {
			return nil, err
		}
	}
	if l.profile() == "ha" {
		if err := put("haproxy.cfg", []byte(s.balancer(n))); err != nil {
			return nil, err
		}
	}
	for name, dest := range l.packages(n) {
		data, err := l.asset(name)
		if err != nil {
			return nil, err
		}
		if err = put(dest, data); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	return b, nil
}

func (l lab) prepare(s *state, n string) error {
	m := s.VMs[n]
	if m.Prepared {
		return nil
	}
	fmt.Println("Préparation Linux •", n)
	data, err := l.bundle(s, n)
	if err != nil {
		return err
	}
	role := "host"
	if kubeNode(n) {
		role = "kube"
	}
	const install = `set -eu
exec 9>/run/cka-install.lock
flock -w 60 9 || { echo "Une préparation précédente est toujours active dans cette VM" >&2; exit 1; }
install -d -m 0755 /opt/cka
tar -xf - -C /opt/cka
exec bash /opt/cka/node.sh "$@" </dev/null`
	if _, err = l.guest(n, data, "bash", "-c", install, "install", n, role, l.profile()); err != nil {
		return fmt.Errorf("outils et services : %w", err)
	}
	m.Prepared = true
	return l.save(s)
}

func (l lab) infrastructure(s *state) error {
	for _, n := range s.Plan {
		if s.Changing == n {
			continue
		}
		if s.Off[n] {
			fmt.Println(n, "• arrêt volontaire conservé")
			continue
		}
		if err := l.boot(s, n, createOrResume); err != nil {
			return err
		}
		if err := l.address(s, n); err != nil {
			return err
		}
	}
	if s.Ready {
		return nil
	}
	for _, n := range s.Plan {
		if err := l.prepare(s, n); err != nil {
			return err
		}
	}
	return l.access(s, "")
}
