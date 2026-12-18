package httpapi

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	loginMaxFailures = 10
	loginWindow      = 5 * time.Minute
)

type loginFailures struct {
	count int
	since time.Time
}

// loginLimiter slows password guessing: after too many failures an address
// waits out the window.
type loginLimiter struct {
	mu sync.Mutex
	m  map[string]loginFailures
}

// take records an attempt and reports whether it may go ahead. Counting before
// the password is checked stops parallel guesses slipping past.
func (l *loginLimiter) take(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil {
		l.m = map[string]loginFailures{}
	}
	for k, f := range l.m {
		if now.Sub(f.since) >= loginWindow {
			delete(l.m, k)
		}
	}
	f := l.m[key]
	if f.count >= loginMaxFailures {
		return false
	}
	if f.count == 0 {
		f.since = now
	}
	f.count++
	l.m[key] = f
	return true
}

func (l *loginLimiter) clear(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.m, key)
}

// loginKey is the peer address. Behind a proxy on a private address it is the
// last X-Forwarded-For entry, which that proxy added. Earlier entries are
// whatever the client sent.
func loginKey(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip == nil || !(ip.IsLoopback() || ip.IsPrivate()) {
		return host
	}
	parts := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	if last := strings.TrimSpace(parts[len(parts)-1]); last != "" {
		return last
	}
	return host
}
