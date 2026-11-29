package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/png"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"golang.org/x/text/width"
)

func orcaWindowsCLI() string {
	if path := os.Getenv("ORCA_CLI_COMMAND"); path != "" {
		return path
	}
	if path, err := exec.LookPath("orca.exe"); err == nil {
		return path
	}
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "orca", "resources", "bin", "orca.exe")
}

func runOrca(path string, args ...string) ([]byte, error) {
	timeout := 8 * time.Second
	if args[0] == "computer" {
		timeout = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if exit := new(exec.ExitError); errors.As(err, &exit) {
		var reply struct {
			Error struct{ Code, Message string }
		}
		if json.Unmarshal(out, &reply) == nil && reply.Error.Message != "" {
			return nil, fmt.Errorf("Orca %s: %s: %s", strings.Join(args, " "), reply.Error.Code, reply.Error.Message)
		}
		return nil, fmt.Errorf("Orca %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(exit.Stderr)))
	}
	return out, err
}

func openWindowsOrcaChat(chat orcaChat) error {
	runtime, err := loadOrcaRuntime()
	if err != nil {
		return err
	}
	var reveal struct {
		OK          bool
		SessionID   string
		WorkspaceID string
		Refusal     struct{ Code, Message string }
	}
	if err := runtime.call("agentSession.reveal", map[string]string{"sessionId": chat.id}, &reveal); err != nil {
		return err
	}
	if !reveal.OK {
		return fmt.Errorf("Orca refused to reveal chat: %s: %s", reveal.Refusal.Code, reveal.Refusal.Message)
	}
	if reveal.SessionID != chat.id {
		return errors.New("Orca revealed a different chat")
	}
	selector := orcaWorkspaceSelector(reveal.WorkspaceID)
	var tabs orcaTabSnapshot
	if err := runtime.call("session.tabs.list", map[string]string{"worktree": selector}, &tabs); err != nil {
		return err
	}
	tabID := tabs.chatTab(chat.id)
	if tabID == "" {
		return errors.New("Orca did not publish the selected chat")
	}
	params := map[string]string{"worktree": selector, "tabId": tabID, "navigation": "host"}
	if err := runtime.call("session.tabs.activate", params, &tabs); err != nil {
		return err
	}
	for attempt := 0; tabs.activeChat() != chat.id && attempt < 4; attempt++ {
		time.Sleep(100 * time.Millisecond)
		if err := runtime.call("session.tabs.list", map[string]string{"worktree": selector}, &tabs); err != nil {
			return err
		}
	}
	if tabs.activeChat() != chat.id {
		return errors.New("Orca activated a different chat")
	}
	if err := runtime.foreground(); err != nil {
		return err
	}
	log.Printf("orca focus: opened selected chat")
	return nil
}

func (o *orca) frontChat(runtime orcaRuntime) (string, error) {
	hwnd := runtime.foregroundWindow()
	if hwnd == 0 {
		return "", nil
	}
	var inventory struct{ Snapshots []orcaTabSnapshot }
	if err := runtime.call("session.tabs.listAll", nil, &inventory); err != nil {
		return "", err
	}
	out, err := o.run("computer", "get-app-state", "--app", fmt.Sprintf("pid:%d", runtime.pid), "--session", "stream-controller-front", "--window-id", strconv.FormatUint(uint64(hwnd), 10), "--no-screenshot", "--json")
	if err != nil {
		return "", err
	}
	var reply struct {
		Result struct{ Snapshot struct{ TreeText string } }
	}
	if err := json.Unmarshal(out, &reply); err != nil {
		return "", err
	}
	if runtime.foregroundWindow() != hwnd {
		return "", nil
	}
	return orcaFrontChat(inventory.Snapshots, reply.Result.Snapshot.TreeText), nil
}

func orcaFrontChat(snapshots []orcaTabSnapshot, tree string) string {
	visible := map[string]bool{}
	floatingDepth := -1
	for _, line := range strings.Split(tree, "\n") {
		trimmed := strings.TrimLeft(line, " \t")
		depth := len(line) - len(trimmed)
		if floatingDepth >= 0 && depth > floatingDepth {
			continue
		}
		floatingDepth = -1
		_, description, _ := strings.Cut(trimmed, " ")
		if strings.HasPrefix(description, "group ") && strings.HasSuffix(description, " Floating workspace") {
			floatingDepth = depth
			continue
		}
		if strings.HasPrefix(description, "sortable ") {
			marker := strings.LastIndex(description, " Close tab ")
			if marker >= 0 {
				visible[description[marker+len(" Close tab "):]] = true
			}
		}
	}
	matchedWorkspace := ""
	active := ""
	for _, snapshot := range snapshots {
		for _, tab := range snapshot.Tabs {
			if tab.SessionID == "" || !visible[tab.Title] {
				continue
			}
			if matchedWorkspace != "" && matchedWorkspace != snapshot.Worktree {
				return ""
			}
			matchedWorkspace, active = snapshot.Worktree, snapshot.activeChat()
			break
		}
	}
	return active
}

func (o *orca) newWindowsChat() error {
	o.mu.Lock()
	workspace := "active"
	var env []string
	if i := o.index(); o.browsing() && i >= 0 {
		workspace, env = orcaWorkspaceSelector(o.spaces[i].id), o.spaces[i].env
	}
	o.closeLocked()
	o.mu.Unlock()
	out, err := o.run(append([]string{"agent", "installed", "--worktree", workspace}, append(slices.Clone(env), "--json")...)...)
	if err != nil {
		return err
	}
	var response struct {
		Result struct {
			Agents []struct {
				ID      string
				Default bool
			}
		}
	}
	if err := json.Unmarshal(out, &response); err != nil {
		return err
	}
	for _, agent := range response.Result.Agents {
		if agent.Default && agent.ID != "" {
			_, err := o.run(append([]string{"agent", "launch", "--agent", agent.ID, "--worktree", workspace, "--surface", "chat", "--focus"}, append(slices.Clone(env), "--json")...)...)
			return err
		}
	}
	return errors.New("Orca has no default agent in the active workspace")
}

type orcaTextGlyph struct {
	r            rune
	strong, code bool
	columns      int
}

func orcaRichRows(reply string, columns int) []string {
	var rows []string
	for _, paragraph := range strings.Split(reply, "\n") {
		var glyphs []orcaTextGlyph
		strong, code := false, false
		for _, r := range paragraph {
			switch r {
			case mdStrong:
				strong = !strong
				continue
			case mdCode:
				code = !code
				continue
			case '\t':
				r = ' '
			}
			if unicode.IsControl(r) {
				continue
			}
			n := 1
			switch width.LookupRune(r).Kind() {
			case width.EastAsianWide, width.EastAsianFullwidth:
				n = 2
			}
			if unicode.Is(unicode.Mn, r) || r == '\u200d' {
				n = 0
			}
			glyphs = append(glyphs, orcaTextGlyph{r, strong, code, n})
		}
		if len(glyphs) == 0 {
			rows = append(rows, "")
		}
		for len(glyphs) > 0 {
			end, used, space := 0, 0, -1
			for end < len(glyphs) && used+glyphs[end].columns <= columns {
				if glyphs[end].r == ' ' && end > 0 {
					space = end
				}
				used += glyphs[end].columns
				end++
			}
			next := end
			if end < len(glyphs) && space > 0 {
				end, next = space, space+1
			}
			rows = append(rows, orcaRichRow(glyphs[:end]))
			glyphs = glyphs[next:]
		}
	}
	return rows
}

func orcaRichRow(glyphs []orcaTextGlyph) string {
	var row strings.Builder
	for len(glyphs) > 0 {
		first := glyphs[0]
		var span strings.Builder
		for len(glyphs) > 0 && glyphs[0].strong == first.strong && glyphs[0].code == first.code {
			span.WriteRune(glyphs[0].r)
			glyphs = glyphs[1:]
		}
		switch {
		case first.strong:
			row.WriteString(`<tspan fill="#fff" font-weight="bold">`)
		case first.code:
			row.WriteString(`<tspan fill="#fff">`)
		default:
			row.WriteString(`<tspan>`)
		}
		row.WriteString(orcaEscape(span.String()))
		row.WriteString(`</tspan>`)
	}
	return row.String()
}

func orcaEscape(text string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(text))
	return b.String()
}

func configureOrca(o *orca) {
	path := orcaWindowsCLI()
	o.run = func(args ...string) ([]byte, error) { return runOrca(path, args...) }
	o.openSelected = openWindowsOrcaChat
}

func orcaIconPNG(c orcaChat) []byte {
	label := titleEmoji(c.name)
	if label == "" {
		switch c.model {
		case "claude":
			label = "C"
		case "openai":
			label = "AI"
		default:
			return nil
		}
	}
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	drawChatLabel(img, calText{text: label, x: 0, y: 0, w: 32, h: 32, size: 20, rgb: whiteRGB, center: true})
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		log.Printf("orca: encode icon: %v", err)
	}
	return out.Bytes()
}

