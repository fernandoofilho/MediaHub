package middleware

import (
	"net/http"
	"testing"
	"time"
)

func TestLimiter(t *testing.T) {
	l := NewLimiter(2, time.Minute)
	if !l.Allow("1.2.3.4") || !l.Allow("1.2.3.4") || l.Allow("1.2.3.4") {
		t.Fatal("limite não segurou o terceiro envio")
	}
	if !l.Allow("5.6.7.8") {
		t.Fatal("outro ip foi bloqueado")
	}
}

func TestClientIPUsesLastForwardedHop(t *testing.T) {
	r, err := http.NewRequest(http.MethodGet, "/", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.RemoteAddr = "10.0.0.8:1234"
	r.Header.Set("X-Forwarded-For", "1.1.1.1, 203.0.113.9")
	if got := ClientIP(r, true); got != "203.0.113.9" {
		t.Fatal(got)
	}
	if got := ClientIP(r, false); got != "10.0.0.8" {
		t.Fatal(got)
	}
}
