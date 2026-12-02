// Package config loads and validates the rickroll SSH server configuration.
package config

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// DefaultPath is used when no --config flag is supplied.
const DefaultPath = "config.yaml"

// Config is the top-level configuration file.
type Config struct {
	Server   ServerConfig   `yaml:"server"`
	Auth     AuthConfig     `yaml:"auth"`
	Shell    ShellConfig    `yaml:"shell"`
	Playback PlaybackConfig `yaml:"playback"`
	Stats    StatsConfig    `yaml:"stats"`
}

// ServerConfig controls the listener and SSH identification.
type ServerConfig struct {
	Listen                  string `yaml:"listen"`
	HostKey                 string `yaml:"host_key"`
	SSHBanner               string `yaml:"ssh_banner"`
	HandshakeTimeoutSeconds int    `yaml:"handshake_timeout_seconds"`
	MaxConnections          int    `yaml:"max_connections"`
}

// AuthConfig controls the only accepted credentials.
type AuthConfig struct {
	Username     string `yaml:"username"`
	Password     string `yaml:"password"`
	AcceptAnyKey bool   `yaml:"accept_any_key"`
	MaxAttempts  int    `yaml:"max_attempts"`
}

// ShellConfig controls the fake host shown after login.
type ShellConfig struct {
	Hostname      string `yaml:"hostname"`
	OS            string `yaml:"os"`
	Kernel        string `yaml:"kernel"`
	LastLoginFrom string `yaml:"last_login_from"`
}

// PlaybackConfig controls video playback.
type PlaybackConfig struct {
	// Speed is a multiplier. 1.0 preserves the source video's timing exactly.
	Speed float64 `yaml:"speed"`
}

// StatsConfig controls the visitor history. An empty file disables recording.
type StatsConfig struct {
	File string `yaml:"file"`
}

// Default returns the built-in configuration. It is also the value used when
// config.yaml is absent.
func Default() Config {
	return Config{
		Server: ServerConfig{
			Listen:                  "0.0.0.0:2222",
			HostKey:                 "data/host_key",
			SSHBanner:               "SSH-2.0-OpenSSH_9.6p1 Ubuntu-3ubuntu13.5",
			HandshakeTimeoutSeconds: 30,
			MaxConnections:          64,
		},
		Auth: AuthConfig{
			Username:     "root",
			Password:     "Aa123456",
			AcceptAnyKey: true,
			MaxAttempts:  6,
		},
		Shell: ShellConfig{
			Hostname:      "prod-db-01",
			OS:            "Ubuntu 24.04.2 LTS",
			Kernel:        "6.8.0-60-generic",
			LastLoginFrom: "10.10.14.37",
		},
		Playback: PlaybackConfig{Speed: 1.0},
		Stats:    StatsConfig{File: "data/visitors.jsonl"},
	}
}

// Load reads path on top of the defaults. A missing default config file is not
// an error; a missing explicitly supplied file is.
func Load(path string) (Config, error) {
	cfg := Default()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && path == DefaultPath {
			return cfg, nil
		}
		return Config{}, fmt.Errorf("read config %q: %w", path, err)
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse config %q: %w", path, err)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, fmt.Errorf("invalid config %q: %w", path, err)
	}
	return cfg, nil
}

// Validate checks values that would otherwise fail deep inside the SSH stack.
func (c *Config) Validate() error {
	if strings.TrimSpace(c.Server.Listen) == "" {
		return errors.New("server.listen must not be empty")
	}
	if _, _, err := net.SplitHostPort(c.Server.Listen); err != nil {
		return fmt.Errorf("server.listen %q: %w", c.Server.Listen, err)
	}
	if strings.TrimSpace(c.Server.HostKey) == "" {
		return errors.New("server.host_key must not be empty")
	}
	if c.Server.SSHBanner == "" {
		c.Server.SSHBanner = Default().Server.SSHBanner
	} else if !strings.HasPrefix(c.Server.SSHBanner, "SSH-2.0-") && !strings.HasPrefix(c.Server.SSHBanner, "SSH-1.99-") {
		c.Server.SSHBanner = "SSH-2.0-" + c.Server.SSHBanner
	}
	if strings.ContainsAny(c.Server.SSHBanner, "\r\n") || len(c.Server.SSHBanner) > 255 {
		return errors.New("server.ssh_banner must be a single line of at most 255 bytes")
	}
	if c.Server.HandshakeTimeoutSeconds <= 0 || c.Server.HandshakeTimeoutSeconds > 300 {
		return errors.New("server.handshake_timeout_seconds must be between 1 and 300")
	}
	if c.Server.MaxConnections <= 0 || c.Server.MaxConnections > 10000 {
		return errors.New("server.max_connections must be between 1 and 10000")
	}
	if strings.TrimSpace(c.Auth.Username) == "" {
		return errors.New("auth.username must not be empty")
	}
	if c.Auth.Password == "" {
		return errors.New("auth.password must not be empty")
	}
	if c.Auth.MaxAttempts <= 0 || c.Auth.MaxAttempts > 20 {
		return errors.New("auth.max_attempts must be between 1 and 20")
	}
	if strings.TrimSpace(c.Shell.Hostname) == "" {
		return errors.New("shell.hostname must not be empty")
	}
	if strings.ContainsAny(c.Shell.Hostname, " \t\r\n") {
		return errors.New("shell.hostname must not contain whitespace")
	}
	if c.Shell.OS == "" {
		c.Shell.OS = Default().Shell.OS
	}
	if c.Shell.Kernel == "" {
		c.Shell.Kernel = Default().Shell.Kernel
	}
	if c.Shell.LastLoginFrom == "" {
		c.Shell.LastLoginFrom = Default().Shell.LastLoginFrom
	}
	if c.Playback.Speed < 0.1 || c.Playback.Speed > 4.0 {
		return errors.New("playback.speed must be between 0.1 and 4.0")
	}
	return nil
}
