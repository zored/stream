//go:build darwin

package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	vkwsPollMs      = 60000
	vkwsTail        = 50
	vkwsScanWorkers = 6
	vkwsAvatarSize  = "64"
	vkwsPreview     = "800"
	vkwsBackoff     = 5 * time.Second
)

var errVkwsSession = errors.New("vkws: session expired, run vkws_auth_login in the vkworkspace MCP")

func vkwsSessionPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config/ai-launcher/mcp/lighthouse/generic_vkworkspace/current/bin/session.json")
}

func vkwsKnownPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config/zored-stream/vkws-dialogs")
}

// vkwsKnown: dialogs seen via histDlgState; the buddylist lacks 1:1 chats, so the startup scan reads them from here.
type vkwsKnown struct {
	file string
	sns  map[string]bool
}

func loadVkwsKnown(file string) (*vkwsKnown, error) {
	k := &vkwsKnown{file: file, sns: map[string]bool{}}
	b, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return k, nil
	}
	if err != nil {
		return nil, fmt.Errorf("vkws: known dialogs: %w", err)
	}
	for _, sn := range strings.Fields(string(b)) {
		k.sns[sn] = true
	}
	return k, nil
}

func (k *vkwsKnown) list() []string {
	out := make([]string, 0, len(k.sns))
	for sn := range k.sns {
		out = append(out, sn)
	}
	sort.Strings(out)
	return out
}

func (k *vkwsKnown) add(sns []string) error {
	grew := false
	for _, sn := range sns {
		if !k.sns[sn] {
			k.sns[sn] = true
			grew = true
		}
	}
	if !grew {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(k.file), 0o755); err != nil {
		return fmt.Errorf("vkws: known dialogs: %w", err)
	}
	if err := os.WriteFile(k.file, []byte(strings.Join(k.list(), "\n")+"\n"), 0o644); err != nil {
		return fmt.Errorf("vkws: known dialogs: %w", err)
	}
	return nil
}

type vkwsSession struct {
	BaseURL      string `json:"base_url"`
	BaseHost     string `json:"base_host"`
	APIVersion   int    `json:"api_version"`
	AIMSID       string `json:"aimsid"`
	FetchBaseURL string `json:"fetch_base_url"`
}

func loadVkwsSession(path string) (*vkwsSession, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("vkws: read session: %w", err)
	}
	var s vkwsSession
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("vkws: parse session: %w", err)
	}
	if s.AIMSID == "" || s.FetchBaseURL == "" || s.BaseURL == "" {
		return nil, errVkwsSession
	}
	return &s, nil
}

type vkwsBuddy struct {
	sn, name string
	muted    bool
}

type vkwsEvents struct {
	next    string
	wait    time.Duration
	buddies []vkwsBuddy
	changed []string
}

