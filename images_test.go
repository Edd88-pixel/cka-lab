package main

import (
	"bytes"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestCoreImages(t *testing.T) {
	pinned := map[string]string{}
	re := regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	for line := range strings.Lines(string(coreLock)) {
		fields := strings.Fields(line)
		if len(fields) != 4 || !strings.HasPrefix(fields[0], "registry.k8s.io/") || !re.MatchString(fields[1]) || !re.MatchString(fields[2]) || pinned[fields[0]] != "" {
			t.Fatal(line)
		}
		switch fields[3] {
		case "all", "v1.36.8", "v1.37.4":
			pinned[fields[0]] = fields[3]
		default:
			t.Fatal("version d’image invalide", fields[0])
		}
	}
	if len(pinned) != 13 {
		t.Fatal(len(pinned))
	}
	for _, p := range []string{"upgrade", "standard"} {
		l, _ := sample(t, p)
		tool := os.Getenv("CKA_VALIDATE_KUBEADM")
		if p == "upgrade" {
			tool = os.Getenv("CKA_VALIDATE_OLD")
		}
		if tool == "" {
			continue
		}
		out, err := exec.Command(tool, "config", "images", "list", "--kubernetes-version", l.version()).Output()
		if err != nil {
			t.Fatal(err)
		}
		lines := bytes.Fields(out)
		if len(lines) != 7 {
			t.Fatal(len(lines))
		}
		for _, img := range lines {
			if v := pinned[string(img)]; v != "all" && v != l.version() {
				t.Fatal(string(img))
			}
		}
	}
}

func TestRuntimeTags(t *testing.T) {
	const name = "registry.k8s.io/pause:3.10.2"
	const full = `registry.k8s.io/kube-apiserver:v1.37.4
registry.k8s.io/kube-controller-manager:v1.37.4
registry.k8s.io/kube-scheduler:v1.37.4
registry.k8s.io/kube-proxy:v1.37.4
registry.k8s.io/coredns/coredns:v1.14.6
registry.k8s.io/pause:3.10.2
registry.k8s.io/etcd:3.7.0-0`
	var index, arm string
	for line := range strings.Lines(string(coreLock)) {
		p := strings.Fields(line)
		if p[0] == name {
			index, arm = p[1], p[2]
		}
	}
	if index == "" || arm == "" {
		t.Fatal("pause absent du verrou")
	}
	dir := t.TempDir()
	files := map[string]string{
		"core.lock": string(coreLock),
		"images.sh": string(imageScript),
		"kubeadm": `#!/bin/sh
printf '%s\n' "$INVENTORY"`,
		"crictl": `#!/bin/sh
case "$1" in
  inspecti) [ "$2" != "$IMAGE" ] || [ "$MISSING" = false ] || exit 1
    echo '{"status":{"repoDigests":[]}}' ;;
  pull) [ "$2" = "$IMAGE" ] && touch pulled ;;
  *) exit 2 ;;
esac`,
		"ctr": `#!/bin/sh
[ "$*" = "-n k8s.io images list" ] || exit 1
printf 'REF TYPE DIGEST SIZE PLATFORMS LABELS\n'
awk -v target="$IMAGE" '$1!=target {print $1,"mime",$2}' "$LOCK"
printf '%s-copy mime %s 300KiB linux/arm64 -\n' "$IMAGE" "$ARM"
printf '%s mime %s 300KiB linux/arm64 -\n' "$IMAGE" "$DIGEST"
exit "$RESULT"`,
	}
	for n, content := range files {
		if err := os.WriteFile(dir+"/"+n, []byte(content), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		title, actual, status, inventory string
		missing, ok                      bool
	}{
		{"index", index, "0", full, false, true},
		{"import ARM64", arm, "0", full, false, true},
		{"inconnue", "sha256:" + strings.Repeat("f", 64), "0", full, false, false},
		{"sans empreinte", "", "0", full, false, false},
		{"inventaire en échec", arm, "1", full, false, false},
		{"liste tronquée", arm, "0", "registry.k8s.io/kube-apiserver:v1.37.4", false, false},
		{"doublon", arm, "0", full + "\n" + name, false, false},
		{"sans tag", arm, "0", strings.Replace(full, "kube-proxy:v1.37.4", "kube-proxy", 1), false, false},
		{"proxy ancien", arm, "0", strings.Replace(full, "kube-proxy:v1.37.4", "kube-proxy:v1.36.8", 1), false, false},
		{"etcd ancien", arm, "0", strings.Replace(full, "etcd:3.7.0-0", "etcd:3.6.8-0", 1), false, false},
		{"DNS ancien", arm, "0", strings.Replace(full, "coredns:v1.14.6", "coredns:v1.14.2", 1), false, false},
		{"absente", index, "0", full, true, true},
	} {
		t.Run(tc.title, func(t *testing.T) {
			cmd := exec.Command("/bin/bash", dir+"/images.sh", "v1.37.4", "worker1")
			cmd.Dir = t.TempDir()
			cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin", "IMAGE=" + name, "ARM=" + arm, "DIGEST=" + tc.actual,
				"LOCK=" + dir + "/core.lock", "TMPDIR=" + cmd.Dir, "INVENTORY=" + tc.inventory,
				"RESULT=" + tc.status, "MISSING=" + strconv.FormatBool(tc.missing)}
			if b, err := cmd.CombinedOutput(); (err == nil) != tc.ok {
				t.Fatalf("statut %v : %s", err, b)
			}
			if _, err := os.Stat(cmd.Dir + "/pulled"); (err == nil) != tc.missing {
				t.Fatal("téléchargement inattendu ou absent")
			}
		})
	}
}
