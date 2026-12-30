package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"
)

func lock(ctx context.Context, dir string) (*os.File, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return f, nil
		}
		if err != syscall.EWOULDBLOCK {
			f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func workspace(ctx context.Context) (string, *os.File, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", nil, err
	}
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		return "", nil, err
	}
	root := filepath.Join(home, ".cka-lab")
	// Verrouiller le parent sérialise le premier mkdir et la création du marqueur.
	parent, err := lock(ctx, home)
	if err != nil {
		return "", nil, err
	}
	defer parent.Close()
	marker := filepath.Join(root, ".owner")
	if err = os.Mkdir(root, 0700); err == nil {
		if err = atomicWrite(marker, []byte(owner), 0600); err != nil {
			return "", nil, err
		}
	} else if !errors.Is(err, os.ErrExist) {
		return "", nil, err
	}
	if err = checkOwner(root); err != nil {
		return "", nil, err
	}
	parent.Close()
	f, err := lock(ctx, root)
	return root, f, err
}

const networkConfig = `networks:
  user-v2:
    mode: user-v2
    gateway: 192.168.104.1
    netmask: 255.255.255.0
`

var profileDirs = []string{"", "home", "lima", "lima/_config", "sessions", "zsh"}

func openLab(ctx context.Context, root, profile string) (lab, error) {
	l := lab{ctx, filepath.Join(root, profile)}
	if !slices.Contains(profiles, profile) {
		return l, fmt.Errorf("profil inconnu : %q", profile)
	}
	// Sur macOS, le cache de l'image Ubuntu est relatif au HOME du client Lima.
	if err := privateDir(l.shared("lima-client")); err != nil {
		return l, err
	}
	for _, p := range profileDirs {
		if err := privateDir(l.path(p)); err != nil {
			return l, err
		}
	}
	path := l.path("lima", "_config", "networks.yaml")
	if _, err := inode(path, false); errors.Is(err, os.ErrNotExist) {
		if err = atomicWrite(path, []byte(networkConfig), 0600); err != nil {
			return l, err
		}
	}
	return l, l.checkNetwork()
}

func (l lab) checkNetwork() error {
	for _, name := range []string{"base", "default", "override"} {
		if _, err := os.Lstat(l.path("lima", "_config", name+".yaml")); !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("surcharge Lima refusée : %s", name)
		}
	}
	path := l.path("lima", "_config", "networks.yaml")
	if _, err := inode(path, false); err != nil {
		return err
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != networkConfig {
		return errors.New("configuration user-v2 modifiée")
	}
	return nil
}
