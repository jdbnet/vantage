package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLoginLimiter(t *testing.T) {
	var l loginLimiter
	now := time.Now()
	for i := 0; i < loginMaxFailures; i++ {
		if !l.take("a", now) {
			t.Fatalf("refused at %d", i)
		}
	}
	if l.take("a", now) {
		t.Fatal("not limited")
	}
	if !l.take("b", now) || !l.take("a", now.Add(loginWindow)) {
		t.Fatal("limit did not stay with one address and expire")
	}
}

func TestLoginKey(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/api/login", nil)
	r.Header.Set("X-Forwarded-For", "1.1.1.1, 2.2.2.2")
	r.RemoteAddr = "10.0.0.2:5"
	if got := loginKey(r); got != "2.2.2.2" {
		t.Fatalf("behind proxy: %s", got)
	}
	r.RemoteAddr = "8.8.8.8:5"
	if got := loginKey(r); got != "8.8.8.8" {
		t.Fatalf("direct: %s", got)
	}
}
