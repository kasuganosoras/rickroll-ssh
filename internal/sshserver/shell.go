package sshserver

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"golang.org/x/crypto/ssh"
)

const maxLineRunes = 512

type ptyRequestMsg struct {
	Term    string
	Columns uint32
	Rows    uint32
	Width   uint32
	Height  uint32
	Modes   string
}

type windowChangeMsg struct {
	Columns uint32
	Rows    uint32
	Width   uint32
	Height  uint32
}

type execRequestMsg struct {
	Command string
}

type key struct {
	r   rune
	err error
}

type session struct {
	srv     *Server
	ch      ssh.Channel
	remote  string
	user    string
	visitor *visitor
	conn    *connState

	hasPTY atomic.Bool
	cols   atomic.Int32
	rows   atomic.Int32
	term   atomic.Value // string

	closeOnce      sync.Once
	closeTransport atomic.Bool
}

func (s *Server) handleSession(ctx context.Context, conn *ssh.ServerConn, st *connState, ch ssh.Channel, requests <-chan *ssh.Request, vis *visitor) {
	defer ch.Close()
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("ssh session panic recovered", "remote", conn.RemoteAddr().String(), "panic", r)
		}
	}()
	sess := &session{srv: s, ch: ch, remote: conn.RemoteAddr().String(), user: conn.User(), visitor: vis, conn: st}
	sess.term.Store("")
	sess.cols.Store(80)
	sess.rows.Store(24)

	var wg sync.WaitGroup
	started := false
	for req := range requests {
		sess.touch()
		switch req.Type {
		case "pty-req":
			var pty ptyRequestMsg
			if err := ssh.Unmarshal(req.Payload, &pty); err != nil {
				_ = req.Reply(false, nil)
				continue
			}
			sess.hasPTY.Store(true)
			sess.term.Store(pty.Term)
			sess.setSize(int(pty.Columns), int(pty.Rows))
			_ = req.Reply(true, nil)

		case "window-change":
			var win windowChangeMsg
			if err := ssh.Unmarshal(req.Payload, &win); err == nil {
				sess.setSize(int(win.Columns), int(win.Rows))
			}
			if req.WantReply {
				_ = req.Reply(true, nil)
			}

		case "env":
			// Accept env requests so OpenSSH clients do not complain. The
			// values are deliberately ignored.
			_ = req.Reply(req.WantReply, nil)

		case "shell":
			if started {
				_ = req.Reply(false, nil)
				continue
			}
			started = true
			_ = req.Reply(true, nil)
			wg.Add(1)
			go func() {
				defer wg.Done()
				sess.runShell(ctx)
			}()

		case "exec":
			if started {
				_ = req.Reply(false, nil)
				continue
			}
			var msg execRequestMsg
			if err := ssh.Unmarshal(req.Payload, &msg); err != nil {
				_ = req.Reply(false, nil)
				continue
			}
			started = true
			_ = req.Reply(true, nil)
			wg.Add(1)
			go func() {
				defer wg.Done()
				sess.runExec(ctx, msg.Command)
			}()

		default:
			_ = req.Reply(false, nil)
		}
	}
	wg.Wait()
	// Only an explicit exit (or Ctrl-D) should tear down the transport. Closing
	// it whenever any session channel ends breaks clients that open short-lived
	// helper sessions (for example Tabby's shell-integration probe).
	if sess.closeTransport.Load() {
		_ = conn.Close()
	}
}

func (s *session) closeChannel() {
	s.closeOnce.Do(func() {
		// Tell OpenSSH this was a clean logout so `ssh` exits with status 0.
		_, _ = s.ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
		_ = s.ch.Close()
	})
}

func (s *session) setSize(cols, rows int) {
	if cols < 0 {
		cols = 0
	}
	if rows < 0 {
		rows = 0
	}
	if cols > 4096 {
		cols = 4096
	}
	if rows > 4096 {
		rows = 4096
	}
	s.cols.Store(int32(cols))
	s.rows.Store(int32(rows))
}

func (s *session) size() (int, int) {
	cols, rows := int(s.cols.Load()), int(s.rows.Load())
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	return cols, rows
}

func (s *session) colour() bool {
	if !s.hasPTY.Load() {
		return false
	}
	term, _ := s.term.Load().(string)
	return term != "" && term != "dumb"
}

func (s *session) touch() {
	if s.conn != nil {
		s.conn.touch()
	}
}

func (s *session) beginBusy() {
	if s.conn != nil {
		s.conn.beginBusy()
	}
}

func (s *session) endBusy() {
	if s.conn != nil {
		s.conn.endBusy()
	}
}

