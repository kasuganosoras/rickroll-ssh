// Package config loads and validates the rickroll SSH server configuration.
package config

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// DefaultPath is used when no --config flag is supplied.
const DefaultPath = "config.yaml"

// Built-in credentials used when the config file does not specify any account.
const (
	DefaultUsername = "root"
	DefaultPassword = "Aa123456"
)

// Config is the top-level configuration file.
type Config struct {
	Server   ServerConfig   `yaml:"server"`
	Auth     AuthConfig     `yaml:"auth"`
	Shell    ShellConfig    `yaml:"shell"`
	Playback PlaybackConfig `yaml:"playback"`
	Stats    StatsConfig    `yaml:"stats"`
	Logging  LoggingConfig  `yaml:"logging"`
}

// ServerConfig controls the listener and SSH identification.
type ServerConfig struct {
	Listen                  string `yaml:"listen"`
	HostKey                 string `yaml:"host_key"`
	SSHBanner               string `yaml:"ssh_banner"`
	HandshakeTimeoutSeconds int    `yaml:"handshake_timeout_seconds"`
	MaxConnections          int    `yaml:"max_connections"`
	// MaxConnectionsPerIP caps concurrent connections from one client IP.
	// Zero disables the per-IP cap.
	MaxConnectionsPerIP int `yaml:"max_connections_per_ip"`
	// MaxSessionsPerConnection caps SSH session channels on one connection.
	// Zero disables the cap.
	MaxSessionsPerConnection int `yaml:"max_sessions_per_connection"`
	// IdleTimeoutSeconds closes authenticated connections that send no input
	// and have no active playback. Zero disables the timeout.
	IdleTimeoutSeconds int `yaml:"idle_timeout_seconds"`
}

// Account is one accepted username/password pair.
type Account struct {
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

// AuthConfig controls which credentials may log in.
//
// Accounts is the preferred form and may hold any number of users. Username
// and Password are the legacy single-account form, kept so old config files
// keep working; they are only used when Accounts is empty. If both are set,
// Accounts wins.
type AuthConfig struct {
	Username string    `yaml:"username"`
	Password string    `yaml:"password"`
	Accounts []Account `yaml:"accounts"`
	// AcceptAnyAccount admits any username with any password, which turns the
	// server into a login magnet: nobody is ever turned away.
	AcceptAnyAccount bool `yaml:"accept_any_account"`
	AcceptAnyKey     bool `yaml:"accept_any_key"`
	MaxAttempts      int  `yaml:"max_attempts"`
}

// Credentials returns the accounts that may log in. The legacy single
// username/password pair is used only when no accounts list is configured.
func (a *AuthConfig) Credentials() []Account {
	if len(a.Accounts) > 0 {
		return a.Accounts
	}
	if a.Username != "" || a.Password != "" {
		return []Account{{Username: a.Username, Password: a.Password}}
	}
	return []Account{{Username: DefaultUsername, Password: DefaultPassword}}
}

// LoginAllowed reports whether password authenticates username. Comparisons
// are constant-time and the whole account list is always scanned so rejected
// attempts do not leak which username matched.
func (a *AuthConfig) LoginAllowed(username string, password []byte) bool {
	if a.AcceptAnyAccount {
		return true
	}
	allowed := false
	for _, acc := range a.Credentials() {
		userOK := subtle.ConstantTimeCompare([]byte(username), []byte(acc.Username)) == 1
		passOK := subtle.ConstantTimeCompare(password, []byte(acc.Password)) == 1
		if userOK && passOK {
			allowed = true
		}
	}
	return allowed
}

// UserAllowed reports whether username may authenticate with an SSH public
// key. With accept_any_account enabled every username is allowed.
func (a *AuthConfig) UserAllowed(username string) bool {
	if a.AcceptAnyAccount {
		return true
	}
	for _, acc := range a.Credentials() {
		if subtle.ConstantTimeCompare([]byte(username), []byte(acc.Username)) == 1 {
			return true
		}
	}
	return false
}

// Usernames returns every configured login name, for logging at startup.
func (a *AuthConfig) Usernames() []string {
	accounts := a.Credentials()
	names := make([]string, 0, len(accounts))
	for _, acc := range accounts {
		names = append(names, acc.Username)
	}
	return names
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
	// LyricsFile is an external LRC file. Empty uses the embedded lyrics; a
	// configured file is loaded at startup.
	LyricsFile string `yaml:"lyrics_file"`
}

// StatsConfig controls the visitor history. An empty file disables recording.
type StatsConfig struct {
	File string `yaml:"file"`
}

// LoggingConfig controls where logs are written and how they rotate.
type LoggingConfig struct {
	// File is the log path. Empty disables file logging.
	File string `yaml:"file"`
	// Rotate is a Go duration such as "24h" or "1h30m". Empty or "0" keeps a
	// single file and never rotates it.
	Rotate string `yaml:"rotate"`
	// Keep is how many rotated files to retain. Zero keeps all of them.
	Keep int `yaml:"keep"`
	// Stderr mirrors logs to standard error as well (systemd/journald).
	Stderr bool `yaml:"stderr"`
}

// Rotation parses Rotate. A blank value means rotation is disabled.
func (l LoggingConfig) Rotation() (time.Duration, error) {
	s := strings.TrimSpace(l.Rotate)
	if s == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("parse %q: %w", l.Rotate, err)
	}
	if d < 0 {
		return 0, fmt.Errorf("%q must not be negative", l.Rotate)
	}
	return d, nil
}

