package main

import (
	"errors"
	"net/http/httptest"
	"testing"
)

func TestKVMRoute(t *testing.T) {
	called := 0
	mux := kvmRoutes(func() error { called++; return nil })
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("POST", "/kvm/mac", nil))
	if w.Code != 204 || called != 1 {
		t.Fatalf("status %d calls %d", w.Code, called)
	}
	w = httptest.NewRecorder()
	mux = kvmRoutes(func() error { return errors.New("failure") })
	mux.ServeHTTP(w, httptest.NewRequest("POST", "/kvm/mac", nil))
	if w.Code != 409 {
		t.Fatalf("failure status %d", w.Code)
	}
}
