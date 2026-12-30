package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type lab struct {
	ctx  context.Context
	root string
}

func (l lab) path(parts ...string) string {
	return filepath.Join(l.root, filepath.Join(parts...))
}

func privateDir(dir string) error {
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return checkDir(dir)
}

func atomicWrite(path string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".cka-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (l lab) environment() []string {
	var env []string
	for _, v := range os.Environ() {
		key, _, _ := strings.Cut(v, "=")
		if strings.HasPrefix(key, "LIMA_") || strings.HasPrefix(key, "HELM_") || key == "KUBECONFIG" || key == "KUBECTL_KUBERC" || key == "ZDOTDIR" || key == "PATH" {
			continue
		}
		env = append(env, v)
	}
	return append(env, "LIMA_HOME="+l.path("lima"), "LIMA_USERNET_RESOLVE_IP_ADDRESS_TIMEOUT=10", "KUBECONFIG="+l.path("config"),
		"PATH="+l.shared("bin")+":"+os.Getenv("PATH"), "KUBECTL_KUBERC=false", "KUBECACHEDIR="+l.path("kube-cache"),
		"ZDOTDIR="+l.path("zsh"), "HELM_CONFIG_HOME="+l.path("helm-config"),
		"HELM_CACHE_HOME="+l.path("helm-cache"), "HELM_DATA_HOME="+l.path("helm-data"))
}

func (l lab) command(name string, args ...string) *exec.Cmd {
	local := l.shared("bin", name)
	if _, err := os.Lstat(local); err == nil {
		name = local
	}
	c := exec.Command(name, args...)
	c.Env = l.environment()
	if filepath.Base(name) == "limactl" {
		c.Dir = l.path("home")
		c.Env = append(c.Env, "HOME="+l.shared("lima-client"), "XDG_CONFIG_HOME="+l.path("home", ".config"),
			"XDG_CACHE_HOME="+l.shared("lima-client", ".cache"), "XDG_DATA_HOME="+l.path("home", ".local", "share"))
	}
	return c
}

var confidential = regexp.MustCompile(`(?i)([a-z0-9]{6}\.[a-z0-9]{16}|[a-z0-9+/=_-]{64,}|(?:password|token|authorization|client-key-data|private key)[^\n]*)`)

func diagnostic(data string) string {
	s := confidential.ReplaceAllString(strings.TrimSpace(data), "[masqué]")
	if len(s) > 1000 {
		s = s[len(s)-1000:]
	}
	return strings.Map(func(r rune) rune {
		if r < 32 && r != '\n' {
			return -1
		}
		return r
	}, s)
}

// Seul stderr des opérations internes sert au diagnostic. Le shell possède ses trois flux.
func (l lab) run(limit time.Duration, input io.Reader, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(l.ctx, limit)
	defer cancel()
	c := l.command(name, args...)
	if c.Err != nil {
		return nil, c.Err
	}
	cmd := exec.CommandContext(ctx, c.Path, args...)
	cmd.Env, cmd.Dir = c.Env, c.Dir
	cmd.Stdin = input
	cmd.WaitDelay = 3 * time.Second
	if name == "limactl" && len(args) > 1 && args[0] == "--tty=false" && args[1] == "shell" {
		shellGroup(cmd, false)
	}
	var out, errout bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errout
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("%s : %w", name, ctx.Err())
	}
	if err != nil {
		return nil, fmt.Errorf("%s : %w %s", name, err, diagnostic(errout.String()))
	}
	if name == "limactl" && len(args) == 3 && args[0] == "--tty=false" && args[1] == "stop" {
		if err = stopReport(errout.Bytes()); err != nil {
			return nil, err
		}
	}
	return out.Bytes(), nil
}

func (l lab) lima(limit time.Duration, in io.Reader, args ...string) ([]byte, error) {
	return l.run(limit, in, "limactl", append([]string{"--tty=false"}, args...)...)
}

func (l lab) guest(node string, in io.Reader, args ...string) ([]byte, error) {
	out, err := l.lima(15*time.Minute, in, append([]string{"shell", "--workdir=/", node, "sudo", "-n"}, args...)...)
	if err != nil {
		return nil, fmt.Errorf("%s (cka ssh %s) : %w", node, node, err)
	}
	return out, nil
}

func (l lab) kube(input io.Reader, args ...string) ([]byte, error) {
	if err := l.checkAdmin(); err != nil {
		return nil, err
	}
	return l.run(3*time.Minute, input, "kubectl", append([]string{"--kubeconfig=" + l.path("admin.json"), "--request-timeout=45s"}, args...)...)
}
