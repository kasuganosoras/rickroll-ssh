package sshserver_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/akkariin/rickroll/internal/config"
	"github.com/akkariin/rickroll/internal/sshserver"
	"github.com/akkariin/rickroll/internal/stats"
	"golang.org/x/crypto/ssh"
)

type capture struct {
	mu sync.Mutex
	b  strings.Builder
}

func (c *capture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.b.Write(p)
}

func (c *capture) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.b.String()
}

func startServer(t *testing.T) string {
	return startServerWith(t, nil)
}

func startServerWith(t *testing.T, modify func(*config.Config)) string {
	t.Helper()
	cfg := config.Default()
	cfg.Server.Listen = "127.0.0.1:0"
	cfg.Server.HostKey = filepath.Join(t.TempDir(), "host_key")
	cfg.Server.HandshakeTimeoutSeconds = 5
	cfg.Server.MaxConnections = 4
	cfg.Playback.Speed = 4
	cfg.Stats.File = filepath.Join(t.TempDir(), "visitors.jsonl")
	if modify != nil {
		modify(&cfg)
	}

	srv, err := sshserver.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx) }()
	t.Cleanup(func() {
		cancel()
		_ = srv.Close()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Serve: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("server did not shut down")
		}
	})

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if addr := srv.Addr(); addr != "" {
			return addr
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("server did not start listening")
	return ""
}

func clientConfig(password string) *ssh.ClientConfig {
	return clientConfigFor("root", password)
}

func clientConfigFor(user, password string) *ssh.ClientConfig {
	return &ssh.ClientConfig{
		User:            user,
		Auth:            []ssh.AuthMethod{ssh.Password(password)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         5 * time.Second,
	}
}

func waitFor(t *testing.T, c *capture, want string) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(c.String(), want) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	s := c.String()
	if len(s) > 500 {
		s = s[len(s)-500:]
	}
	t.Fatalf("timed out waiting for %q; tail:\n%q", want, s)
}

func waitForAfter(t *testing.T, c *capture, marker, want string) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		s := c.String()
		if i := strings.Index(s, marker); i >= 0 && strings.Contains(s[i+len(marker):], want) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %q after %q", want, marker)
}

func TestSSHLoginAndCommand(t *testing.T) {
	addr := startServer(t)

	if _, err := ssh.Dial("tcp", addr, clientConfig("wrong-password")); err == nil {
		t.Fatal("wrong password was accepted")
	}

	client, err := ssh.Dial("tcp", addr, clientConfig("Aa123456"))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	stdin, err := session.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var got capture
	go func() { _, _ = io.Copy(&got, stdout) }()

	if err := session.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}); err != nil {
		t.Fatal(err)
	}
	if err := session.Shell(); err != nil {
		t.Fatal(err)
	}

	waitFor(t, &got, "Welcome to Ubuntu 24.04.2 LTS")
	waitFor(t, &got, "\x1b[1;32mroot@prod-db-01\x1b[0m")
	waitFor(t, &got, "\x1b[1;31m#\x1b[0m ")

	if _, err := io.WriteString(stdin, "uname -a\n"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, &got, "uname -a")
	waitFor(t, &got, "\x1b[?1049h")
	waitFor(t, &got, "\x1b[38;5;")
	waitFor(t, &got, "Never Gonna Give You Up")

	// Growing the window must switch to the 160x90 tier. At 160x50 the
	// 160x45-cell frame is centered in the 48 rows above the lyric band,
	// so its first row is absolute row 2.
	if err := session.WindowChange(50, 160); err != nil {
		t.Fatalf("window change: %v", err)
	}
	waitFor(t, &got, "\x1b[2;1H")

	// q aborts early and must return to the fake zsh prompt.
	if _, err := io.WriteString(stdin, "q"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, &got, "\x1b[?1049l")
	waitForAfter(t, &got, "\x1b[?1049l", "\x1b[1;31m#\x1b[0m ")

	if !strings.Contains(got.String(), "▀") {
		t.Fatal("no terminal art was rendered")
	}

	// Ctrl-D exits the fake shell and should produce a clean status.
	if _, err := io.WriteString(stdin, "\x04"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, &got, "logout")
	wait := make(chan error, 1)
	go func() { wait <- session.Wait() }()
	select {
	case err := <-wait:
		if err != nil {
			t.Fatalf("session exit: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("session did not exit after Ctrl-D")
	}
}

func TestAuthDoesNotExistWithoutPassword(t *testing.T) {
	addr := startServer(t)
	cfg := &ssh.ClientConfig{
		User:            "root",
		Auth:            []ssh.AuthMethod{ssh.Password("")},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         5 * time.Second,
	}
	if _, err := ssh.Dial("tcp", addr, cfg); err == nil {
		t.Fatal("empty password was accepted")
	}
}

func TestConfiguredCredentials(t *testing.T) {
	addr := startServerWith(t, func(c *config.Config) {
		c.Auth.Username = "admin"
		c.Auth.Password = "s3cret"
	})

	if _, err := ssh.Dial("tcp", addr, clientConfigFor("root", "Aa123456")); err == nil {
		t.Fatal("default credentials still work after config change")
	}
	client, err := ssh.Dial("tcp", addr, clientConfigFor("admin", "s3cret"))
	if err != nil {
		t.Fatalf("configured credentials rejected: %v", err)
	}
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	stdout, err := session.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var got capture
	go func() { _, _ = io.Copy(&got, stdout) }()
	if err := session.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	if err := session.Shell(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, &got, "admin@prod-db-01")
}

func TestMultipleAccountsLogin(t *testing.T) {
	accounts := []config.Account{
		{Username: "alice", Password: "alice-pass"},
		{Username: "deploy", Password: "s3cret"},
	}
	addr := startServerWith(t, func(c *config.Config) {
		c.Auth.Accounts = accounts
		c.Auth.AcceptAnyKey = false
	})

	if _, err := ssh.Dial("tcp", addr, clientConfigFor("alice", "nope")); err == nil {
		t.Fatal("wrong password was accepted")
	}
	if _, err := ssh.Dial("tcp", addr, clientConfigFor("alice", "s3cret")); err == nil {
		t.Fatal("password belonging to another account was accepted")
	}

	for _, acct := range accounts {
		client, err := ssh.Dial("tcp", addr, clientConfigFor(acct.Username, acct.Password))
		if err != nil {
			t.Fatalf("login as %s: %v", acct.Username, err)
		}
		session, err := client.NewSession()
		if err != nil {
			t.Fatalf("%s session: %v", acct.Username, err)
		}
		stdout, err := session.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		var got capture
		go func() { _, _ = io.Copy(&got, stdout) }()
		if err := session.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{}); err != nil {
			t.Fatal(err)
		}
		if err := session.Shell(); err != nil {
			t.Fatal(err)
		}
		waitFor(t, &got, acct.Username+"@prod-db-01")
		_ = session.Close()
		_ = client.Close()
	}
}

