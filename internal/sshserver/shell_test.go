package sshserver

import "testing"

func TestDisconnectMessage(t *testing.T) {
	cases := []struct {
		command string
		message string
		ok      bool
	}{
		{"exit", "logout", true},
		{"EXIT 0", "logout", true},
		{"logout", "logout", true},
		{"quit", "logout", true},
		{"poweroff", "System is powering off.", true},
		{"halt", "System is powering off.", true},
		{"reboot -f", "System is rebooting.", true},
		{"shutdown -h now", "System is shutting down.", true},
		{"uname -a", "", false},
		{"exit.now", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		msg, ok := disconnectMessage(tc.command)
		if msg != tc.message || ok != tc.ok {
			t.Errorf("disconnectMessage(%q) = (%q,%v), want (%q,%v)", tc.command, msg, ok, tc.message, tc.ok)
		}
	}
}
