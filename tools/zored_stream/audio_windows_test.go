package main

import "testing"

func TestCOMCallRejectsMissingInterface(t *testing.T) {
	if err := comCall(nil, 9); err == nil {
		t.Fatal("missing audio interface returned success")
	}
}
