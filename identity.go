package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"syscall"
	"time"
)

type machine struct {
	Dir, Disk         uint64
	YAML, VZ, IP, UID string
	Prepared, Joined  bool
	Refresh           bool
}
type state struct {
	Plan     []string
	Off      map[string]bool
	Changing string
	Action   string
	AdminSHA string

	ID              string
	VMs             map[string]*machine
	Pending         string
	Deleting, Ready bool
}

func randomID() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (l lab) save(s *state) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return atomicWrite(l.path("state.json"), data, 0600)
}

func (l lab) load() (*state, error) {
	data, err := os.ReadFile(l.path("state.json"))
	if errors.Is(err, os.ErrNotExist) {
		if err = l.checkLeftovers(); err != nil {
			return nil, err
		}
		return &state{ID: randomID(), Plan: l.initial(), Off: map[string]bool{}, VMs: map[string]*machine{}}, nil
	}
	if err != nil {
		return nil, err
	}
	var s state
	if json.Unmarshal(data, &s) != nil || s.VMs == nil || !regexp.MustCompile(`^[a-f0-9]{32}$`).MatchString(s.ID) ||
		(s.Pending != "" && !slices.Contains(nodes, s.Pending)) {
		return nil, errors.New("état du lab invalide")
	}
	for name, m := range s.VMs {
		if !slices.Contains(nodes, name) || m == nil || m.Dir == 0 || m.YAML == "" || (m.Prepared && (m.Disk == 0 || m.VZ == "")) {
			return nil, errors.New("identité enregistrée invalide")
		}
	}
	return &s, s.validate(l)
}

type instance struct{ Name, Dir, Status string }

func (l lab) list() (map[string]string, error) {
	b, err := l.lima(30*time.Second, nil, "list", "--json", "--all-fields")
	if err != nil {
		return nil, err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	out := map[string]string{}
	for {
		var v instance
		err = d.Decode(&v)
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("inventaire Lima illisible : %w", err)
		}
		if !slices.Contains(nodes, v.Name) || out[v.Name] != "" || v.Dir != l.path("lima", v.Name) || v.Status == "" {
			return nil, fmt.Errorf("instance étrangère ou ambiguë : %q (%s)", v.Name, v.Dir)
		}
		out[v.Name] = v.Status
	}
}

func inode(path string, dir bool) (uint64, error) {
	f, err := os.Lstat(path)
	if err != nil {
		return 0, err
	}
	if dir && !f.IsDir() || !dir && (!f.Mode().IsRegular() || f.Sys().(*syscall.Stat_t).Nlink != 1) {
		return 0, fmt.Errorf("type, lien ou fichier partagé interdit : %s", path)
	}
	return f.Sys().(*syscall.Stat_t).Ino, nil
}

func fingerprint(path string) (string, error) {
	if _, err := inode(path, false); err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return digest(data), nil
}

// Le marqueur aléatoire permet de récupérer une création interrompue avant l'enregistrement.
func (l lab) identify(s *state, n string) error {
	path := func(f string) string { return l.path("lima", n, f) }
	dir, err := inode(path(""), true)
	if err != nil {
		return err
	}
	hash, err := fingerprint(path("lima.yaml"))
	if err != nil {
		return err
	}
	m := s.VMs[n]
	if m == nil {
		b, e := os.ReadFile(path("lima.yaml"))
		if e != nil {
			return e
		}
		if s.Pending != n || !bytes.Equal(bytes.TrimSpace(b), bytes.TrimSpace([]byte(l.renderVM(s.ID, n)))) {
			return fmt.Errorf("%s : propriété non établie", n)
		}
		m = &machine{Dir: dir, YAML: hash}
		s.VMs[n] = m
		s.Pending = ""
	} else if dir != m.Dir || hash != m.YAML {
		return fmt.Errorf("%s : identité ou configuration Lima modifiée", n)
	}
	disk, err := inode(path("disk"), false)
	if err != nil && !(errors.Is(err, os.ErrNotExist) && m.Disk == 0) {
		return err
	}
	vz, err := fingerprint(path("vz-identifier"))
	if err != nil && !(errors.Is(err, os.ErrNotExist) && m.VZ == "") {
		return err
	}
	if (m.Disk != 0 && disk != m.Disk) || (m.VZ != "" && vz != m.VZ) {
		return fmt.Errorf("%s : disque ou identifiant VZ remplacé", n)
	}
	m.Disk, m.VZ = disk, vz
	return nil
}

func (l lab) inspect(s *state) (map[string]string, error) {
	if err := l.checkDirectories(s); err != nil {
		return nil, err
	}
	v, err := l.list()
	if err != nil {
		return nil, err
	}
	for _, n := range nodes {
		if v[n] != "" {
			if err = l.identify(s, n); err != nil {
				return nil, err
			}
			continue
		}
		_, err = os.Lstat(l.path("lima", n))
		if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%s : dossier résiduel ou inaccessible, vérifier %s", n, l.path("lima", n))
		}
		if s.VMs[n] != nil && !s.Deleting && s.Changing != n {
			return nil, fmt.Errorf("%s a disparu : recréation refusée", n)
		}
	}
	return v, nil
}

// Un inventaire Lima peut omettre les dossiers incomplets. Ne jamais les adopter par nom.
func (l lab) checkDirectories(s *state) error {
	entries, err := os.ReadDir(l.path("lima"))
	if errors.Is(err, os.ErrNotExist) && s == nil {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("lien interdit dans Lima : %s", name)
		}
		if !entry.IsDir() || name == "_config" || name == "_networks" || name == "_disks" {
			continue
		}
		if s == nil || (s.VMs[name] == nil && s.Pending != name) {
			return fmt.Errorf("instance étrangère ou sans état : %s, opération refusée", l.path("lima", name))
		}
	}
	return nil
}
