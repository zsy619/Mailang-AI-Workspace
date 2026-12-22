package gateway

import (
	"net"
	"net/http"
	"sync"
	"time"
)

const defaultStreamIdle = 90 * time.Second

// newStreamClient returns a client tuned for long-lived SSE responses:
// no overall Timeout (a long answer is legitimately slow), but bounded connect
// and header phases so a dead upstream fails fast instead of hanging.
func newStreamClient() *http.Client {
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	return &http.Client{Transport: transport}
}

// idleGuard closes the response body when the upstream stops producing data.
// Without it, a half-open TCP connection pins the reading goroutine forever.
type idleGuard struct {
	mu     sync.Mutex
	timer  *time.Timer
	idle   time.Duration
	fired  bool
	onIdle func()
}

func newIdleGuard(idle time.Duration, onIdle func()) *idleGuard {
	if idle <= 0 {
		idle = defaultStreamIdle
	}
	g := &idleGuard{idle: idle, onIdle: onIdle}
	g.timer = time.AfterFunc(idle, g.fire)
	return g
}

func (g *idleGuard) fire() {
	g.mu.Lock()
	if g.fired {
		g.mu.Unlock()
		return
	}
	g.fired = true
	g.mu.Unlock()
	g.onIdle()
}

// touch resets the deadline; called for every chunk received.
func (g *idleGuard) touch() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.fired {
		return
	}
	g.timer.Reset(g.idle)
}

func (g *idleGuard) stop() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.timer.Stop()
}

func (g *idleGuard) timedOut() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.fired
}

func (g *idleGuard) timeoutMessage() string {
	return "模型响应超时：" + g.idle.String() + " 内没有收到新数据"
}
