package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"slices"
	"strings"
	"time"
)

type csr struct {
	Metadata struct{ Name string }
	Spec     struct {
		SignerName, Username string
		Groups, Usages       []string
		Request              []byte
	}
	Status struct{ Conditions []struct{ Type string } }
}

func (r csr) valid(s *state) bool {
	name, ok := strings.CutPrefix(r.Spec.Username, "system:node:")
	m := s.VMs[name]
	if !ok || m == nil || !kubeNode(name) || !m.Joined || !slices.Contains(r.Spec.Groups, "system:nodes") {
		return false
	}
	if r.Spec.SignerName != "kubernetes.io/kubelet-serving" || !slices.Contains(r.Spec.Usages, "server auth") {
		return false
	}
	for _, u := range r.Spec.Usages {
		if !slices.Contains([]string{"digital signature", "key encipherment", "server auth"}, u) {
			return false
		}
	}
	b, rest := pem.Decode(r.Spec.Request)
	if b == nil || b.Type != "CERTIFICATE REQUEST" || len(bytes.TrimSpace(rest)) > 0 {
		return false
	}
	req, err := x509.ParseCertificateRequest(b.Bytes)
	if err != nil || req.CheckSignature() != nil || req.Subject.CommonName != r.Spec.Username ||
		!slices.Equal(req.Subject.Organization, []string{"system:nodes"}) {
		return false
	}
	if len(req.IPAddresses) != 1 || !req.IPAddresses[0].Equal(net.ParseIP(m.IP)) || len(req.EmailAddresses)+len(req.URIs) != 0 {
		return false
	}
	for _, dns := range req.DNSNames {
		if dns != name {
			return false
		}
	}
	for _, e := range req.Extensions {
		if e.Id.String() != "2.5.29.17" {
			return false
		}
	}
	return true
}

func (l lab) approve(s *state) error {
	data, err := l.kube(nil, "get", "csr", "-o", "json")
	if err != nil {
		return err
	}
	var list struct{ Items []csr }
	if err = json.Unmarshal(data, &list); err != nil {
		return err
	}
	for _, r := range list.Items {
		if len(r.Status.Conditions) != 0 || !r.valid(s) {
			continue
		}
		if _, err = l.kube(nil, "certificate", "approve", "--", r.Metadata.Name); err != nil {
			return err
		}
		fmt.Println("Certificat kubelet vérifié •", r.Spec.Username)
	}
	return nil
}

// Une autorité propre au service évite de désactiver TLS dans l'API agrégée.
func metricsTLS() (string, []byte, error) {
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign, Subject: pkix.Name{CommonName: "cka-metrics"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(2, 0, 0)}
	issuer, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", nil, err
	}
	root, err := x509.CreateCertificate(rand.Reader, ca, ca, issuer.Public(), issuer)
	if err != nil {
		return "", nil, err
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), DNSNames: []string{"metrics-server.kube-system.svc", "metrics-server.kube-system.svc.cluster.local"},
		NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", nil, err
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, ca, key.Public(), issuer)
	if err != nil {
		return "", nil, err
	}
	priv, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", nil, err
	}
	encode := func(t string, data []byte) string {
		return base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: t, Bytes: data}))
	}
	secret := fmt.Sprintf(`apiVersion: v1
kind: Secret
metadata:
  namespace: kube-system
  name: cka-metrics-tls
type: kubernetes.io/tls
data:
  tls.crt: %s
  tls.key: %s
---
`, encode("CERTIFICATE", der), encode("PRIVATE KEY", priv))
	return encode("CERTIFICATE", root), []byte(secret), nil
}

func metricsManifest(b []byte) ([]byte, error) {
	ca, secret, err := metricsTLS()
	if err != nil {
		return nil, err
	}
	m := strings.NewReplacer(
		"insecureSkipTLSVerify: true", "caBundle: "+ca,
		"- --cert-dir=/tmp", `- --tls-cert-file=/tls/tls.crt
        - --tls-private-key-file=/tls/tls.key
        - --kubelet-certificate-authority=/var/run/secrets/kubernetes.io/serviceaccount/ca.crt`,
		"        volumeMounts:\n", "        volumeMounts:\n        - name: tls\n          mountPath: /tls\n          readOnly: true\n",
		"      volumes:\n", "      volumes:\n      - name: tls\n        secret:\n          secretName: cka-metrics-tls\n").Replace(string(b))
	if strings.Contains(m, "insecure") || !strings.Contains(m, "caBundle: ") || !strings.Contains(m, "secretName: cka-metrics-tls") {
		return nil, errors.New("manifeste Metrics Server inattendu")
	}
	return append(secret, m...), nil
}
