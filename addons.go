package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"strings"
	"time"
)

//go:embed assets/pool.yaml
var pool []byte

//go:embed assets/traefik.yaml
var values []byte

func calicoManifest(b []byte) []byte {
	r := strings.NewReplacer(
		`calico_backend: "bird"`, `calico_backend: "vxlan"`,
		`veth_mtu: "0"`, `veth_mtu: "1400"`,
		`value: "k8s,bgp"`, `value: "k8s"`,
		`value: "autodetect"`, `value: "autodetect"
            - name: IP_AUTODETECTION_METHOD
              value: "kubernetes-internal-ip"
            - name: CALICO_IPV4POOL_CIDR
              value: "10.244.0.0/16"`,
		`CALICO_IPV4POOL_IPIP
              value: "Always"`, `CALICO_IPV4POOL_IPIP
              value: "Never"`,
		`CALICO_IPV4POOL_VXLAN
              value: "Never"`, `CALICO_IPV4POOL_VXLAN
              value: "Always"`,
		"                - --bird-ready\n", "", "                - --bird-live\n", "")
	return []byte(r.Replace(string(b)))
}

func (l lab) apply(data []byte) error {
	_, err := l.kube(bytes.NewReader(data), "apply", "--server-side", "--field-manager=cka-lab", "-f", "-")
	return err
}

func (l lab) manifest(name string) error {
	b, err := l.asset(name + ".yaml")
	if err != nil {
		return err
	}
	switch name {
	case "calico":
		b = calicoManifest(b)
	case "storage":
		b = storageManifest(b)
	case "metrics":
		if b, err = metricsManifest(b); err != nil {
			return err
		}
	}
	return l.apply(pinImages(b))
}

func (l lab) traefik() error {
	if err := l.checkAdmin(); err != nil {
		return err
	}
	data, err := l.asset("chart.tgz")
	if err != nil {
		return err
	}
	path := l.path("traefik.tgz")
	if err = atomicWrite(path, data, 0600); err != nil {
		return err
	}
	_, err = l.run(6*time.Minute, bytes.NewReader(values), "helm", "--kubeconfig", l.path("admin.json"), "upgrade", "--install", "traefik", path,
		"--namespace", "traefik", "--create-namespace", "--values", "-", "--wait", "--timeout", "5m")
	return err
}

func (l lab) rollout(ns, obj string) error {
	_, err := l.kube(nil, "-n", ns, "rollout", "status", obj, "--timeout=120s", "--request-timeout=130s")
	if err != nil {
		return fmt.Errorf("%s/%s : %w", ns, obj, err)
	}
	return nil
}

func (l lab) addons(s *state) error {
	for _, name := range []string{"storage", "metrics", "gateway", "metallb"} {
		fmt.Println("Installation •", name)
		if err := l.manifest(name); err != nil {
			return fmt.Errorf("%s : %w", name, err)
		}
	}
	if err := l.rollout("metallb-system", "deployment/controller"); err != nil {
		return err
	}
	if err := l.wait("pool MetalLB", 2*time.Minute, func() error { return l.apply(pool) }); err != nil {
		return err
	}
	if err := l.lbRoute(s); err != nil {
		return err
	}
	if err := l.rollout("local-path-storage", "deployment/local-path-provisioner"); err != nil {
		return err
	}
	fmt.Println("Installation • Traefik")
	if err := l.traefik(); err != nil {
		return fmt.Errorf("Traefik : %w", err)
	}
	return l.wait("métriques des nœuds et pods", 4*time.Minute, func() error {
		if err := l.approve(s); err != nil {
			return err
		}
		for _, args := range [][]string{{"top", "nodes", "--no-headers"}, {"top", "pods", "-A", "--no-headers"}} {
			b, err := l.kube(nil, args...)
			if err != nil {
				return err
			}
			if len(bytes.TrimSpace(b)) == 0 || bytes.Contains(b, []byte("<unknown>")) {
				return fmt.Errorf("mesures %s incomplètes", args[1])
			}
		}
		return nil
	})
}

// user-v2 n'est pas un pont Ethernet du Mac. Depuis base, passer par kube-proxy.
func (s *state) routeWorker() string {
	for _, n := range s.Plan {
		if m := s.VMs[n]; worker(n) && !s.Off[n] && n != s.Changing && m != nil && m.Joined && m.IP != "" {
			return m.IP
		}
	}
	return ""
}

func (l lab) lbRoute(s *state) error {
	if ip := s.routeWorker(); ip != "" {
		const script = `set -eu
cat >/etc/systemd/system/cka-lb-route.service <<EOF
[Unit]
After=network-online.target
Wants=network-online.target
[Service]
Type=oneshot
ExecStart=/usr/sbin/ip route replace 172.28.255.0/24 via $1
RemainAfterExit=yes
[Install]
WantedBy=multi-user.target
EOF
systemctl daemon-reload
systemctl enable cka-lb-route
systemctl restart cka-lb-route`
		_, err := l.guest("base", nil, "bash", "-c", script, "route", ip)
		return err
	}
	return fmt.Errorf("aucun worker disponible pour le routage LoadBalancer")
}

func storageManifest(b []byte) []byte {
	b = bytes.ReplaceAll(b, []byte("image: docker.io/library/busybox\n"), []byte("image: docker.io/library/busybox:1.37.0\n"))
	b = bytes.Replace(b, []byte("  name: local-path\n"), []byte("  name: local-path\n  annotations:\n    storageclass.kubernetes.io/is-default-class: \"true\"\n"), 1)
	return b
}

//go:embed assets/images.lock
var imageLock string

func pinImages(b []byte) []byte {
	for line := range strings.Lines(imageLock) {
		f := strings.Fields(line)
		tag := "image: " + f[0]
		b = bytes.ReplaceAll(b, []byte(tag+"\n"), []byte(tag+"@"+f[1]+"\n"))
	}
	return b
}