func orcaRichLines(text string, w, size float64) int {
	return len(orcaRichRows(text, chatTextColumns(w, size)))
}

func orcaStripPNG(w, h, push float64, texts ...calText) (string, error) {
	var svg strings.Builder
	fmt.Fprintf(&svg, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %g %g"><g transform="translate(0 %g) rotate(-90)" font-family="%s">`, h, w, w, stripFont)
	for _, text := range texts {
		if !text.rich {
			writeChatText(&svg, text)
			continue
		}
		rows := orcaRichRows(text.text, chatTextColumns(text.w, text.size))
		for i, row := range rows {
			y := text.y + text.size + float64(i)*text.size*1.25
			if y >= 0 && y <= h+text.size {
				fmt.Fprintf(&svg, `<text xml:space="preserve" x="%g" y="%g" font-size="%g" fill="#%06x">%s</text>`, text.x, y, text.size, text.rgb, row)
			}
		}
	}
	if bar := chatsEndBar(w, h, push); bar.w > 0 {
		fmt.Fprintf(&svg, `<rect x="%g" y="%g" width="%g" height="%g" fill="#fff"/>`, bar.x, bar.y, bar.w, bar.h)
	}
	svg.WriteString(`</g></svg>`)
	return dataURI(svg.String()), nil
}

type windowsOrcaControls struct {
	orca        *orca
	claimStrips func()
	mu          sync.Mutex
	pressedAt   [2]time.Time
	turned      bool
	frontID     string
}

func (c *windowsOrcaControls) down(control int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pressedAt[control] = time.Now()
	if control == 0 {
		c.turned = false
	}
	return nil
}

func (c *windowsOrcaControls) up(control int) error {
	c.mu.Lock()
	pressed, turned := c.pressedAt[control], control == 0 && c.turned
	c.pressedAt[control] = time.Time{}
	c.mu.Unlock()
	if pressed.IsZero() || turned {
		return nil
	}
	elapsed := time.Since(pressed)
	if elapsed >= 8*time.Second {
		return nil
	}
	if elapsed >= 400*time.Millisecond {
		return c.orca.newWindowsChat()
	}
	return c.focus()
}

func (c *windowsOrcaControls) turn(direction int) error {
	c.mu.Lock()
	c.turned = c.turned || !c.pressedAt[0].IsZero()
	c.mu.Unlock()
	c.claimStrips()
	if !c.orca.chatStep(direction) {
		c.orca.step(direction)
	}
	return nil
}

func (c *windowsOrcaControls) focus() error {
	c.claimStrips()
	c.mu.Lock()
	frontID := c.frontID
	c.mu.Unlock()
	o := c.orca
	o.mu.Lock()
	if !o.browsing() {
		flat := orcaFlat(o.spaces)
		if len(flat) == 0 {
			o.mu.Unlock()
			return errors.New("no Orca chats to open")
		}
		i := slices.IndexFunc(flat, func(pos orcaSlot) bool {
			return o.spaces[pos.space].chats[pos.chat].id == frontID
		})
		pos := flat[agentStep(i, 1, len(flat))]
		o.space, o.chat = o.spaces[pos.space].id, pos.chat
		o.till = time.Now().Add(chatsBrowseFor)
		o.publishLocked()
	}
	o.mu.Unlock()
	return o.open()
}

func (c *windowsOrcaControls) watchFront() {
	lastError := ""
	for range time.Tick(2 * time.Second) {
		if c.orca.capturing() {
			continue
		}
		runtime, err := loadOrcaRuntime()
		var id string
		if err == nil {
			id, err = c.orca.frontChat(runtime)
		}
		if err != nil {
			if err.Error() != lastError {
				log.Printf("orca front chat: %v", err)
				lastError = err.Error()
			}
			continue
		}
		lastError = ""
		if id != "" {
			c.mu.Lock()
			c.frontID = id
			c.mu.Unlock()
		}
	}
}