func parseVkwsEvents(b []byte) (vkwsEvents, error) {
	var r struct {
		Response struct {
			StatusCode int `json:"statusCode"`
			Data       struct {
				FetchBaseURL    string `json:"fetchBaseURL"`
				TimeToNextFetch int64  `json:"timeToNextFetch"`
				Events          []struct {
					Type      string          `json:"type"`
					EventData json.RawMessage `json:"eventData"`
				} `json:"events"`
			} `json:"data"`
		} `json:"response"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return vkwsEvents{}, fmt.Errorf("vkws: decode events: %w", err)
	}
	if c := r.Response.StatusCode; c != http.StatusOK {
		if c == 401 || c == 403 || c == 460 || c == 607 {
			return vkwsEvents{}, errVkwsSession
		}
		return vkwsEvents{}, fmt.Errorf("vkws: fetchEvents status %d", c)
	}
	out := vkwsEvents{next: r.Response.Data.FetchBaseURL, wait: time.Duration(r.Response.Data.TimeToNextFetch) * time.Millisecond}
	for _, e := range r.Response.Data.Events {
		switch e.Type {
		case "buddylist":
			var bl struct {
				Groups []struct {
					Buddies []struct {
						AimID    string `json:"aimId"`
						Friendly string `json:"friendly"`
						Mute     int    `json:"mute"`
						Deleted  bool   `json:"deleted"`
					} `json:"buddies"`
				} `json:"groups"`
			}
			if err := json.Unmarshal(e.EventData, &bl); err != nil {
				return vkwsEvents{}, fmt.Errorf("vkws: decode buddylist: %w", err)
			}
			for _, g := range bl.Groups {
				for _, b := range g.Buddies {
					if b.AimID == "" || b.Deleted {
						continue
					}
					out.buddies = append(out.buddies, vkwsBuddy{sn: b.AimID, name: b.Friendly, muted: b.Mute != 0})
				}
			}
		case "histDlgState":
			var h struct {
				SN string `json:"sn"`
			}
			if err := json.Unmarshal(e.EventData, &h); err != nil {
				return vkwsEvents{}, fmt.Errorf("vkws: decode histDlgState: %w", err)
			}
			if h.SN != "" {
				out.changed = append(out.changed, h.SN)
			}
		}
	}
	return out, nil
}

type vkwsDialog struct {
	unread int
	at     time.Time
	text   string
	name   string
	sender string
	last   int64
	msgs   []vkwsMsg
}

type vkwsMsg struct {
	text, sender string
	images       []string
}

type vkwsRawMsg struct {
	MsgID    int64  `json:"msgId"`
	Time     int64  `json:"time"`
	Outgoing bool   `json:"outgoing"`
	Text     string `json:"text"`
	Class    string `json:"class"`
	Chat     struct {
		Sender string `json:"sender"`
	} `json:"chat"`
	Parts []struct {
		MediaType string `json:"mediaType"`
		Text      string `json:"text"`
	} `json:"parts"`
	Filesharing []struct {
		ID   string `json:"id"`
		Mime string `json:"mime"`
	} `json:"filesharing"`
}

// images: file ids of the pictures attached to the message.
func (m vkwsRawMsg) images() []string {
	var ids []string
	for _, f := range m.Filesharing {
		if strings.HasPrefix(f.Mime, "image/") && f.ID != "" {
			ids = append(ids, f.ID)
		}
	}
	return ids
}

func (m vkwsRawMsg) text() string {
	text := m.Text
	if text == "" {
		for _, p := range m.Parts {
			if p.MediaType != "quote" {
				text += " " + p.Text
			}
		}
	}
	return strings.Join(strings.Fields(text), " ")
}

// sender: who wrote an incoming group message; empty in 1:1 chats and for own messages.
func (m vkwsRawMsg) sender(sn string) string {
	if m.Outgoing || m.Chat.Sender == sn {
		return ""
	}
	return m.Chat.Sender
}

func parseVkwsHistory(sn string, b []byte) (vkwsDialog, error) {
	var r struct {
		Status struct {
			Code int `json:"code"`
		} `json:"status"`
		Results struct {
			UnreadCnt int `json:"unreadCnt"`
			Yours     struct {
				LastRead int64 `json:"lastRead"`
			} `json:"yours"`
			Messages []vkwsRawMsg `json:"messages"`
			Persons  []struct {
				SN       string `json:"sn"`
				Friendly string `json:"friendly"`
			} `json:"persons"`
		} `json:"results"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return vkwsDialog{}, fmt.Errorf("vkws: decode history: %w", err)
	}
	switch r.Status.Code {
	case 20000:
	case 40001, 40100, 40101, 40102:
		return vkwsDialog{}, errVkwsSession
	default:
		return vkwsDialog{}, fmt.Errorf("vkws: getHistory status %d", r.Status.Code)
	}
	var d vkwsDialog
	res := r.Results
	msgs := slices.Clone(res.Messages)
	slices.SortFunc(msgs, func(a, b vkwsRawMsg) int { return cmp.Compare(a.MsgID, b.MsgID) })
	for _, m := range msgs {
		if m.MsgID > res.Yours.LastRead && !m.Outgoing && m.Class != "event" {
			d.unread++
			d.msgs = append(d.msgs, vkwsMsg{text: m.text(), sender: m.sender(sn), images: m.images()})
		}
	}
	if res.UnreadCnt > d.unread {
		d.unread = res.UnreadCnt
	}
	if n := len(res.Messages); n > 0 {
		last := res.Messages[0]
		for _, m := range res.Messages {
			if m.MsgID > last.MsgID {
				last = m
			}
		}
		d.at = time.Unix(last.Time, 0)
		d.last = last.MsgID
		d.text = last.text()
		d.sender = last.sender(sn)
	}
	for _, p := range res.Persons {
		if p.SN == sn {
			d.name = p.Friendly
		}
	}
	return d, nil
}

