package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

const owner = "cka-lab/v1\n"

var accessFiles = []string{"config", "admin.json", "lima/_config/user", "lima/_config/user.pub"}

func checkDir(path string) error {
	f, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !f.IsDir() || f.Mode().Perm()&0077 != 0 || int(f.Sys().(*syscall.Stat_t).Uid) != os.Getuid() {
		return fmt.Errorf("répertoire privé requis, sans lien : %s", path)
	}
	return nil
}

func checkOwner(dir string) error {
	if err := checkDir(dir); err != nil {
		return err
	}
	path := filepath.Join(dir, ".owner")
	if _, err := inode(path, false); err != nil {
		return err
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != owner {
		return fmt.Errorf("%s existe sans marqueur cka-lab valide", dir)
	}
	return nil
}

func (l lab) checkLeftovers() error {
	if err := l.checkDirectories(nil); err != nil {
		return err
	}
	for _, path := range accessFiles {
		if _, err := os.Lstat(l.path(path)); !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("accès sans état du lab : %s. Vérifier le dossier avant toute création ou suppression", l.path(path))
		}
	}
	return nil
}

// Le suivi peut survivre aux fenêtres. Refaire les vérifications avant
// d'enlever les sessions terminées et à nouveau juste avant l'arrêt.
func (l lab) watchScope() error {
	if err := checkOwner(l.shared()); err != nil {
		return err
	}
	for _, path := range profileDirs {
		if err := checkDir(l.path(path)); err != nil {
			return err
		}
	}
	return l.checkNetwork()
}

func (l lab) unlinkSocket(expected os.FileInfo) {
	path := l.path("watch.sock")
	if checkOwner(l.shared()) != nil || checkDir(l.root) != nil {
		return
	}
	if f, err := os.Lstat(path); err == nil && os.SameFile(f, expected) && f.Mode()&os.ModeSocket != 0 {
		os.Remove(path)
	}
}
