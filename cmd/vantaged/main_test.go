package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProbeHealthHealthy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/health" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	if code := probeHealth(addr); code != 0 {
		t.Fatalf("healthy probe returned %d", code)
	}
}

func TestProbeHealthUnhealthy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	if code := probeHealth(addr); code != 1 {
		t.Fatalf("unhealthy probe returned %d", code)
	}
}

func TestProbeHealthBadAddress(t *testing.T) {
	if code := probeHealth("not-a-valid-address"); code != 1 {
		t.Fatalf("bad address returned %d", code)
	}
}

func TestProbeHealthNoServer(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if code := probeHealth(addr); code != 1 {
		t.Fatalf("closed port returned %d", code)
	}
}
