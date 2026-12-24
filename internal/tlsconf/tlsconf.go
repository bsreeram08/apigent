// Package tlsconf builds the client TLS configuration that the protocol
// commands take as flags (--insecure, --cacert, --cert, --key, --server-name).
package tlsconf

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
)

// Options are the TLS settings given on the command line.
type Options struct {
	Insecure   bool
	CAFile     string
	CertFile   string
	KeyFile    string
	ServerName string
}

// Build returns the configuration for o, or nil when o is empty and the
// defaults apply. CAFile replaces the system roots.
func (o Options) Build() (*tls.Config, error) {
	if o == (Options{}) {
		return nil, nil
	}
	if (o.CertFile == "") != (o.KeyFile == "") {
		return nil, errors.New("--cert and --key must be given together")
	}
	cfg := &tls.Config{InsecureSkipVerify: o.Insecure, ServerName: o.ServerName}
	if o.CertFile != "" {
		cert, err := tls.LoadX509KeyPair(o.CertFile, o.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("failed to load client certificate: %w", err)
		}
		cfg.Certificates = []tls.Certificate{cert}
	}
	if o.CAFile != "" {
		pem, err := os.ReadFile(o.CAFile)
		if err != nil {
			return nil, fmt.Errorf("failed to read CA file: %w", err)
		}
		cfg.RootCAs = x509.NewCertPool()
		if !cfg.RootCAs.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("no certificate found in CA file %s", o.CAFile)
		}
	}
	return cfg, nil
}
