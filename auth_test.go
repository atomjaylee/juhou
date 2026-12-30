package main

import (
	"net/http/httptest"
	"testing"
)

func TestLoginUsesPeerAddress(t *testing.T) {
	r := httptest.NewRequest("POST", "/login", nil)
	r.RemoteAddr = "[::1]:8080"
	r.Header.Set("X-Forwarded-For", "192.0.2.10")
	r.Header.Set("X-Real-IP", "192.0.2.11")
	if got := clientIPFromRequest(r); got != "::1" {
		t.Fatalf("expected peer address, got %q", got)
	}
}

func TestNextPathStaysLocal(t *testing.T) {
	for _, next := range []string{"https://example.org", "//example.org", "/\\example.org", "/%5cexample.org", "/%2fexample.org", "/\texample.org", "/%zz"} {
		if got := safeNextPath(next); got != "/" {
			t.Errorf("unsafe destination %q", got)
		}
	}
	for _, next := range []string{"/?view=settings", "/actors/123?q=a%2Fb", "/search?q=中文"} {
		if got := safeNextPath(next); got != next {
			t.Errorf("lost destination %q", next)
		}
	}
}
