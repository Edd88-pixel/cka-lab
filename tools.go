package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

type tool struct{ name, archive, member, version, flags string }

var tools = []tool{
	{"limactl", "lima-arm.tgz", "bin/limactl", `^limactl version 2\.2\.1(\s|$)`, "--version"},
	{"kubectl", "kubectl-arm", "", `"gitVersion":\s*"v1\.(36|37)\.[0-9]+"`, "version --client -o json"},
	{"helm", "helm-arm.tgz", "darwin-arm64/helm", `^v4\.[0-9]+\.[0-9]+(\+|$)`, "version --short"},
	{"kustomize", "kustomize-arm.tgz", "kustomize", `^v5\.[0-9]+\.[0-9]+$`, "version"},
}

func (l lab) checkTool(t tool) error {
	b, err := l.run(15*time.Second, nil, t.name, strings.Fields(t.flags)...)
	if err != nil {
		return err
	}
	if !regexp.MustCompile(t.version).Match(bytes.TrimSpace(b)) {
		return fmt.Errorf("%s incompatible", t.name)
	}
	if t.name == "limactl" && runtime.GOOS == "darwin" {
		return l.requireDriver("vz")
	}
	return nil
}

// La seule option --version ne déclenche pas le contrôle Rosetta de Lima.
// --list-drivers sort avant tout chargement ou création d'instance.
func (l lab) requireDriver(name string) error {
	out, err := l.lima(15*time.Second, nil, "create", "--list-drivers")
	if err != nil {
		return fmt.Errorf("vérification des pilotes Lima : %w", err)
	}
	if !slices.Contains(strings.Fields(string(out)), name) {
		return fmt.Errorf("pilote Lima %s absent", name)
	}
	return nil
}

func (l lab) ensure(t tool) error {
	if err := l.checkTool(t); err == nil {
		return nil
	} else {
		fmt.Fprintln(os.Stderr, err, "• utilisation de la version privée")
	}
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		return fmt.Errorf("%s absent ou incompatible, téléchargement réservé à macOS ARM64", t.name)
	}
	if t.name == "limactl" {
		out, e := l.run(5*time.Second, nil, "/usr/bin/sw_vers", "-productVersion")
		if e != nil {
			return fmt.Errorf("version macOS : %w", e)
		}
		if e = checkLimaRelease(strings.TrimSpace(string(out))); e != nil {
			return e
		}
	}
	data, err := l.asset(t.archive)
	if err != nil {
		return err
	}
	if t.member != "" {
		members, err := unpack(data, t.member, t.name == "limactl")
		if err != nil {
			return err
		}
		data = members[t.member]
		if t.name == "limactl" {
			for _, d := range []string{"share", "share/lima"} {
				if err = privateDir(l.shared(d)); err != nil {
					return err
				}
			}
			if err = atomicWrite(l.shared(agentFile), members[agentFile], 0600); err != nil {
				return err
			}
		}
	}
	if err = privateDir(l.shared("bin")); err != nil {
		return err
	}
	if err = atomicWrite(l.shared("bin", t.name), data, 0700); err != nil {
		return err
	}
	return l.checkTool(t)
}

const agentFile = "share/lima/lima-guestagent.Linux-aarch64.gz"

// Les chemins de l'archive ne deviennent jamais des destinations sur l'hôte.
func unpack(data []byte, exe string, lima bool) (map[string][]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	m := map[string][]byte{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		key := filepath.Clean(h.Name)
		if key != exe && !(lima && key == agentFile) {
			continue
		}
		if h.Typeflag != tar.TypeReg || h.Size > 150<<20 || h.Size <= 0 || m[key] != nil {
			return nil, fmt.Errorf("entrée invalide : %s", key)
		}
		if m[key], err = io.ReadAll(tr); err != nil {
			return nil, err
		}
	}
	if m[exe] == nil || (lima && m[agentFile] == nil) {
		return nil, fmt.Errorf("archive incomplète : %s", exe)
	}
	return m, nil
}

// LC_BUILD_VERSION du limactl Darwin ARM64 officiel 2.2.1, vérifié lors du choix de la version.
// Une version locale déjà opérationnelle est acceptée avant ce contrôle.
func checkLimaRelease(osVersion string) error {
	number, _, _ := strings.Cut(osVersion, ".")
	major, e := strconv.Atoi(number)
	if e != nil || major < 26 {
		return fmt.Errorf("macOS %s : l’archive officielle de secours Lima 2.2.1 cible macOS 26 ou supérieur. Vérifier la présence d’un limactl 2.2.1 compatible dans le PATH", osVersion)
	}
	return nil
}
