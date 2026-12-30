package main

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

//go:embed assets/downloads.lock
var lockfile string

type artifact struct{ name, sum, url string }

func catalogue() []artifact {
	var list []artifact
	for line := range strings.Lines(lockfile) {
		f := strings.Fields(line)
		list = append(list, artifact{f[0], f[1], f[2]})
	}
	return list
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func (a artifact) verify(data []byte) error {
	if digest(data) != a.sum {
		return fmt.Errorf("%s : SHA-256 incorrect, utilisation refusée", a.name)
	}
	return nil
}

func (l lab) download(a artifact) ([]byte, error) {
	dir := l.shared("cache")
	if err := privateDir(dir); err != nil {
		return nil, err
	}
	file := l.shared("cache", a.sum)
	if data, err := os.ReadFile(file); err == nil {
		return data, a.verify(data)
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	fmt.Fprintln(os.Stderr, "Téléchargement vérifié à réception •", a.name)
	ctx, cancel := context.WithTimeout(l.ctx, 8*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", a.url, nil)
	if err != nil {
		return nil, err
	}
	// Le serveur de distribution peut être lent après une redirection.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSHandshakeTimeout = time.Minute
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if r.URL.Scheme != "https" || len(via) > 8 {
			return errors.New("redirection refusée")
		}
		return nil
	}}
	if req.URL.Scheme != "https" {
		return nil, errors.New("HTTPS requis")
	}
	res, err := client.Do(req)
	if err != nil {
		// Les redirections de GitHub incluent des signatures temporaires.
		var requestError *url.Error
		if errors.As(err, &requestError) {
			err = requestError.Err
		}
		return nil, fmt.Errorf("%s : %s", a.name, diagnostic(err.Error()))
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("%s : HTTP %d", a.name, res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 128<<20))
	if err != nil {
		return nil, err
	}
	if err = a.verify(data); err != nil {
		return nil, err
	}
	return data, atomicWrite(file, data, 0600)
}

func (l lab) asset(name string) ([]byte, error) {
	for _, a := range catalogue() {
		if a.name == name {
			return l.download(a)
		}
	}
	return nil, fmt.Errorf("source inconnue : %s", name)
}