type vkwsClient struct {
	http *http.Client
	s    *vkwsSession
	seq  int
	mu   sync.Mutex
}

func (c *vkwsClient) get(ctx context.Context, u string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, 0, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, redactAimsid(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return b, resp.StatusCode, err
}

func redactAimsid(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("%s: %w", ue.Op, ue.Err)
	}
	return err
}

func (c *vkwsClient) fetch(ctx context.Context, base string, first bool) (vkwsEvents, error) {
	u, err := url.Parse(base)
	if err != nil {
		return vkwsEvents{}, fmt.Errorf("vkws: fetch url: %w", err)
	}
	c.mu.Lock()
	c.seq++
	r := c.seq
	c.mu.Unlock()
	q := u.Query()
	q.Set("f", "json")
	q.Set("r", strconv.Itoa(r))
	q.Set("timeout", strconv.Itoa(vkwsPollMs))
	q.Set("peek", "0")
	if first {
		q.Set("first", "1")
	}
	u.RawQuery = q.Encode()
	b, code, err := c.get(ctx, u.String())
	if err != nil {
		return vkwsEvents{}, fmt.Errorf("vkws: fetchEvents: %w", err)
	}
	if code == http.StatusUnauthorized || code == http.StatusForbidden {
		return vkwsEvents{}, errVkwsSession
	}
	if code == http.StatusTooManyRequests {
		return vkwsEvents{next: base, wait: vkwsBackoff}, nil
	}
	if code != http.StatusOK {
		return vkwsEvents{}, fmt.Errorf("vkws: fetchEvents http %d", code)
	}
	return parseVkwsEvents(b)
}

func (c *vkwsClient) rapi(ctx context.Context, method string, params map[string]any) ([]byte, error) {
	c.mu.Lock()
	c.seq++
	id := fmt.Sprintf("%d-%d", time.Now().UnixMilli(), c.seq)
	c.mu.Unlock()
	body, _ := json.Marshal(map[string]any{"reqId": id, "aimsid": c.s.AIMSID, "params": params})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.s.BaseURL+"/api/v151/rapi/"+method, strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("vkws: %s: %w", method, redactAimsid(err))
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("vkws: %s: %w", method, err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("vkws: %s http %d", method, resp.StatusCode)
	}
	return b, nil
}

func (c *vkwsClient) history(ctx context.Context, sn string) (vkwsDialog, error) {
	b, err := c.rapi(ctx, "getHistory", map[string]any{"sn": sn, "fromMsgId": -1, "count": -vkwsTail, "patchVersion": "init"})
	if err != nil {
		return vkwsDialog{}, err
	}
	return parseVkwsHistory(sn, b)
}

func (c *vkwsClient) markRead(ctx context.Context, sn string, last int64) error {
	b, err := c.rapi(ctx, "setDlgState", map[string]any{"sn": sn, "lastRead": last})
	if err != nil {
		return err
	}
	var r struct {
		Status struct {
			Code int `json:"code"`
		} `json:"status"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return fmt.Errorf("vkws: decode setDlgState: %w", err)
	}
	switch r.Status.Code {
	case 20000:
		return nil
	case 40001, 40100, 40101, 40102:
		return errVkwsSession
	}
	return fmt.Errorf("vkws: setDlgState status %d", r.Status.Code)
}

func (c *vkwsClient) userMute(ctx context.Context, sn string) (bool, error) {
	b, err := c.rapi(ctx, "getUserInfo", map[string]any{"sn": sn})
	if err != nil {
		return false, err
	}
	return parseVkwsUserMute(b)
}

func parseVkwsUserMute(b []byte) (bool, error) {
	var r struct {
		Status struct {
			Code int `json:"code"`
		} `json:"status"`
		Results struct {
			Mute bool `json:"mute"`
		} `json:"results"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return false, fmt.Errorf("vkws: decode getUserInfo: %w", err)
	}
	switch r.Status.Code {
	case 20000:
		return r.Results.Mute, nil
	case 40001, 40100, 40101, 40102:
		return false, errVkwsSession
	}
	return false, fmt.Errorf("vkws: getUserInfo status %d", r.Status.Code)
}

