package sshx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/jdbnet/vantage/internal/idgen"
	"golang.org/x/crypto/ssh"
)

const (
	maxTunnels   = 20
	tunnelDialTO = 10 * time.Second
)

var (
	ErrTunnelRefused = errors.New("the server does not allow port forwarding (check AllowTcpForwarding in its sshd_config)")
	errSessionClosed = errors.New("ssh session closed")
)

// TunnelInfo describes a local port forwarded over a session.
type TunnelInfo struct {
	ID         string `json:"id"`
	Host       string `json:"host"`
	RemotePort int    `json:"remote_port"`
	LocalPort  int    `json:"local_port"`
}

// tunnel listens on loopback and forwards each connection to an address as
// seen from the server, like ssh -L.
type tunnel struct {
	info   TunnelInfo
	ln     net.Listener
	client *ssh.Client

	mu     sync.Mutex
	closed bool
	conns  map[net.Conn]struct{}
}

// OpenTunnel forwards a random loopback port to host:port through the session.
// Asking again for the same target returns the tunnel already open. listening
// is false when nothing answered on the target, which may only mean that the
// service has not started yet.
func (s *Session) OpenTunnel(ctx context.Context, host string, port int) (info TunnelInfo, listening bool, err error) {
	s.mu.Lock()
	client := s.Client
	s.mu.Unlock()
	if client == nil {
		return TunnelInfo{}, false, errSessionClosed
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))

	ctx, cancel := context.WithTimeout(ctx, tunnelDialTO)
	defer cancel()
	probe, err := client.DialContext(ctx, "tcp", addr)
	var refused *ssh.OpenChannelError
	switch {
	case err == nil:
		_ = probe.Close()
		listening = true
	case errors.As(err, &refused) && refused.Reason == ssh.Prohibited:
		return TunnelInfo{}, false, ErrTunnelRefused
	case errors.As(err, &refused), errors.Is(err, context.DeadlineExceeded):
	default:
		return TunnelInfo{}, false, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Client == nil {
		return TunnelInfo{}, false, errSessionClosed
	}
	for _, t := range s.tunnels {
		if t.info.Host == host && t.info.RemotePort == port {
			return t.info, listening, nil
		}
	}
	if len(s.tunnels) >= maxTunnels {
		return TunnelInfo{}, false, fmt.Errorf("a session can have at most %d tunnels", maxTunnels)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return TunnelInfo{}, false, err
	}
	t := &tunnel{
		info: TunnelInfo{
			ID:         idgen.New(),
			Host:       host,
			RemotePort: port,
			LocalPort:  ln.Addr().(*net.TCPAddr).Port,
		},
		ln:     ln,
		client: client,
		conns:  map[net.Conn]struct{}{},
	}
	s.tunnels = append(s.tunnels, t)
	go t.serve(addr)
	return t.info, listening, nil
}

// Tunnels lists the session's open tunnels, oldest first.
func (s *Session) Tunnels() []TunnelInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]TunnelInfo, 0, len(s.tunnels))
	for _, t := range s.tunnels {
		out = append(out, t.info)
	}
	return out
}

// CloseTunnel stops a tunnel and drops its connections.
func (s *Session) CloseTunnel(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.tunnels, func(t *tunnel) bool { return t.info.ID == id })
	if i < 0 {
		return false
	}
	s.tunnels[i].close()
	s.tunnels = slices.Delete(s.tunnels, i, i+1)
	return true
}

func (t *tunnel) serve(addr string) {
	for {
		local, err := t.ln.Accept()
		if err != nil {
			return
		}
		go t.forward(local, addr)
	}
}

func (t *tunnel) forward(local net.Conn, addr string) {
	defer local.Close()
	if !t.track(local) {
		return
	}
	defer t.untrack(local)
	remote, err := t.client.Dial("tcp", addr)
	if err != nil {
		return
	}
	defer remote.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(remote, local)
		closeWrite(remote)
	}()
	_, _ = io.Copy(local, remote)
	closeWrite(local)
	<-done
}

// closeWrite passes an end of stream on, leaving the other direction open.
func closeWrite(c net.Conn) {
	if half, ok := c.(interface{ CloseWrite() error }); ok {
		_ = half.CloseWrite()
		return
	}
	_ = c.Close()
}

func (t *tunnel) track(c net.Conn) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return false
	}
	t.conns[c] = struct{}{}
	return true
}

func (t *tunnel) untrack(c net.Conn) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.conns, c)
}

func (t *tunnel) close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closed = true
	_ = t.ln.Close()
	for c := range t.conns {
		_ = c.Close()
	}
}
