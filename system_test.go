package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestDownloadHidesSignedURL(t *testing.T) {
	// Un serveur HTTP local ne peut pas terminer la négociation TLS.
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	url := strings.Replace(server.URL, "http://", "https://", 1) + "/outil?sig=signature-privee"
	_, err := testLab(t).download(artifact{"outil", digest(nil), url})
	if err == nil || !strings.Contains(err.Error(), "HTTP response to HTTPS client") {
		t.Fatalf("cause réseau absente : %v", err)
	}
	if strings.Contains(err.Error(), "signature-privee") {
		t.Fatal("URL de téléchargement signée exposée")
	}
}

func TestResumedMetrics(t *testing.T) {
	plan := []string{"base", "lb1", "cp1", "worker1"}
	cp := "cp1  240m  12%  1Gi  26%\n"
	worker := "worker1  61m  3%  500Mi  25%\n"
	for _, report := range []string{"", cp, cp + cp, worker, cp + "worker1  <unknown>  3%  500Mi  25%", cp + "worker1"} {
		if resumedMetrics(plan, []byte(report)) == nil {
			t.Fatalf("mesures incomplètes acceptées : %q", report)
		}
	}
	if err := resumedMetrics(plan, []byte(worker+cp)); err != nil {
		t.Fatal(err)
	}
}

func testLab(t *testing.T) lab {
	t.Helper()
	l := lab{context.Background(), t.TempDir() + "/standard"}
	if err := os.Mkdir(l.root, 0700); err != nil {
		t.Fatal(err)
	}
	return l
}
func TestCatalogue(t *testing.T) {
	seen := map[string]bool{}
	for _, a := range catalogue() {
		if seen[a.name] || !strings.HasPrefix(a.url, "https://") || len(a.sum) != 64 || a.verify([]byte("corrupt")) == nil {
			t.Fatal(a.name)
		}
		seen[a.name] = true
	}
	if len(seen) != 23 {
		t.Fatal(seen)
	}
}
func TestCache(t *testing.T) {
	l := testLab(t)
	data := []byte("test")
	a := artifact{"example", digest(data), "http://localhost"}
	if _, e := l.download(a); e == nil {
		t.Fatal("HTTP accepté")
	}
	for _, s := range []string{"test", "autre"} {
		if err := atomicWrite(l.shared("cache", a.sum), []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
		_, e := l.download(a)
		if (e == nil) != (s == "test") {
			t.Fatal(s, e)
		}
	}
}
func TestPrivate(t *testing.T) {
	l := testLab(t)
	if err := os.Symlink(l.root, l.path("link")); err != nil {
		t.Fatal(err)
	}
	if privateDir(l.path("link")) == nil {
		t.Fatal("lien accepté")
	}
	if strings.Contains(diagnostic("oops abc123.0123456789abcdef"), "abc123") {
		t.Fatal("fuite")
	}
}
func TestMissingTool(t *testing.T) {
	l := testLab(t)
	t.Setenv("PATH", l.root)
	if l.checkTool(tools[0]) == nil {
		t.Fatal("limactl manquant")
	}
}

func TestLimaReleaseTarget(t *testing.T) {
	for _, osVersion := range []string{"", "14.5", "15.6.1", "inconnu"} {
		if checkLimaRelease(osVersion) == nil {
			t.Fatal(osVersion)
		}
	}
	for _, osVersion := range []string{"26.0", "26.3.1", "27"} {
		if err := checkLimaRelease(osVersion); err != nil {
			t.Fatal(err)
		}
	}
}
