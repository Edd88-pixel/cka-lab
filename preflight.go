package main

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"runtime"
	"strings"
	"syscall"
	"time"
)

func available(dir string) (int64, error) {
	var stat syscall.Statfs_t
	err := syscall.Statfs(dir, &stat)
	return int64(stat.Bavail) * int64(stat.Bsize), err
}

func checkSpace(free int64, first bool) error {
	minGB := int64(2)
	if first {
		minGB = 20
	}
	if free < minGB<<30 {
		return fmt.Errorf("espace insuffisant : %.1f Gio libres, %d Gio nécessaires", float64(free)/(1<<30), minGB)
	}
	return nil
}

func overlap(addrs []net.Addr) error {
	for _, addr := range addrs {
		local, err := netip.ParsePrefix(addr.String())
		if err != nil || !local.Addr().Is4() {
			continue
		}
		for _, cidr := range []string{"192.168.104.0/24", "10.244.0.0/16", "10.96.0.0/12", "172.28.255.0/24"} {
			if local.Overlaps(netip.MustParsePrefix(cidr)) {
				return fmt.Errorf("réseau %s en conflit avec %s", local, cidr)
			}
		}
	}
	return nil
}

func (l lab) preflight(s *state, v map[string]string) error {
	if len(l.path("lima", "_networks", "user-v2", "user-v2_qemu.sock")) >= 104 {
		return errors.New("chemin trop long pour les sockets Lima")
	}
	if runtime.GOOS == "darwin" {
		hv, err := l.run(5*time.Second, nil, "sysctl", "-n", "kern.hv_support")
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(hv)) != "1" {
			return errors.New("virtualisation indisponible (kern.hv_support)")
		}
	}
	free, err := available(l.root)
	if err != nil {
		return err
	}
	if err = checkSpace(free, !s.Ready); err != nil {
		return err
	}
	for _, n := range s.Plan {
		if v[n] != "Running" && !s.Off[n] && n != s.Changing {
			if err := l.freePort(n); err != nil {
				return err
			}
		}
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return err
	}
	return overlap(addrs)
}

func (l lab) freePort(n string) error {
	_, port := l.forward(n)
	if port == 0 {
		return nil
	}
	ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return fmt.Errorf("%s : port local %d de l’API indisponible : %w", n, port, err)
	}
	return ln.Close()
}
