package sshx

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"strconv"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// testSSH runs an SSH server that forwards direct-tcpip channels, or refuses
// them all as a server with AllowTcpForwarding off does.
func testSSH(t *testing.T, forbid bool) *Session {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		nc, err := ln.Accept()
		if err != nil {
			return
		}
		_, chans, reqs, err := ssh.NewServerConn(nc, cfg)
		if err != nil {
			return
		}
		go ssh.DiscardRequests(reqs)
		for nch := range chans {
			var to struct {
				Host     string
				Port     uint32
				From     string
				FromPort uint32
			}
			if forbid || ssh.Unmarshal(nch.ExtraData(), &to) != nil {
				_ = nch.Reject(ssh.Prohibited, "no")
				continue
			}
			target, err := net.Dial("tcp", net.JoinHostPort(to.Host, strconv.Itoa(int(to.Port))))
			if err != nil {
				_ = nch.Reject(ssh.ConnectionFailed, err.Error())
				continue
			}
			ch, chReqs, err := nch.Accept()
			if err != nil {
				_ = target.Close()
				continue
			}
			go ssh.DiscardRequests(chReqs)
			go func() {
				_, _ = io.Copy(target, ch)
				_ = target.(*net.TCPConn).CloseWrite()
			}()
			go func() {
				_, _ = io.Copy(ch, target)
				_ = ch.Close()
				_ = target.Close()
			}()
		}
	}()
	client, err := ssh.Dial("tcp", ln.Addr().String(), &ssh.ClientConfig{
		User:            "test",
		HostKeyCallback: ssh.FixedHostKey(signer.PublicKey()),
	})
	if err != nil {
		t.Fatal(err)
	}
	s := &Session{Client: client}
	t.Cleanup(s.Close)
	return s
}

// echoUpper reads a whole request, then answers, so it only works if the
// tunnel passes on the end of the request.
func echoUpper(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				b, _ := io.ReadAll(c)
				_, _ = c.Write(append([]byte("got "), b...))
			}()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

func dialLocal(port int) (net.Conn, error) {
	return net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), time.Second)
}

func TestTunnel(t *testing.T) {
	s := testSSH(t, false)
	port := echoUpper(t)

	info, listening, err := s.OpenTunnel(context.Background(), "127.0.0.1", port)
	if err != nil || !listening || info.LocalPort == 0 {
		t.Fatalf("open: %+v %v %v", info, listening, err)
	}
	again, _, err := s.OpenTunnel(context.Background(), "127.0.0.1", port)
	if err != nil || again != info || len(s.Tunnels()) != 1 {
		t.Fatalf("same target opened twice: %+v %v", again, err)
	}

	c, err := dialLocal(info.LocalPort)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = c.Write([]byte("hello"))
	_ = c.(*net.TCPConn).CloseWrite()
	got, err := io.ReadAll(c)
	if err != nil || string(got) != "got hello" {
		t.Fatalf("through tunnel: %q %v", got, err)
	}

	if !s.CloseTunnel(info.ID) || s.CloseTunnel(info.ID) {
		t.Fatal("close should work once")
	}
	if c, err := dialLocal(info.LocalPort); err == nil {
		_ = c.Close()
		t.Fatal("port still open after close")
	}
}

func TestTunnelNothingListening(t *testing.T) {
	s := testSSH(t, false)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	_, listening, err := s.OpenTunnel(context.Background(), "127.0.0.1", port)
	if err != nil || listening {
		t.Fatalf("want an open tunnel to a quiet port, got listening=%v err=%v", listening, err)
	}
}

func TestTunnelRefused(t *testing.T) {
	s := testSSH(t, true)
	_, _, err := s.OpenTunnel(context.Background(), "127.0.0.1", 80)
	if !errors.Is(err, ErrTunnelRefused) || len(s.Tunnels()) != 0 {
		t.Fatalf("got %v", err)
	}
}

func TestSessionCloseStopsTunnels(t *testing.T) {
	s := testSSH(t, false)
	info, _, err := s.OpenTunnel(context.Background(), "127.0.0.1", echoUpper(t))
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if c, err := dialLocal(info.LocalPort); err == nil {
		_ = c.Close()
		t.Fatal("port still open after the session closed")
	}
	if _, _, err := s.OpenTunnel(context.Background(), "127.0.0.1", 80); err == nil {
		t.Fatal("opened a tunnel on a closed session")
	}
}
