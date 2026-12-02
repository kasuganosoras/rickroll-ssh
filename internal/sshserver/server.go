// Package sshserver implements the fake SSH daemon and its interactive shell.
package sshserver

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/akkariin/rickroll/internal/config"
	"github.com/akkariin/rickroll/internal/player"
	"github.com/akkariin/rickroll/internal/stats"
	"golang.org/x/crypto/ssh"
)

// Server accepts SSH connections and drops every successful login into the
// fake zsh shell.
type Server struct {
	cfg    config.Config
	log    *slog.Logger
	player *player.Player
	sshCfg *ssh.ServerConfig
	stats  *stats.Store
	sem    chan struct{}

	mu       sync.Mutex
	listener net.Listener
	conns    map[net.Conn]struct{}
	closed   bool
	wg       sync.WaitGroup
}

// visitor accumulates data for one authenticated SSH connection. It is written
// only if at least one Rickroll playback started.
type visitor struct {
	ip      string
	user    string
	started time.Time
	plays   atomic.Int64
}

// New prepares the daemon: it loads the animation and prepares the host key.
func New(cfg config.Config, logger *slog.Logger) (*Server, error) {
	if logger == nil {
		logger = slog.Default()
	}
	signer, fingerprint, err := loadOrCreateHostKey(cfg.Server.HostKey, logger)
	if err != nil {
		return nil, err
	}
	p, err := player.New(cfg.Playback.Speed)
	if err != nil {
		return nil, fmt.Errorf("load animation: %w", err)
	}
	store, err := stats.New(cfg.Stats.File)
	if err != nil {
		return nil, fmt.Errorf("open visitor stats: %w", err)
	}

	s := &Server{
		cfg:    cfg,
		log:    logger,
		player: p,
		stats:  store,
		sem:    make(chan struct{}, cfg.Server.MaxConnections),
		conns:  make(map[net.Conn]struct{}),
	}

	wantUser := []byte(cfg.Auth.Username)
	wantPass := []byte(cfg.Auth.Password)
	s.sshCfg = &ssh.ServerConfig{
		ServerVersion: cfg.Server.SSHBanner,
		MaxAuthTries:  cfg.Auth.MaxAttempts,
		PasswordCallback: func(conn ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			userOK := subtle.ConstantTimeCompare([]byte(conn.User()), wantUser) == 1
			passOK := subtle.ConstantTimeCompare(password, wantPass) == 1
			if userOK && passOK {
				logger.Info("login accepted",
					"user", conn.User(),
					"remote", conn.RemoteAddr().String())
				return nil, nil
			}
			logger.Warn("login rejected",
				"user", conn.User(),
				"remote", conn.RemoteAddr().String())
			return nil, errors.New("permission denied")
		},
	}
	if cfg.Auth.AcceptAnyKey {
		s.sshCfg.PublicKeyCallback = func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if subtle.ConstantTimeCompare([]byte(conn.User()), wantUser) != 1 {
				logger.Warn("public key rejected: wrong user",
					"user", conn.User(),
					"remote", conn.RemoteAddr().String(),
					"key_type", key.Type(),
					"fingerprint", ssh.FingerprintSHA256(key))
				return nil, errors.New("permission denied")
			}
			logger.Info("login accepted with any public key",
				"user", conn.User(),
				"remote", conn.RemoteAddr().String(),
				"key_type", key.Type(),
				"fingerprint", ssh.FingerprintSHA256(key))
			return nil, nil
		}
	}
	s.sshCfg.AddHostKey(signer)

	logger.Info("ssh host key ready", "fingerprint", fingerprint)
	logger.Info("animation ready", "detail", p.Info())
	if store.Enabled() {
		logger.Info("visitor stats enabled", "file", cfg.Stats.File)
	}
	return s, nil
}

// Close stops the listener and disconnects active clients.
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	ln := s.listener
	conns := make([]net.Conn, 0, len(s.conns))
	for c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.Unlock()

	if ln != nil {
		_ = ln.Close()
	}
	for _, c := range conns {
		_ = c.Close()
	}
	return nil
}

// Addr reports the bound listener address, or an empty string before Serve.
func (s *Server) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listener == nil {
		return ""
	}
	return s.listener.Addr().String()
}

// Serve listens until ctx is cancelled or the listener fails. It also waits
// for active sessions to unwind.
func (s *Server) Serve(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.cfg.Server.Listen)
	if err != nil {
		return err
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = ln.Close()
		return nil
	}
	s.listener = ln
	s.mu.Unlock()

	stop := context.AfterFunc(ctx, func() { _ = s.Close() })
	defer stop()
	defer s.wg.Wait()

	s.log.Info("listening for ssh connections", "addr", ln.Addr().String())

	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return fmt.Errorf("accept: %w", err)
		}
		select {
		case s.sem <- struct{}{}:
		default:
			s.log.Warn("connection limit reached", "remote", conn.RemoteAddr().String())
			_ = conn.Close()
			continue
		}
		if !s.track(conn) {
			<-s.sem
			_ = conn.Close()
			return nil
		}
		s.wg.Add(1)
		go func(conn net.Conn) {
			defer s.wg.Done()
			defer func() { <-s.sem }()
			defer s.untrack(conn)
			s.handleConn(ctx, conn)
		}(conn)
	}
}

