// Package server wraps net/http.Server with secure lifecycle defaults.
package server

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"
)

var (
	ErrNilHandler      = errors.New("web/server: nil handler")
	ErrNilListener     = errors.New("web/server: nil listener")
	ErrAlreadyRunning  = errors.New("web/server: server is already running")
	ErrInvalidTimeout  = errors.New("web/server: timeout must not be negative")
	ErrInvalidTLS      = errors.New("web/server: invalid TLS configuration")
	ErrTLSFilesMissing = errors.New("web/server: TLS certificate and key are required")
)

const (
	defaultAddr              = ":8080"
	defaultReadHeaderTimeout = 5 * time.Second
	defaultReadTimeout       = 15 * time.Second
	defaultWriteTimeout      = 15 * time.Second
	defaultIdleTimeout       = 60 * time.Second
	defaultShutdownTimeout   = 10 * time.Second
	defaultMaxHeaderBytes    = 1 << 20
)

// Config controls server binding, timeouts, header limits, and TLS.
type Config struct {
	Addr              string
	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
	MaxHeaderBytes    int
	ShutdownTimeout   time.Duration
	TLSConfig         *tls.Config
	TLSCertFile       string
	TLSKeyFile        string
}

// DefaultConfig returns secure production-oriented HTTP defaults.
func DefaultConfig() Config {
	return Config{
		Addr:              defaultAddr,
		ReadHeaderTimeout: defaultReadHeaderTimeout,
		ReadTimeout:       defaultReadTimeout,
		WriteTimeout:      defaultWriteTimeout,
		IdleTimeout:       defaultIdleTimeout,
		MaxHeaderBytes:    defaultMaxHeaderBytes,
		ShutdownTimeout:   defaultShutdownTimeout,
	}
}

func normalizeConfig(config Config) (Config, error) {
	defaults := DefaultConfig()
	if config.Addr == "" {
		config.Addr = defaults.Addr
	}
	if config.ReadHeaderTimeout == 0 {
		config.ReadHeaderTimeout = defaults.ReadHeaderTimeout
	}
	if config.ReadTimeout == 0 {
		config.ReadTimeout = defaults.ReadTimeout
	}
	if config.WriteTimeout == 0 {
		config.WriteTimeout = defaults.WriteTimeout
	}
	if config.IdleTimeout == 0 {
		config.IdleTimeout = defaults.IdleTimeout
	}
	if config.MaxHeaderBytes == 0 {
		config.MaxHeaderBytes = defaults.MaxHeaderBytes
	}
	if config.ShutdownTimeout == 0 {
		config.ShutdownTimeout = defaults.ShutdownTimeout
	}
	if config.ReadHeaderTimeout < 0 || config.ReadTimeout < 0 || config.WriteTimeout < 0 || config.IdleTimeout < 0 || config.ShutdownTimeout < 0 {
		return Config{}, ErrInvalidTimeout
	}
	if config.MaxHeaderBytes < 0 {
		return Config{}, errors.New("web/server: max header bytes must not be negative")
	}
	if config.TLSConfig != nil {
		config.TLSConfig = config.TLSConfig.Clone()
		if config.TLSConfig.InsecureSkipVerify {
			return Config{}, ErrInvalidTLS
		}
		if config.TLSConfig.MinVersion == 0 {
			config.TLSConfig.MinVersion = tls.VersionTLS12
		}
	}
	return config, nil
}

// Server owns one http.Server and its lifecycle state.
type Server struct {
	config Config
	http   *http.Server

	mu       sync.Mutex
	listener net.Listener
}

