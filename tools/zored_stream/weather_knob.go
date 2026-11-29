package main

import (
	"net/http"
	"sync/atomic"
)

func (wx *weather) registerKnob(mux *http.ServeMux, cs *chats, hints *knobHints) {
	var wxKnob atomic.Bool
	handle(mux, "/knob/down", func() error {
		hints.press("l2", true)
		if wx.browsing() {
			wxKnob.Store(true)
			return wx.press()
		}
		return cs.pressDown(1)
	})
	handle(mux, "/knob/up", func() error {
		hints.press("l2", false)
		if wxKnob.Swap(false) {
			return nil
		}
		return cs.pressUp(1)
	})
	knobTurn := func(direction int) error {
		hints.turn("l2", direction)
		if !cs.capturing() && wx.turn(direction) {
			return nil
		}
		return cs.knobTurn(direction)
	}
	handle(mux, "/knob/forward", func() error { return knobTurn(1) })
	handle(mux, "/knob/back", func() error { return knobTurn(-1) })
}
