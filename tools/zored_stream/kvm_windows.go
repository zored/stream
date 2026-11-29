package main

import (
	"log"
	"net/http"
	"os/exec"
)

func kvmRoutes(switchInput func() error) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /kvm/mac", func(w http.ResponseWriter, _ *http.Request) {
		if err := switchInput(); err != nil {
			log.Printf("kvm: %v", err)
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

func switchToMac() error {
	return exec.Command(`C:\Scripts\ControlMyMonitor.exe`, "/SetValue", "Primary", "60", "16").Run()
}
