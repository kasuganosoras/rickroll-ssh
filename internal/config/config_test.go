package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/akkariin/rickroll/internal/config"
)

func TestDefaultsAreValid(t *testing.T) {
	cfg := config.Default()
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.Auth.Username != "root" || cfg.Auth.Password != "Aa123456" || !cfg.Auth.AcceptAnyKey {
		t.Fatalf("unexpected defaults: %+v", cfg.Auth)
	}
}

func TestLoadPartialConfigKeepsDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	body := `
auth:
  username: admin
  password: hunter2
server:
  listen: "127.0.0.1:2222"
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Auth.Username != "admin" || cfg.Auth.Password != "hunter2" {
		t.Fatalf("override not applied: %+v", cfg.Auth)
	}
	if cfg.Server.HostKey != config.Default().Server.HostKey {
		t.Fatalf("default host key lost: %q", cfg.Server.HostKey)
	}
	if cfg.Shell.Hostname == "" {
		t.Fatal("default hostname lost")
	}
}

func TestValidation(t *testing.T) {
	cases := []struct {
		name string
		mod  func(*config.Config)
	}{
		{"empty listen", func(c *config.Config) { c.Server.Listen = "" }},
		{"bad listen", func(c *config.Config) { c.Server.Listen = "nonsense" }},
		{"empty username", func(c *config.Config) { c.Auth.Username = " " }},
		{"empty password", func(c *config.Config) { c.Auth.Password = "" }},
		{"bad attempts", func(c *config.Config) { c.Auth.MaxAttempts = 0 }},
		{"bad speed", func(c *config.Config) { c.Playback.Speed = 9 }},
		{"bad hostname", func(c *config.Config) { c.Shell.Hostname = "two words" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Default()
			tc.mod(&cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestBannerNormalised(t *testing.T) {
	cfg := config.Default()
	cfg.Server.SSHBanner = "OpenSSH_9.6"
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.Server.SSHBanner != "SSH-2.0-OpenSSH_9.6" {
		t.Fatalf("banner = %q", cfg.Server.SSHBanner)
	}
}
