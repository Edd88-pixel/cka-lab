package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestServingCSR(t *testing.T) {
	_, s := sample(t, "standard")
	s.VMs["worker1"].Joined = true
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []string{"ok", "user", "signer", "group", "usage", "hostname", "ip", "signature", "otherName", "unknown", "multiIP"} {
		t.Run(test, func(t *testing.T) {
			var r csr
			r.Spec.Username = "system:node:worker1"
			r.Spec.Groups = []string{"system:nodes", "system:authenticated"}
			r.Spec.SignerName = "kubernetes.io/kubelet-serving"
			r.Spec.Usages = []string{"digital signature", "server auth"}
			req := &x509.CertificateRequest{Subject: pkix.Name{CommonName: r.Spec.Username, Organization: []string{"system:nodes"}}, DNSNames: []string{"worker1"}, IPAddresses: []net.IP{net.ParseIP(s.VMs["worker1"].IP)}}
			switch test {
			case "signer":
				r.Spec.SignerName = "kubernetes.io/kube-apiserver-client"
			case "user":
				r.Spec.Username = "administrator"
			case "group":
				r.Spec.Groups = nil
			case "hostname":
				req.DNSNames = append(req.DNSNames, "foreign")
			case "unknown":
				r.Spec.Username = "system:node:worker3"
			case "usage":
				r.Spec.Usages = append(r.Spec.Usages, "client auth")
			case "ip":
				req.IPAddresses[0] = net.ParseIP("127.0.0.1")
			case "multiIP":
				req.IPAddresses = append(req.IPAddresses, net.ParseIP("192.168.104.24"))
			case "otherName":
				req.Subject.CommonName = "system:node:cp1"
			}
			der, err := x509.CreateCertificateRequest(rand.Reader, req, key)
			if err != nil {
				t.Fatal(err)
			}
			if test == "signature" {
				der[len(der)-1] ^= 1
			}
			r.Spec.Request = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})
			if r.valid(s) != (test == "ok") {
				t.Fatal(test)
			}
		})
	}
}

func TestBalancer(t *testing.T) {
	_, s := sample(t, "ha")
	for _, n := range s.Plan {
		cfg := s.balancer(n)
		if strings.Count(cfg, " server cp") != 3 || strings.Contains(cfg, "0.0.0.0") == kubeNode(n) {
			t.Fatal(n)
		}
		if tool := os.Getenv("CKA_VALIDATE_HAPROXY"); tool != "" {
			cmd := exec.Command(tool, "-c", "-f", "/dev/stdin")
			cmd.Stdin = strings.NewReader(cfg)
			if out, e := cmd.CombinedOutput(); e != nil {
				t.Fatal(n, e, string(out))
			}
		}
	}
}
