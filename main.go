package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"slices"
	"syscall"
)

const usage = `cka 1.0.0 — lab Kubernetes Apple Silicon
  cka start [standard|manual|upgrade|ha]   ouvrir le terminal du profil
  cka ssh base|cp1|worker1|…               entrer dans une VM
  cka status | stop | reset | destroy
  cka node list | add worker3 | stop NOM | start NOM | restart NOM
  cka node remove NOM | reset NOM           workers seulement
  cka config                                importer admin.conf de cp1
  cka config restore                        rétablir le kubeconfig local vérifié
  cka certs                                 approuver les CSR kubelet vérifiées
  cka --profile NOM COMMANDE                choisir un profil explicitement
Sans profil, le dernier utilisé est sélectionné (standard initialement).`

func main() {
	err := run(os.Args[1:])
	if err == nil {
		return
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && err == exit {
		if signal, ok := exit.Sys().(syscall.WaitStatus); ok && signal.Signaled() {
			os.Exit(128 + int(signal.Signal()))
		}
		os.Exit(exit.ExitCode())
	}
	if errors.Is(err, context.Canceled) {
		os.Exit(130)
	}
	fmt.Fprintln(os.Stderr, "cka •", err)
	os.Exit(1)
}

func run(args []string) error {
	if len(args) == 2 && args[0] == "__watch" {
		return watcher(args[1])
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		fmt.Println(usage)
		return nil
	}
	if args[0] == "--version" {
		fmt.Printf("cka 1.0.0 %s/%s\n", runtime.GOOS, runtime.GOARCH)
		return nil
	}
	p, cmd, err := parse(args)
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer cancel()
	root, guard, err := workspace(ctx)
	if err != nil {
		return err
	}
	r := &request{guard: guard, op: cmd[0]}
	defer r.close()
	l, err := selectLab(ctx, root, p, cmd[0])
	if err != nil {
		return err
	}
	s, err := l.load()
	if err != nil {
		return err
	}
	live, err := l.active()
	if err != nil {
		return err
	}
	r.lab, r.s, r.live = l, s, live
	query := cmd[0] == "status" || cmd[0] == "node" && cmd[1] == "list"
	if len(live) > 0 {
		c, err := l.connect()
		if err == nil {
			c.Close()
		} else if query || cmd[0] == "stop" {
			fmt.Fprintln(os.Stderr, "Incident de suivi, arrêt manuel disponible :", err)
		} else {
			return err
		}
	}
	if query {
		return l.status(s, live)
	}
	return r.execute(cmd, cancel)
}

func (r *request) execute(cmd []string, cancel func()) error {
	l, s, live := r.lab, r.s, r.live
	if err := atomicWrite(l.path("generation"), []byte(randomID()), 0600); err != nil {
		return err
	}
	if cmd[0] == "config" && len(cmd) == 2 {
		r.op = "restore"
		return r.restore()
	}
	if err := l.ensure(tools[0]); err != nil {
		return err
	}
	switch cmd[0] {
	case "stop":
		return r.stop()
	case "destroy", "reset":
		ok, err := r.erase()
		if err != nil || !ok || cmd[0] == "destroy" {
			return err
		}
		if s, err = l.load(); err != nil {
			return err
		}
	case "node", "config", "certs":
		if len(live) == 0 {
			return errors.New("ouvrir d’abord cka start ou cka ssh dans un autre terminal")
		}
		if _, err := l.inspect(s); err != nil {
			return err
		}
		if cmd[0] == "config" {
			return r.importConfig()
		}
		if cmd[0] == "certs" {
			return l.approve(s)
		}
		return r.node(cmd[1:])
	}
	return l.enter(s, cmd, r.guard, cancel)
}

func parse(args []string) (string, []string, error) {
	var p string
	if args[0] == "--profile" {
		if len(args) < 3 || !slices.Contains(profiles, args[1]) {
			return "", nil, errors.New(usage)
		}
		p, args = args[1], args[2:]
	}
	if args[0] == "start" && len(args) == 2 && p == "" && slices.Contains(profiles, args[1]) {
		p, args = args[1], args[:1]
	}
	valid := len(args) == 1 && slices.Contains([]string{"start", "status", "reset", "destroy", "stop", "config", "certs"}, args[0])
	if args[0] == "config" && len(args) == 2 && args[1] == "restore" {
		valid = true
	}
	if args[0] == "ssh" {
		valid = len(args) == 2 && slices.Contains(nodes, args[1])
	}
	if args[0] == "node" {
		valid = len(args) == 2 && args[1] == "list" || len(args) == 3 && slices.Contains(nodes, args[2]) && slices.Contains([]string{"add", "remove", "start", "stop", "restart", "reset"}, args[1])
	}
	if !valid {
		return "", nil, errors.New(usage)
	}
	return p, args, nil
}

func (l lab) enter(s *state, cmd []string, guard *os.File, cancel func()) error {
	node, kind := "", "shell"
	if cmd[0] == "ssh" {
		node = cmd[1]
		kind = "ssh-" + node
		if s.VMs[node] == nil {
			return fmt.Errorf("%s absent : cka start", node)
		}
		if s.Off[node] {
			return fmt.Errorf("%s arrêté volontairement : cka node start %s", node, node)
		}
	}
	if node == "" && s.Ready {
		if err := l.checkTarget(s); err != nil {
			return err
		}
	}
	session, err := l.register(kind)
	if err != nil {
		return err
	}
	defer session.close()
	if node == "" {
		err = l.start(s)
	} else {
		err = l.boot(s, node, rescueSSH)
	}
	if err != nil {
		return err
	}
	if node != "" {
		if err = atomicWrite(l.shared("current"), []byte(l.profile()), 0600); err != nil {
			return err
		}
	}
	if node == "" {
		if err = l.checkSession(s); err != nil {
			return err
		}
	}
	if err = guard.Close(); err != nil {
		return err
	}
	cancel()
	return l.terminal(session, node)
}