// Default returns the built-in configuration. It is also the value used when
// config.yaml is absent.
func Default() Config {
	return Config{
		Server: ServerConfig{
			Listen:                   "0.0.0.0:2222",
			HostKey:                  "data/host_key",
			SSHBanner:                "SSH-2.0-OpenSSH_9.6p1 Ubuntu-3ubuntu13.5",
			HandshakeTimeoutSeconds:  30,
			MaxConnections:           64,
			MaxConnectionsPerIP:      8,
			MaxSessionsPerConnection: 4,
			IdleTimeoutSeconds:       600,
		},
		Auth: AuthConfig{
			Username:     DefaultUsername,
			Password:     DefaultPassword,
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
		Logging: LoggingConfig{
			File:   "data/rickroll.log",
			Rotate: "24h",
			Keep:   7,
			Stderr: true,
		},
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
	if c.Server.MaxConnectionsPerIP < 0 || c.Server.MaxConnectionsPerIP > 10000 {
		return errors.New("server.max_connections_per_ip must be between 0 and 10000")
	}
	if c.Server.MaxSessionsPerConnection < 0 || c.Server.MaxSessionsPerConnection > 1024 {
		return errors.New("server.max_sessions_per_connection must be between 0 and 1024")
	}
	if c.Server.IdleTimeoutSeconds < 0 || c.Server.IdleTimeoutSeconds > 86400 {
		return errors.New("server.idle_timeout_seconds must be between 0 and 86400")
	}
	if len(c.Auth.Accounts) > 0 {
		seen := make(map[string]struct{}, len(c.Auth.Accounts))
		for i, acc := range c.Auth.Accounts {
			name := strings.TrimSpace(acc.Username)
			if name == "" {
				return fmt.Errorf("auth.accounts[%d].username must not be empty", i)
			}
			if strings.ContainsAny(acc.Username, " \t\r\n") {
				return fmt.Errorf("auth.accounts[%d].username must not contain whitespace", i)
			}
			if acc.Password == "" {
				return fmt.Errorf("auth.accounts[%d].password must not be empty", i)
			}
			if _, dup := seen[acc.Username]; dup {
				return fmt.Errorf("auth.accounts contains duplicate username %q", acc.Username)
			}
			seen[acc.Username] = struct{}{}
		}
	} else if !c.Auth.AcceptAnyAccount {
		if strings.TrimSpace(c.Auth.Username) == "" {
			return errors.New("auth.username must not be empty (configure auth.accounts or auth.accept_any_account)")
		}
		if strings.ContainsAny(c.Auth.Username, " \t\r\n") {
			return errors.New("auth.username must not contain whitespace")
		}
		if c.Auth.Password == "" {
			return errors.New("auth.password must not be empty (configure auth.accounts or auth.accept_any_account)")
		}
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
	if strings.TrimSpace(c.Logging.File) == "" && !c.Logging.Stderr {
		return errors.New("logging.file and logging.stderr cannot both be empty")
	}
	if c.Logging.Keep < 0 || c.Logging.Keep > 1000 {
		return errors.New("logging.keep must be between 0 and 1000")
	}
	if rotate, err := c.Logging.Rotation(); err != nil {
		return fmt.Errorf("logging.rotate: %w", err)
	} else if rotate > 0 && rotate < time.Minute {
		return errors.New("logging.rotate must be at least 1m, or 0 to disable rotation")
	}
	return nil
}