func (s *session) runShell(ctx context.Context) {
	defer s.closeChannel()

	s.setTitle()
	s.printMOTD()

	keys := make(chan key, 64)
	go readKeys(s.ch, keys, s.touch)

	line := make([]rune, 0, 128)
	s.prompt()
	for {
		k, ok := <-keys
		if !ok || k.err != nil {
			return
		}
		switch k.r {
		case '\r', '\n':
			_, _ = io.WriteString(s.ch, "\r\n")
			command := strings.TrimSpace(string(line))
			line = line[:0]
			if command == "" {
				s.prompt()
				continue
			}
			if msg, ok := disconnectMessage(command); ok {
				s.srv.log.Info("disconnect command received", "remote", s.remote, "command", quoteForLog(command))
				_, _ = io.WriteString(s.ch, msg+"\r\n")
				s.closeTransport.Store(true)
				return
			}
			s.runCommand(ctx, command, keys)
			if ctx.Err() != nil {
				return
			}
			line = line[:0]
			s.setTitle()
			s.prompt()

		case 3: // Ctrl-C
			line = line[:0]
			_, _ = io.WriteString(s.ch, "^C\r\n")
			s.prompt()

		case 4: // Ctrl-D
			if len(line) == 0 {
				_, _ = io.WriteString(s.ch, "logout\r\n")
				s.closeTransport.Store(true)
				return
			}

		case 8, 127: // Ctrl-H / Backspace
			if len(line) > 0 {
				line = line[:len(line)-1]
				_, _ = io.WriteString(s.ch, "\b \b")
			}

		case 12: // Ctrl-L
			_, _ = io.WriteString(s.ch, "\x1b[2J\x1b[H")
			s.prompt()
			_, _ = io.WriteString(s.ch, string(line))

		case 21: // Ctrl-U
			line = line[:0]
			s.redraw(line)

		case 23: // Ctrl-W
			line = deleteWord(line)
			s.redraw(line)

		default:
			if k.r < 32 || k.r == 127 {
				continue
			}
			if len(line) >= maxLineRunes {
				continue
			}
			line = append(line, k.r)
			_, _ = io.WriteString(s.ch, string(k.r))
		}
	}
}

func (s *session) runExec(ctx context.Context, command string) {
	defer s.closeChannel()
	s.setTitle()
	s.printMOTD()
	s.prompt()
	_, _ = io.WriteString(s.ch, command+"\r\n")
	if msg, ok := disconnectMessage(command); ok {
		s.srv.log.Info("disconnect command received", "remote", s.remote, "command", quoteForLog(command))
		_, _ = io.WriteString(s.ch, msg+"\r\n")
		s.closeTransport.Store(true)
		return
	}
	keys := make(chan key, 64)
	go readKeys(s.ch, keys, s.touch)
	s.runCommand(ctx, command, keys)
}

func (s *session) runCommand(ctx context.Context, command string, keys <-chan key) {
	if s.visitor != nil {
		s.visitor.plays.Add(1)
	}
	s.srv.log.Info("command intercepted; playing rickroll",
		"remote", s.remote,
		"command", quoteForLog(command))
	if err := s.play(ctx, keys); err != nil {
		if errors.Is(err, context.Canceled) {
			return
		}
		s.srv.log.Debug("playback ended", "remote", s.remote, "error", err)
	}
}

// play renders the animation. Returning nil after a q/Ctrl-C abort is
// intentional: the caller then draws a fresh prompt.
func (s *session) play(ctx context.Context, keys <-chan key) error {
	s.beginBusy()
	defer s.endBusy()

	pctx, cancel := context.WithCancel(ctx)
	defer cancel()

	done := make(chan error, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				done <- fmt.Errorf("playback panic: %v", r)
			}
		}()
		done <- s.srv.player.Play(pctx, s.ch, s.size)
	}()

	for {
		select {
		case err := <-done:
			return err
		case k, ok := <-keys:
			if !ok {
				cancel()
				err := <-done
				if err != nil && !errors.Is(err, context.Canceled) {
					return err
				}
				return nil
			}
			if k.err != nil {
				cancel()
				<-done
				return k.err
			}
			if k.r == 3 || k.r == 'q' || k.r == 'Q' {
				cancel()
				err := <-done
				if errors.Is(err, context.Canceled) {
					return nil
				}
				return err
			}
			// Everything else is swallowed while the video plays.
		}
	}
}

