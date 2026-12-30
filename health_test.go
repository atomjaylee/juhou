package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestContainerHealth(t *testing.T) {
	for _, code := range []int{200, 302, 503} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }))
		err := checkHealth(s.URL)
		s.Close()
		if (err == nil) != (code == 200) {
			t.Errorf("status %d: %v", code, err)
		}
	}
}
