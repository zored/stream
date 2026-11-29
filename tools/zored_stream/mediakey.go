//go:build darwin

package main

import (
	"net/http"

	"github.com/zored/stream/tools/zored_stream/internal/mediakey"
)

var mediaKeys = mediakey.Keys

func serveKey(post func(int) error) http.HandlerFunc {
	return mediakey.Handler(post)
}
