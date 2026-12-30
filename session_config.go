package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

const waitingConfig = `{"apiVersion":"v1","kind":"Config","current-context":"attente-kubeadm"}`

func (l lab) checkTarget(s *state) error {
	if err := l.sessionFile(); err != nil {
		return err
	}
	if l.profile() == "manual" && s.AdminSHA == "" {
		b, err := os.ReadFile(l.path("config"))
		if err != nil {
			return err
		}
		if string(b) != waitingConfig {
			return errors.New("configuration manuelle inattendue. Utiliser cka config restore ou importer avec cka config après kubeadm init")
		}
	}
	return nil
}

func (l lab) sessionFile() error {
	path := l.path("config")
	if _, err := inode(path, false); err != nil {
		return fmt.Errorf("kubeconfig de session (cka config restore) : %w", err)
	}
	f, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if f.Size() == 0 || f.Mode().Perm()&0077 != 0 || int(f.Sys().(*syscall.Stat_t).Uid) != os.Getuid() {
		return fmt.Errorf("kubeconfig privé, non vide et appartenant au compte requis : %s", path)
	}
	return nil
}

// Comparer le cluster sélectionné, en préservant le namespace et le choix
// d'un utilisateur RBAC. La commande config view ne contacte pas l'API.
func sameCluster(admin, current []byte) bool {
	var a clientConfig
	var b struct {
		Clusters []struct {
			Cluster struct {
				Server   string `json:"server"`
				CA       []byte `json:"certificate-authority-data"`
				CAFile   string `json:"certificate-authority"`
				Proxy    string `json:"proxy-url"`
				TLSName  string `json:"tls-server-name"`
				Insecure bool   `json:"insecure-skip-tls-verify"`
			} `json:"cluster"`
		} `json:"clusters"`
	}
	if json.Unmarshal(admin, &a) != nil || json.Unmarshal(current, &b) != nil || len(a.Clusters) != 1 || len(b.Clusters) != 1 {
		return false
	}
	expected, got := a.Clusters[0].Cluster, b.Clusters[0].Cluster
	return expected.Server != "" && expected.Server == got.Server && len(expected.CA) > 0 && bytes.Equal(expected.CA, got.CA) &&
		!got.Insecure && got.Proxy == "" && got.TLSName == "" && got.CAFile == ""
}

func (l lab) checkSession(s *state) error {
	if err := l.checkTarget(s); err != nil {
		return err
	}
	if s.AdminSHA == "" && l.profile() == "manual" {
		return nil
	}
	admin, err := l.adminData()
	if err != nil {
		return err
	}
	current, err := os.ReadFile(l.path("config"))
	if err != nil {
		return err
	}
	if bytes.Equal(admin, current) {
		return nil
	}
	view, err := l.run(10*time.Second, nil, "kubectl", "config", "view", "--kubeconfig="+l.path("config"), "--minify", "--raw", "-o", "json")
	if err != nil {
		return fmt.Errorf("contexte de session invalide (cka config restore) : %w", err)
	}
	if !sameCluster(admin, view) {
		return errors.New("le contexte actif ne cible plus le cluster vérifié du profil. Vérifier le fichier config ou utiliser cka config restore")
	}
	return nil
}

// Le profil manual sans cluster retrouve son fichier d'attente vide.
// Aucune lecture de kubeconfig personnel ni connexion au cluster.
func (r *request) restore() error {
	if !r.s.Ready || r.s.Deleting {
		return errors.New("profil non initialisé ou suppression en cours")
	}
	fmt.Printf("Remplacer uniquement %s par la configuration locale initiale du profil %s. Les changements de contexte et de namespace seront perdus.\n", r.path("config"), r.profile())
	if ok, err := r.confirm("restore " + r.profile()); err != nil || !ok {
		return err
	}
	data := []byte(waitingConfig)
	if r.profile() != "manual" || r.s.AdminSHA != "" {
		b, err := r.adminData()
		if err != nil {
			return err
		}
		data = b
	}
	return atomicWrite(r.path("config"), data, 0600)
}