func (s *Server) track(c net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	s.conns[c] = struct{}{}
	return true
}

func (s *Server) untrack(c net.Conn) {
	s.mu.Lock()
	delete(s.conns, c)
	s.mu.Unlock()
}

func (s *Server) handleConn(ctx context.Context, raw net.Conn) {
	remote := raw.RemoteAddr().String()
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("ssh connection panic recovered", "remote", remote, "panic", r)
		}
	}()
	_ = raw.SetDeadline(time.Now().Add(time.Duration(s.cfg.Server.HandshakeTimeoutSeconds) * time.Second))
	conn, chans, reqs, err := ssh.NewServerConn(raw, s.sshCfg)
	_ = raw.SetDeadline(time.Time{})
	if err != nil {
		s.log.Debug("ssh handshake failed", "remote", remote, "error", err)
		return
	}
	defer conn.Close()
	vis := &visitor{ip: clientIP(raw.RemoteAddr()), user: conn.User(), started: time.Now()}
	defer func() {
		if !s.stats.Enabled() || vis.plays.Load() == 0 {
			return
		}
		ended := time.Now()
		rec := stats.Visit{
			IP:         vis.ip,
			User:       vis.user,
			Started:    vis.started,
			Ended:      ended,
			DurationMS: ended.Sub(vis.started).Milliseconds(),
			Playbacks:  int(vis.plays.Load()),
		}
		if err := s.stats.Record(rec); err != nil {
			s.log.Error("record visitor stats", "remote", remote, "error", err)
			return
		}
		s.log.Info("visitor recorded",
			"ip", rec.IP,
			"duration", (time.Duration(rec.DurationMS) * time.Millisecond).String(),
			"playbacks", rec.Playbacks)
	}()
	s.log.Info("ssh session opened", "remote", remote, "user", conn.User(), "client", string(conn.ClientVersion()))

	go ssh.DiscardRequests(reqs)
	for newChan := range chans {
		if newChan.ChannelType() != "session" {
			_ = newChan.Reject(ssh.UnknownChannelType, "only session channels are supported")
			continue
		}
		ch, requests, err := newChan.Accept()
		if err != nil {
			s.log.Debug("accept session channel", "remote", remote, "error", err)
			continue
		}
		s.wg.Add(1)
		go func(ch ssh.Channel, requests <-chan *ssh.Request) {
			defer s.wg.Done()
			s.handleSession(ctx, conn, ch, requests, vis)
		}(ch, requests)
	}
	s.log.Info("ssh session closed", "remote", remote)
}

// loadOrCreateHostKey reuses an existing private key, or creates a persistent
// Ed25519 identity on first run. If the file cannot be written (for example in
// a read-only container), the server still starts with an ephemeral key.
func loadOrCreateHostKey(path string, logger *slog.Logger) (ssh.Signer, string, error) {
	data, err := os.ReadFile(path)
	if err == nil {
		signer, err := ssh.ParsePrivateKey(data)
		if err != nil {
			return nil, "", fmt.Errorf("parse host key %q: %w", path, err)
		}
		return signer, ssh.FingerprintSHA256(signer.PublicKey()), nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, "", fmt.Errorf("read host key %q: %w", path, err)
	}

	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, "", fmt.Errorf("generate host key: %w", err)
	}
	signer, err := ssh.NewSignerFromKey(privateKey)
	if err != nil {
		return nil, "", fmt.Errorf("create host key signer: %w", err)
	}
	block, err := ssh.MarshalPrivateKey(privateKey, "rickroll host key")
	if err != nil {
		return nil, "", fmt.Errorf("marshal host key: %w", err)
	}
	pemData := pem.EncodeToMemory(block)
	if pemData == nil {
		return nil, "", errors.New("encode host key")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		logger.Warn("cannot create host key directory; using ephemeral key", "path", path, "error", err)
		return signer, ssh.FingerprintSHA256(signer.PublicKey()), nil
	}
	if err := os.WriteFile(path, pemData, 0o600); err != nil {
		logger.Warn("cannot persist host key; using ephemeral key", "path", path, "error", err)
		return signer, ssh.FingerprintSHA256(signer.PublicKey()), nil
	}
	logger.Info("generated new ssh host key", "path", path)
	return signer, ssh.FingerprintSHA256(signer.PublicKey()), nil
}

func clientIP(addr net.Addr) string {
	if addr == nil {
		return ""
	}
	host, _, err := net.SplitHostPort(addr.String())
	if err != nil {
		return addr.String()
	}
	return host
}