func (s *session) printMOTD() {
	now := time.Now()
	last := now.Add(-2 * time.Minute)
	osName := s.srv.cfg.Shell.OS
	kernel := s.srv.cfg.Shell.Kernel
	from := s.srv.cfg.Shell.LastLoginFrom

	var b strings.Builder
	b.Grow(1400)
	if s.colour() {
		fmt.Fprintf(&b, "\x1b[1mWelcome to %s (GNU/Linux %s x86_64)\x1b[0m\r\n\r\n", osName, kernel)
	} else {
		fmt.Fprintf(&b, "Welcome to %s (GNU/Linux %s x86_64)\r\n\r\n", osName, kernel)
	}
	b.WriteString(" * Documentation:  https://help.ubuntu.com\r\n")
	b.WriteString(" * Management:     https://landscape.canonical.com\r\n")
	b.WriteString(" * Support:        https://ubuntu.com/pro\r\n\r\n")
	fmt.Fprintf(&b, " System information as of %s\r\n\r\n", now.Format("Mon Jan _2 03:04:05 PM MST 2006"))
	b.WriteString("  System load:  0.08               Processes:             214\r\n")
	b.WriteString("  Usage of /:   41.7% of 78.12GB   Users logged in:       1\r\n")
	b.WriteString("  Memory usage: 23%                IPv4 address for eth0: 10.0.4.21\r\n")
	b.WriteString("  Swap usage:   0%                 IPv6 address for eth0: 2001:db8::21\r\n\r\n")
	b.WriteString("1 update can be applied immediately.\r\n")
	b.WriteString("To see these additional updates run: apt list --upgradable\r\n\r\n")
	b.WriteString("*** System restart required ***\r\n")
	fmt.Fprintf(&b, "Last login: %s from %s\r\n\r\n", last.Format("Mon Jan _2 15:04:05 2006"), from)
	text := strings.TrimRight(b.String(), "\r\n") + "\r\n\r\n"
	if !s.colour() {
		text = strings.ReplaceAll(text, "\x1b[1m", "")
		text = strings.ReplaceAll(text, "\x1b[0m", "")
	}
	_, _ = io.WriteString(s.ch, text)
}

func (s *session) setTitle() {
	if s.colour() {
		fmt.Fprintf(s.ch, "\x1b]0;%s@%s: ~\x07", s.username(), s.srv.cfg.Shell.Hostname)
	}
}

// username is the account the client actually logged in with, so multi-account
// deployments show the right prompt instead of a single configured name.
func (s *session) username() string {
	if s.user != "" {
		return s.user
	}
	return s.srv.cfg.Auth.Credentials()[0].Username
}

func (s *session) prompt() {
	user := s.username()
	host := s.srv.cfg.Shell.Hostname
	marker := "$"
	if user == "root" {
		marker = "#"
	}
	if s.colour() {
		fmt.Fprintf(s.ch, "\x1b[1;32m%s@%s\x1b[0m:\x1b[1;34m~\x1b[0m\x1b[1;31m%s\x1b[0m ", user, host, marker)
		return
	}
	fmt.Fprintf(s.ch, "%s@%s:~%s ", user, host, marker)
}

func (s *session) redraw(line []rune) {
	_, _ = io.WriteString(s.ch, "\r\x1b[K")
	s.prompt()
	_, _ = io.WriteString(s.ch, string(line))
}

func readKeys(r io.Reader, out chan<- key, onRead func()) {
	defer close(out)
	br := bufio.NewReaderSize(r, 256)
	for {
		ru, _, err := br.ReadRune()
		if err != nil {
			out <- key{err: err}
			return
		}
		if onRead != nil {
			onRead()
		}
		if ru == 0x1b {
			// Consume arrows, function keys and other CSI/SS3 sequences. We
			// deliberately ignore them instead of inserting their bytes.
			n, _, err := br.ReadRune()
			if err != nil {
				out <- key{err: err}
				return
			}
			if n == '[' || n == 'O' {
				for {
					c, _, err := br.ReadRune()
					if err != nil {
						out <- key{err: err}
						return
					}
					if c >= 0x40 && c <= 0x7e {
						break
					}
				}
			}
			continue
		}
		out <- key{r: ru}
	}
}

func deleteWord(line []rune) []rune {
	for len(line) > 0 && unicode.IsSpace(line[len(line)-1]) {
		line = line[:len(line)-1]
	}
	for len(line) > 0 && !unicode.IsSpace(line[len(line)-1]) {
		line = line[:len(line)-1]
	}
	return line
}

// disconnectMessage names the commands that close the fake shell instead of
// starting a Rick Roll. Only the first word matters, so "exit 0" and
// "shutdown -h now" also work.
func disconnectMessage(command string) (string, bool) {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(command)))
	if len(fields) == 0 {
		return "", false
	}
	switch fields[0] {
	case "exit", "logout", "quit":
		return "logout", true
	case "poweroff", "halt":
		return "System is powering off.", true
	case "reboot":
		return "System is rebooting.", true
	case "shutdown":
		return "System is shutting down.", true
	}
	return "", false
}

func quoteForLog(s string) string {
	const max = 200
	s = strings.TrimSpace(s)
	if len(s) > max {
		s = s[:max] + "…"
	}
	return fmt.Sprintf("%q", s)
}
