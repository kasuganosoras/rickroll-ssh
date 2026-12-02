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

func TestPlaybackLyricsFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	body := `
playback:
  lyrics_file: "custom.lrc"
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Playback.LyricsFile != "custom.lrc" {
		t.Fatalf("lyrics_file = %q", cfg.Playback.LyricsFile)
	}
	if cfg.Playback.Speed != 1.0 {
		t.Fatalf("default speed lost: %v", cfg.Playback.Speed)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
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

func TestMultipleAccounts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	body := `
auth:
  accounts:
    - username: alice
      password: alice-pass
    - username: deploy
      password: s3cret
  accept_any_key: true
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if !cfg.Auth.LoginAllowed("alice", []byte("alice-pass")) {
		t.Fatal("alice was rejected")
	}
	if !cfg.Auth.LoginAllowed("deploy", []byte("s3cret")) {
		t.Fatal("deploy was rejected")
	}
	if cfg.Auth.LoginAllowed("alice", []byte("s3cret")) {
		t.Fatal("password from another account was accepted")
	}
	if cfg.Auth.LoginAllowed("root", []byte(config.DefaultPassword)) {
		t.Fatal("legacy default account leaked into an explicit accounts list")
	}
	if !cfg.Auth.UserAllowed("deploy") {
		t.Fatal("deploy should be allowed with a public key")
	}
	if cfg.Auth.UserAllowed("root") {
		t.Fatal("root should not be allowed once accounts are explicit")
	}
}

func TestLegacySingleAccountStillWorks(t *testing.T) {
	cfg := config.Default()
	cfg.Auth.Username = "admin"
	cfg.Auth.Password = "hunter2"
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if !cfg.Auth.LoginAllowed("admin", []byte("hunter2")) {
		t.Fatal("legacy account rejected")
	}
	if cfg.Auth.LoginAllowed("root", []byte(config.DefaultPassword)) {
		t.Fatal("default account still works after changing legacy credentials")
	}
	if !cfg.Auth.UserAllowed("admin") || cfg.Auth.UserAllowed("root") {
		t.Fatal("public key user filter does not follow legacy credentials")
	}
}

func TestAcceptAnyAccount(t *testing.T) {
	cfg := config.Default()
	cfg.Auth.Accounts = []config.Account{{Username: "root", Password: "unused"}}
	cfg.Auth.AcceptAnyAccount = true
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if !cfg.Auth.LoginAllowed("nobody", []byte("totally-wrong")) {
		t.Fatal("accept_any_account did not accept an arbitrary login")
	}
	if !cfg.Auth.LoginAllowed("", nil) {
		t.Fatal("accept_any_account should not depend on credentials")
	}
	if !cfg.Auth.UserAllowed("nobody") {
		t.Fatal("accept_any_account should allow any username with a public key")
	}
}

func TestAccountsValidation(t *testing.T) {
	cases := []struct {
		name     string
		accounts []config.Account
	}{
		{"empty username", []config.Account{{Username: " ", Password: "x"}}},
		{"whitespace username", []config.Account{{Username: "two words", Password: "x"}}},
		{"empty password", []config.Account{{Username: "deploy", Password: ""}}},
		{"duplicate", []config.Account{
			{Username: "deploy", Password: "a"},
			{Username: "deploy", Password: "b"},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Default()
			cfg.Auth.Accounts = tc.accounts
			if err := cfg.Validate(); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}