func TestAcceptAnyAccountLogin(t *testing.T) {
	addr := startServerWith(t, func(c *config.Config) {
		c.Auth.Accounts = []config.Account{{Username: "root", Password: "unused"}}
		c.Auth.AcceptAnyAccount = true
		c.Auth.AcceptAnyKey = false
	})

	client, err := ssh.Dial("tcp", addr, clientConfigFor("someone-random", "also-random"))
	if err != nil {
		t.Fatalf("any-account login failed: %v", err)
	}
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	stdout, err := session.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var got capture
	go func() { _, _ = io.Copy(&got, stdout) }()
	if err := session.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	if err := session.Shell(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, &got, "someone-random@prod-db-01")
}

func TestPublicKeyAcceptedForEveryAccount(t *testing.T) {
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	addr := startServerWith(t, func(c *config.Config) {
		c.Auth.Accounts = []config.Account{
			{Username: "alice", Password: "alice-pass"},
			{Username: "deploy", Password: "s3cret"},
		}
	})

	client, err := ssh.Dial("tcp", addr, publicKeyConfig("deploy", signer))
	if err != nil {
		t.Fatalf("public key login as deploy: %v", err)
	}
	_ = client.Close()
	if _, err := ssh.Dial("tcp", addr, publicKeyConfig("nobody", signer)); err == nil {
		t.Fatal("public key login with unlisted username was accepted")
	}
}

func TestSSHExecCommand(t *testing.T) {
	addr := startServer(t)
	client, err := ssh.Dial("tcp", addr, clientConfig("Aa123456"))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	stdout, err := session.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var got capture
	go func() { _, _ = io.Copy(&got, stdout) }()

	// Many non-OpenSSH clients use an exec request for the initial command.
	// This used to panic inside ssh.Unmarshal and take down the server.
	if err := session.Start("whoami"); err != nil {
		t.Fatalf("start exec: %v", err)
	}
	waitFor(t, &got, "\x1b[?1049h")
	waitFor(t, &got, "▀")
}

func publicKeyConfig(user string, signer ssh.Signer) *ssh.ClientConfig {
	return &ssh.ClientConfig{
		User:            user,
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         5 * time.Second,
	}
}

