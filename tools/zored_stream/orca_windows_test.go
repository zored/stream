package main

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestWindowsOrcaReplyStrip(t *testing.T) {
	uri := orcaStrip(orcaChat{name: "Check & ship"}, orcaReply("**Ready**"), 0, 0)
	_, encoded, _ := strings.Cut(uri, ",")
	svg, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || !strings.Contains(string(svg), "Check &amp; ship") || !strings.Contains(string(svg), `font-weight="bold">Ready`) {
		t.Fatalf("strip does not render an escaped title and formatted reply: %s (%v)", svg, err)
	}
}

func TestWindowsOrcaTurningConsumesPress(t *testing.T) {
	o, calls, _ := testOrca(t)
	controls := windowsOrcaControls{orca: o, claimStrips: func() {}}
	if err := controls.down(0); err != nil {
		t.Fatal(err)
	}
	if err := controls.turn(-1); err != nil {
		t.Fatal(err)
	}
	if err := controls.up(0); err != nil {
		t.Fatal(err)
	}
	if !o.capturing() || o.space != "f1" {
		t.Fatal("turn did not select the last workspace")
	}
	select {
	case <-calls.done:
		t.Fatal("turn followed by release opened a chat")
	default:
	}
}

func TestOrcaFrontChatUsesActiveSessionInVisibleWorkspace(t *testing.T) {
	first := orcaTabSnapshot{Worktree: "first", ActiveTabID: "reopened-tab"}
	first.Tabs = append(first.Tabs, struct{ ID, Title, SessionID string }{
		ID: "reopened-tab", Title: "Working tab", SessionID: "active",
	}, struct{ ID, Title, SessionID string }{
		ID: "other-tab", Title: "Other tab", SessionID: "other",
	})
	second := orcaTabSnapshot{Worktree: "second", ActiveTabID: "another-tab"}
	second.Tabs = append(second.Tabs, struct{ ID, Title, SessionID string }{
		ID: "another-tab", Title: "Another tab", SessionID: "another",
	})
	visible := "72 sortable Working tab Close tab Working tab\n74 sortable Other tab Close tab Other tab"
	if got := orcaFrontChat([]orcaTabSnapshot{first, second}, visible+"\n90 group Another tab Floating workspace\n\t91 sortable Another tab Close tab Another tab"); got != "active" {
		t.Fatalf("active chat = %q", got)
	}
	second.Tabs[0].Title = "Working tab"
	if got := orcaFrontChat([]orcaTabSnapshot{first, second}, visible); got != "" {
		t.Fatalf("ambiguous workspace reported chat %q", got)
	}
}