func (c *vkwsClient) avatar(ctx context.Context, sn string) ([]byte, error) {
	host := c.s.BaseHost
	if strings.HasPrefix(host, "u.") {
		host = "ub." + host[2:]
	}
	q := url.Values{"aimsid": {c.s.AIMSID}, "targetSn": {sn}, "size": {vkwsAvatarSize}}
	u := fmt.Sprintf("https://%s/api/v%d/files/avatar/get?%s", host, c.s.APIVersion, q.Encode())
	b, code, err := c.get(ctx, u)
	if err != nil {
		return nil, fmt.Errorf("vkws: avatar: %w", err)
	}
	switch code {
	case http.StatusOK:
		return b, nil
	case http.StatusNotFound:
		return nil, nil
	}
	return nil, fmt.Errorf("vkws: avatar http %d", code)
}

// image downloads the vkwsPreview px preview of a shared file: files/info hands out the preview links.
func (c *vkwsClient) image(ctx context.Context, id string) ([]byte, error) {
	q := url.Values{"aimsid": {c.s.AIMSID}, "previews": {vkwsPreview}}
	b, code, err := c.get(ctx, fmt.Sprintf("%s/api/v%d/files/info/%s/?%s", c.s.BaseURL, c.s.APIVersion, url.PathEscape(id), q.Encode()))
	if err != nil {
		return nil, fmt.Errorf("vkws: files/info: %w", err)
	}
	if code != http.StatusOK {
		return nil, fmt.Errorf("vkws: files/info http %d", code)
	}
	u, err := parseVkwsPreview(b)
	if err != nil {
		return nil, err
	}
	img, code, err := c.get(ctx, u)
	if err != nil {
		return nil, fmt.Errorf("vkws: preview: %w", err)
	}
	if code != http.StatusOK {
		return nil, fmt.Errorf("vkws: preview http %d", code)
	}
	return img, nil
}

