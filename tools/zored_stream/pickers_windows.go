package main

import (
	"log"
	"net/http"
	"strconv"
	"time"
)

func startWindowsPickers(em *emoji, sw *switcher, wf *wifi, pk pickers, emojiAddr, switchAddr, wifiAddr, aiAddr string) {
	emojiMux := http.NewServeMux()
	handle(emojiMux, "/emoji/tile", em.tile)
	emojiMux.HandleFunc("POST /emoji/{edge}", func(w http.ResponseWriter, r *http.Request) {
		side, ok := map[string]int{"l": emojiLeft, "r": emojiRight}[r.URL.Query().Get("s")]
		if !ok {
			http.Error(w, "s: l or r", http.StatusBadRequest)
			return
		}
		switch r.PathValue("edge") {
		case "start":
			y, err := strconv.ParseFloat(r.URL.Query().Get("y"), 64)
			if err != nil {
				http.Error(w, "invalid y", http.StatusBadRequest)
				return
			}
			pk.start(side, y)
		case "end":
			if err := pk.end(side); err != nil {
				log.Printf("/emoji/end: %v", err)
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
		default:
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	switchMux := http.NewServeMux()
	handle(switchMux, "/switch/tile/down", sw.tileDown)
	handle(switchMux, "/switch/tile/up", sw.tileUp)
	wifiMux := http.NewServeMux()
	handle(wifiMux, "/wifi/touch", wf.touch)
	handle(wifiMux, "/wifi/power", wf.power)
	aiMux := http.NewServeMux()
	aiMux.HandleFunc("POST /ai/slide", func(w http.ResponseWriter, r *http.Request) {
		y, err := strconv.ParseFloat(r.URL.Query().Get("y"), 64)
		if err != nil {
			http.Error(w, "invalid y", http.StatusBadRequest)
			return
		}
		pk.slide(emojiRight, y)
		w.WriteHeader(http.StatusNoContent)
	})
	for addr, mux := range map[string]*http.ServeMux{
		emojiAddr: emojiMux, switchAddr: switchMux, wifiAddr: wifiMux, aiAddr: aiMux,
	} {
		go func() { log.Fatal(http.ListenAndServe(addr, windowsModes(mux))) }()
	}
	em.publish()
	sw.publish()
	go em.animate()
	go sw.animate()
	go sw.work()
	go runWindowsPoll(switchIdleEvery, sw.idle)
	go runWindowsPoll(wifiPollEvery, wf.poll)
	go runWindowsPoll(wifiProbeEvery, wf.probe)
}

func runWindowsPoll(interval time.Duration, poll func()) {
	poll()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for range ticker.C {
		poll()
	}
}