func TestAnyPublicKeyAcceptedAndExit(t *testing.T) {
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	addr := startServer(t)

	client, err := ssh.Dial("tcp", addr, publicKeyConfig("root", signer))
	if err != nil {
		t.Fatalf("any-key login failed: %v", err)
	}
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	stdin, err := session.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var got capture
	go func() { _, _ = io.Copy(&got, stdout) }()
	if err := session.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	if err := session.Shell(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, &got, "root@prod-db-01")

	// A normal command still starts playback, even after key auth.
	if _, err := io.WriteString(stdin, "uptime\n"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, &got, "\x1b[?1049h")
	if _, err := io.WriteString(stdin, "q"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, &got, "\x1b[?1049l")

	// exit closes the session without another playback.
	before := got.String()
	if _, err := io.WriteString(stdin, "exit 0\n"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, &got, "logout")
	wait := make(chan error, 1)
	go func() { wait <- session.Wait() }()
	select {
	case err := <-wait:
		if err != nil {
			t.Fatalf("session exit: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("session did not exit on exit command")
	}
	after := got.String()[len(before):]
	if strings.Contains(after, "\x1b[?1049h") {
		t.Fatal("exit command unexpectedly started playback")
	}

	// The transport must close too, not just the session channel. Otherwise
	// clients that keep the connection alive look like they never disconnected.
	clientGone := make(chan error, 1)
	go func() { clientGone <- client.Wait() }()
	select {
	case <-clientGone:
	case <-time.After(3 * time.Second):
		t.Fatal("SSH transport stayed open after exit")
	}

	// Public key auth must still be limited to the configured username.
	if _, err := ssh.Dial("tcp", addr, publicKeyConfig("admin", signer)); err == nil {
		t.Fatal("public key login with wrong username was accepted")
	}
}

func TestExternalLyricsPlayed(t *testing.T) {
	lyricsPath := filepath.Join(t.TempDir(), "lyrics.lrc")
	body := "[00:00.00]External subtitle one\n[00:05.00]External subtitle two\n"
	if err := os.WriteFile(lyricsPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	addr := startServerWith(t, func(c *config.Config) {
		c.Playback.LyricsFile = lyricsPath
	})

	client, err := ssh.Dial("tcp", addr, clientConfig("Aa123456"))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()
	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	stdin, err := session.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var got capture
	go func() { _, _ = io.Copy(&got, stdout) }()
	if err := session.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	if err := session.Shell(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, &got, "root@prod-db-01")

	if _, err := io.WriteString(stdin, "uptime\n"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, &got, "\x1b[?1049h")
	waitFor(t, &got, "External subtitle one")
	waitFor(t, &got, "External subtitle two")
	if _, err := io.WriteString(stdin, "q"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, &got, "\x1b[?1049l")
}

func TestClosingHelperSessionDoesNotKillTransport(t *testing.T) {
	addr := startServer(t)
	client, err := ssh.Dial("tcp", addr, clientConfig("Aa123456"))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	// Some clients open a short-lived helper session before the real shell.
	// Closing it must not tear down the SSH transport.
	probe, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if err := probe.Close(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)

	session, err := client.NewSession()
	if err != nil {
		t.Fatalf("transport died after helper session closed: %v", err)
	}
	defer session.Close()
	stdout, err := session.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var got capture
	go func() { _, _ = io.Copy(&got, stdout) }()
	if err := session.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	if err := session.Shell(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, &got, "root@prod-db-01")
}

func TestVisitorStatsRecordedOnlyAfterPlayback(t *testing.T) {
	statsPath := filepath.Join(t.TempDir(), "visitors.jsonl")
	addr := startServerWith(t, func(c *config.Config) { c.Stats.File = statsPath })

	// Failed authentication must not create a visitor record.
	if _, err := ssh.Dial("tcp", addr, clientConfig("wrong-password")); err == nil {
		t.Fatal("wrong password was accepted")
	}

	client, err := ssh.Dial("tcp", addr, clientConfig("Aa123456"))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	stdin, err := session.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var got capture
	go func() { _, _ = io.Copy(&got, stdout) }()
	if err := session.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	if err := session.Shell(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, &got, "root@prod-db-01")
	time.Sleep(60 * time.Millisecond)

	if _, err := io.WriteString(stdin, "uptime\n"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, &got, "\x1b[?1049h")
	if _, err := io.WriteString(stdin, "q"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, &got, "\x1b[?1049l")
	if _, err := io.WriteString(stdin, "exit\n"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, &got, "logout")

	wait := make(chan error, 1)
	go func() { wait <- session.Wait() }()
	select {
	case <-wait:
	case <-time.After(5 * time.Second):
		t.Fatal("session did not exit")
	}

	deadline := time.Now().Add(3 * time.Second)
	var visits []stats.Visit
	for time.Now().Before(deadline) {
		visits, err = stats.Read(statsPath)
		if err != nil {
			t.Fatal(err)
		}
		if len(visits) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(visits) != 1 {
		t.Fatalf("visits = %d, want 1 (failed auth and no-playback exits must not count)", len(visits))
	}
	v := visits[0]
	if v.IP == "" || v.User != "root" || v.Playbacks != 1 || v.DurationMS <= 0 {
		t.Fatalf("unexpected visit: %+v", v)
	}
}
