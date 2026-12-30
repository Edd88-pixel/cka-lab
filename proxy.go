package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net"
	"time"
)

// Deux HAProxy indépendants sur lb1 et base. Le client valide aussi TLS de bout en bout.
func (l lab) proxy() (net.Listener, error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:16446")
	if err != nil {
		return nil, err
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go l.relay(c, []string{"127.0.0.1:16444", "127.0.0.1:16445"})
		}
	}()
	return ln, nil
}

func (l lab) relay(c net.Conn, targets []string) {
	defer c.Close()
	data, err := l.adminData()
	var cfg clientConfig
	if err != nil || json.Unmarshal(data, &cfg) != nil || len(cfg.Clusters) != 1 {
		return
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(cfg.Clusters[0].Cluster.CA) {
		return
	}
	for _, addr := range targets {
		d := net.Dialer{Timeout: 2 * time.Second}
		check, err := tls.DialWithDialer(&d, "tcp4", addr, &tls.Config{RootCAs: pool, ServerName: "127.0.0.1", MinVersion: tls.VersionTLS12})
		if err != nil {
			continue
		}
		check.Close()
		upstream, err := d.Dial("tcp4", addr)
		if err != nil {
			continue
		}
		defer upstream.Close()
		go func() { io.Copy(upstream, c); upstream.(*net.TCPConn).CloseWrite() }()
		io.Copy(c, upstream)
		return
	}
}
