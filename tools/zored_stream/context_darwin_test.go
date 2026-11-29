package main

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestAgentsContextBar(t *testing.T) {
	ctx := &chatContext{Percent: 92}
	svg := agentsSVG(nil, nil, -1, -1, 1, ctx)
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(svg, "data:image/svg+xml;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `<rect width="92.0" height="4" fill="#FF6666"/>`) {
		t.Errorf("no red context bar in %s", raw)
	}
}