// New creates a server around an http.Handler.
func New(handler http.Handler, config Config) (*Server, error) {
	if handler == nil {
		return nil, ErrNilHandler
	}
	normalized, err := normalizeConfig(config)
	if err != nil {
		return nil, err
	}
	httpServer := &http.Server{
		Addr:              normalized.Addr,
		Handler:           handler,
		ReadHeaderTimeout: normalized.ReadHeaderTimeout,
		ReadTimeout:       normalized.ReadTimeout,
		WriteTimeout:      normalized.WriteTimeout,
		IdleTimeout:       normalized.IdleTimeout,
		MaxHeaderBytes:    normalized.MaxHeaderBytes,
		TLSConfig:         normalized.TLSConfig,
	}
	return &Server{config: normalized, http: httpServer}, nil
}

// HTTPServer exposes the underlying standard-library server for advanced
// configuration before startup.
func (s *Server) HTTPServer() *http.Server {
	if s == nil {
		return nil
	}
	return s.http
}

// Config returns a copy of the normalized configuration.
func (s *Server) Config() Config {
	if s == nil {
		return Config{}
	}
	return s.config
}

// ListenAndServe starts HTTP or TLS according to the configured certificate.
func (s *Server) ListenAndServe() error {
	if s == nil || s.http == nil {
		return ErrNilHandler
	}
	if s.config.TLSCertFile != "" || s.config.TLSKeyFile != "" || s.config.TLSConfig != nil {
		return s.ListenAndServeTLS(s.config.TLSCertFile, s.config.TLSKeyFile)
	}
	listener, err := net.Listen("tcp", s.config.Addr)
	if err != nil {
		return err
	}
	return s.Serve(listener)
}

// ListenAndServeTLS starts a TLS listener. The minimum TLS version defaults to
// TLS 1.2 and insecure client verification is rejected.
func (s *Server) ListenAndServeTLS(certFile, keyFile string) error {
	if s == nil || s.http == nil {
		return ErrNilHandler
	}
	tlsConfig, err := s.tlsConfig(certFile, keyFile)
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", s.config.Addr)
	if err != nil {
		return err
	}
	return s.Serve(tls.NewListener(listener, tlsConfig))
}

func (s *Server) tlsConfig(certFile, keyFile string) (*tls.Config, error) {
	config := &tls.Config{MinVersion: tls.VersionTLS12}
	if s.config.TLSConfig != nil {
		config = s.config.TLSConfig.Clone()
	}
	if config.InsecureSkipVerify {
		return nil, ErrInvalidTLS
	}
	if config.MinVersion == 0 {
		config.MinVersion = tls.VersionTLS12
	}
	if certFile == "" && keyFile == "" {
		if len(config.Certificates) == 0 && config.GetCertificate == nil {
			return nil, ErrTLSFilesMissing
		}
		return config, nil
	}
	if certFile == "" || keyFile == "" {
		return nil, ErrTLSFilesMissing
	}
	certificate, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, err
	}
	config.Certificates = []tls.Certificate{certificate}
	return config, nil
}

// Serve accepts connections from listener until Shutdown or Close is called.
func (s *Server) Serve(listener net.Listener) error {
	if s == nil || s.http == nil {
		return ErrNilHandler
	}
	if listener == nil {
		return ErrNilListener
	}
	s.mu.Lock()
	if s.listener != nil {
		s.mu.Unlock()
		return ErrAlreadyRunning
	}
	s.listener = listener
	s.mu.Unlock()
	err := s.http.Serve(listener)
	s.mu.Lock()
	s.listener = nil
	s.mu.Unlock()
	return err
}

// Shutdown gracefully closes listeners and waits for active requests to
// finish until ctx is cancelled.
func (s *Server) Shutdown(ctx context.Context) error {
	if s == nil || s.http == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return s.http.Shutdown(ctx)
}

// ShutdownWithTimeout uses the configured graceful-shutdown timeout.
func (s *Server) ShutdownWithTimeout() error {
	if s == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.config.ShutdownTimeout)
	defer cancel()
	return s.Shutdown(ctx)
}

// Close immediately closes active connections.
func (s *Server) Close() error {
	if s == nil || s.http == nil {
		return nil
	}
	return s.http.Close()
}
