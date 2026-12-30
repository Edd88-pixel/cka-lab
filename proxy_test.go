package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRelayUsesAdministrativeCAAndSurvivesEdits(t *testing.T) {
	l, s := sample(t, "ha")
	for n, m := range s.VMs {
		m.Dir = 42
		m.YAML = n
	}
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/readyz" || r.TLS == nil {
			http.Error(w, "invalide", 400)
			return
		}
		io.WriteString(w, "ok")
	}))
	defer api.Close()
	cert := api.Certificate()
	cfg := clientConfig{Clusters: []clusterEntry{{Name: "cka"}}}
	cfg.Clusters[0].Cluster.CA = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})
	admin, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s.AdminSHA = digest(admin)
	if err = l.save(s); err != nil {
		t.Fatal(err)
	}
	for path, contents := range map[string][]byte{"admin.json": admin, "config": []byte("current-context: edition")} {
		if err = atomicWrite(l.path(path), contents, 0600); err != nil {
			t.Fatal(err)
		}
	}
	proxy, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	invalid := httptest.NewServer(http.NotFoundHandler())
	defer invalid.Close()
	go func() {
		c, e := proxy.Accept()
		if e == nil {
			l.relay(c, []string{invalid.Listener.Addr().String(), api.Listener.Addr().String()})
		}
	}()
	ca := x509.NewCertPool()
	ca.AddCert(cert)
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: ca, MinVersion: tls.VersionTLS12}, DisableKeepAlives: true}
	cl := http.Client{Transport: tr, Timeout: 5 * time.Second}
	r, err := cl.Get("https://" + proxy.Addr().String() + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	result, err := io.ReadAll(r.Body)
	if err != nil || string(result) != "ok" {
		t.Fatal("bascule TLS", err)
	}
}
