package sshserver

import (
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// ipLimiter caps concurrent connections per client IP. A non-positive max
// disables tracking entirely.
type ipLimiter struct {
	mu     sync.Mutex
	max    int
	counts map[string]int
}

func newIPLimiter(max int) *ipLimiter {
	return &ipLimiter{max: max, counts: make(map[string]int)}
}

// acquire reserves a slot for ip. It returns false when the IP is already at
// the limit.
func (l *ipLimiter) acquire(ip string) bool {
	if l.max <= 0 {
		return true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.counts[ip] >= l.max {
		return false
	}
	l.counts[ip]++
	return true
}

func (l *ipLimiter) release(ip string) {
	if l.max <= 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if n := l.counts[ip]; n <= 1 {
		delete(l.counts, ip)
	} else {
		l.counts[ip] = n - 1
	}
}

func (l *ipLimiter) count(ip string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.counts[ip]
}

// connState tracks liveness for one SSH transport so the idle watchdog can
// close connections that stop sending input. Playback counts as activity.
type connState struct {
	conn   net.Conn
	remote string

	lastActivity atomic.Int64
	busy         atomic.Int32
}

func newConnState(conn net.Conn) *connState {
	st := &connState{conn: conn, remote: conn.RemoteAddr().String()}
	st.touch()
	return st
}

func (c *connState) touch() {
	c.lastActivity.Store(time.Now().UnixNano())
}

func (c *connState) beginBusy() {
	c.busy.Add(1)
	c.touch()
}

func (c *connState) endBusy() {
	c.touch()
	c.busy.Add(-1)
}

func (c *connState) idleFor(now time.Time) time.Duration {
	return now.Sub(time.Unix(0, c.lastActivity.Load()))
}

// watchIdle closes st.conn after timeout without client input or playback.
// done is closed when the connection handler finishes, so the watchdog does not
// outlive its connection.
func (s *Server) watchIdle(st *connState, timeout time.Duration, done <-chan struct{}) {
	interval := timeout / 4
	if interval > 30*time.Second {
		interval = 30 * time.Second
	}
	if interval < time.Second {
		interval = time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			if st.busy.Load() > 0 {
				st.touch()
				continue
			}
			idle := st.idleFor(time.Now())
			if idle >= timeout {
				s.log.Info("closing idle ssh connection",
					"remote", st.remote,
					"idle", idle.Round(time.Second).String())
				_ = st.conn.Close()
				return
			}
		}
	}
}