func parseVkwsPreview(b []byte) (string, error) {
	var r struct {
		Status struct {
			Code int `json:"code"`
		} `json:"status"`
		Result struct {
			Previews map[string]string `json:"previews"`
		} `json:"result"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return "", fmt.Errorf("vkws: decode files/info: %w", err)
	}
	switch r.Status.Code {
	case 20000:
	case 40001, 40100, 40101, 40102:
		return "", errVkwsSession
	default:
		return "", fmt.Errorf("vkws: files/info status %d", r.Status.Code)
	}
	if u := r.Result.Previews[vkwsPreview]; u != "" {
		return u, nil
	}
	return "", fmt.Errorf("vkws: files/info has no %s preview", vkwsPreview)
}

func vkwsOpenURL(base, sn string) string {
	return base + "/profile/" + url.PathEscape(sn)
}

type vkwsState struct {
	c       *vkwsClient
	names   map[string]string
	dialogs map[string]vkwsDialog
	avatars map[string][]byte
	muted   map[string]bool
}

func vkwsIsGroup(sn string) bool {
	return strings.HasSuffix(sn, "@chat.agent")
}

// isMuted: the buddylist holds group chats only; a group missing from it is archived and lost its mute flag. 1:1 mute comes from getUserInfo.
func (st *vkwsState) isMuted(sn string) bool {
	m, listed := st.muted[sn]
	return m || (!listed && vkwsIsGroup(sn))
}

func (st *vkwsState) refresh(ctx context.Context, sns []string) error {
	type res struct {
		sn    string
		d     vkwsDialog
		muted *bool
		err   error
	}
	jobs := make(chan string)
	out := make(chan res)
	var wg sync.WaitGroup
	for range min(vkwsScanWorkers, len(sns)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for sn := range jobs {
				d, err := st.c.history(ctx, sn)
				var muted *bool
				if err == nil && !vkwsIsGroup(sn) {
					m, merr := st.c.userMute(ctx, sn)
					muted, err = &m, merr
				}
				out <- res{sn, d, muted, err}
			}
		}()
	}
	go func() {
		for _, sn := range sns {
			jobs <- sn
		}
		close(jobs)
		wg.Wait()
		close(out)
	}()
	var expired error
	skipped := 0
	for r := range out {
		switch {
		case errors.Is(r.err, errVkwsSession):
			expired = r.err
		case r.err != nil:
			skipped++
		default:
			st.dialogs[r.sn] = r.d
			if r.muted != nil {
				st.muted[r.sn] = *r.muted
			}
		}
	}
	if skipped > 0 {
		log.Printf("vkws: getHistory failed for %d of %d dialogs", skipped, len(sns))
	}
	return expired
}

func (st *vkwsState) entries(ctx context.Context) []chatEntry {
	var es []chatEntry
	for sn, d := range st.dialogs {
		if d.unread == 0 {
			continue
		}
		title := st.names[sn]
		if title == "" {
			title = d.name
		}
		if title == "" {
			title = sn
		}
		var sender []byte
		if d.sender != "" {
			sender = st.avatar(ctx, d.sender)
		}
		msgs := make([]chatMsg, 0, len(d.msgs))
		for _, m := range d.msgs {
			cm := chatMsg{text: m.text}
			for _, id := range m.images {
				cm.photos = append(cm.photos, chatPhoto{key: "vkws/" + id, fetch: func(ctx context.Context) ([]byte, error) { return st.c.image(ctx, id) }})
			}
			if m.sender != "" {
				cm.sender = st.avatar(ctx, m.sender)
			}
			msgs = append(msgs, cm)
		}
		sn, last := sn, d.last
		read := func(ctx context.Context) error { return st.c.markRead(ctx, sn, last) }
		es = append(es, chatEntry{app: "vkws", id: sn, title: title, unread: d.unread, at: d.at, text: d.text, avatar: st.avatar(ctx, sn), sender: sender, muted: st.isMuted(sn), open: vkwsOpenURL(st.c.s.BaseURL, sn), msgs: msgs, read: read})
	}
	sort.Slice(es, func(i, j int) bool { return es[i].at.After(es[j].at) })
	return es
}

func (st *vkwsState) avatar(ctx context.Context, sn string) []byte {
	if av, ok := st.avatars[sn]; ok {
		return av
	}
	av, err := st.c.avatar(ctx, sn)
	if err != nil {
		log.Printf("%v", err)
		return nil
	}
	st.avatars[sn] = av
	return av
}

func vkwsChats(ctx context.Context, push func([]chatEntry)) error {
	s, err := loadVkwsSession(vkwsSessionPath())
	if err != nil {
		return err
	}
	c := &vkwsClient{http: &http.Client{Timeout: time.Duration(vkwsPollMs)*time.Millisecond + 30*time.Second}, s: s}
	ev, err := c.fetch(ctx, s.FetchBaseURL, true)
	if err != nil {
		return err
	}
	st := &vkwsState{c: c, names: map[string]string{}, muted: map[string]bool{}, dialogs: map[string]vkwsDialog{}, avatars: map[string][]byte{}}
	known, err := loadVkwsKnown(vkwsKnownPath())
	if err != nil {
		return err
	}
	scan := known.list()
	for _, b := range ev.buddies {
		st.names[b.sn] = b.name
		st.muted[b.sn] = b.muted
		if !known.sns[b.sn] {
			scan = append(scan, b.sn)
		}
	}
	if err := st.refresh(ctx, scan); err != nil {
		return err
	}
	shown := ""
	emit := func() {
		es := st.entries(ctx)
		key := fmt.Sprint(len(es))
		for _, e := range es {
			key += fmt.Sprintf("|%s:%d:%d:%v:%s:%d:%d", e.id, e.unread, e.at.Unix(), e.muted, e.text, len(e.sender), len(e.msgs))
		}
		if key != shown {
			shown = key
			push(es)
		}
	}
	emit()
	next, wait := ev.next, ev.wait
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		ev, err := c.fetch(ctx, next, false)
		if err != nil {
			return err
		}
		next, wait = ev.next, ev.wait
		for _, b := range ev.buddies {
			st.names[b.sn] = b.name
			st.muted[b.sn] = b.muted
		}
		var todo []string
		seen := map[string]bool{}
		for _, sn := range ev.changed {
			if !seen[sn] {
				seen[sn] = true
				todo = append(todo, sn)
			}
		}
		if len(todo) == 0 {
			continue
		}
		if err := known.add(todo); err != nil {
			return err
		}
		if err := st.refresh(ctx, todo); err != nil {
			return err
		}
		emit()
	}
}
