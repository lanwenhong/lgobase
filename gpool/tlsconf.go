package gpool

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
)

// TlsMode selects the TLS authentication mode for a client connection.
type TlsMode int

const (
	// TlsModeNone disables TLS.
	TlsModeNone TlsMode = iota
	// TlsModeOneWay enables server-only authentication: the server presents a
	// certificate and the client verifies it against the provided CA.
	TlsModeOneWay
	// TlsModeMutual enables mutual TLS: in addition to verifying the server,
	// the client presents its own certificate, which the server verifies.
	TlsModeMutual
)

// BuildTlsClientConfig builds a *tls.Config for a client connection.
//
//	mode TlsModeNone   -> returns (nil, nil), TLS disabled.
//	mode TlsModeOneWay -> caPEM and serverName are required.
//	mode TlsModeMutual -> caPEM, serverName, certPEM and keyPEM are required.
//
// The returned config must not be modified once used, and it can be shared
// across connections; build it once at startup.
func BuildTlsClientConfig(mode TlsMode, caPEM, certPEM, keyPEM []byte, serverName string) (*tls.Config, error) {
	switch mode {
	case TlsModeNone:
		return nil, nil
	case TlsModeOneWay, TlsModeMutual:
		// handled below
	default:
		return nil, fmt.Errorf("gpool: unknown TlsMode %d", mode)
	}

	if len(caPEM) == 0 {
		return nil, fmt.Errorf("gpool: caPEM is required for TlsMode %d", mode)
	}
	rootCAs := x509.NewCertPool()
	if !rootCAs.AppendCertsFromPEM(caPEM) {
		return nil, fmt.Errorf("gpool: failed to parse caPEM")
	}

	cfg := &tls.Config{
		RootCAs:    rootCAs,
		ServerName: serverName,
		MinVersion: tls.VersionTLS12,
	}

	if mode == TlsModeMutual {
		if len(certPEM) == 0 || len(keyPEM) == 0 {
			return nil, fmt.Errorf("gpool: certPEM and keyPEM are required for TlsModeMutual")
		}
		clientCert, err := tls.X509KeyPair(certPEM, keyPEM)
		if err != nil {
			return nil, fmt.Errorf("gpool: failed to load client certificate: %w", err)
		}
		cfg.Certificates = []tls.Certificate{clientCert}
	}

	return cfg, nil
}
