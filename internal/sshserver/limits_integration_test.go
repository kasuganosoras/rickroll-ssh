package sshserver_test

import (
	"testing"
	"time"

	"github.com/akkariin/rickroll/internal/config"
	"golang.org/x/crypto/ssh"
)

func TestPerIPConnectionLimit(t *testing.T) {
	addr := startServerWith(t, func(c *config.Config) {
		c.Server.MaxConnections = 8
		c.Server.MaxConnectionsPerIP = 1
	})

	first, err := ssh.Dial("tcp", addr, clientConfig("Aa123456"))
	if err != nil {
		t.Fatalf("first connection: %v", err)
	}
	defer first.Close()

	second, err := ssh.Dial("tcp", addr, clientConfig("Aa123456"))
	if err == nil {
		_ = second.Close()
		t.Fatal("second connection from the same IP was accepted")
	}
}

func TestIdleTimeoutClosesConnection(t *testing.T) {
	addr := startServerWith(t, func(c *config.Config) {
		c.Server.IdleTimeoutSeconds = 1
	})

	client, err := ssh.Dial("tcp", addr, clientConfig("Aa123456"))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()

	done := make(chan struct{})
	go func() {
		_ = client.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(6 * time.Second):
		t.Fatal("idle connection was not closed")
	}
}

func TestSessionLimitPerConnection(t *testing.T) {
	addr := startServerWith(t, func(c *config.Config) {
		c.Server.MaxSessionsPerConnection = 1
	})

	client, err := ssh.Dial("tcp", addr, clientConfig("Aa123456"))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()

	first, err := client.NewSession()
	if err != nil {
		t.Fatalf("first session: %v", err)
	}
	defer first.Close()
	if err := first.Shell(); err != nil {
		t.Fatalf("first shell: %v", err)
	}

	second, err := client.NewSession()
	if err == nil {
		_ = second.Close()
		t.Fatal("second session was accepted despite the limit")
	}
}
