package main

import (
	"fmt"
	"html"
	"math"
	"strings"
	"sync"
	"time"
)

const (
	agentInput     = "input"
	agentDone      = "done"
	agentWorking   = "working"
	agentRead      = "read"
	agentMaxDots   = 16
	agentSlide     = 150 * time.Millisecond
	agentStripFor  = 2 * time.Second
	agentOpenAfter = 150 * time.Millisecond
)

type agentPos struct{ x, y, r float64 }

func agentLayout(sizes []int) []agentPos {
	m := len(sizes)
	cols := int(math.Ceil(math.Sqrt(float64(m))))
	rows := (m + cols - 1) / cols
	cell := 88 / float64(max(cols, rows))
	var out []agentPos
	for g, k := range sizes {
		row, col := g/cols, g%cols
		inRow := min(cols, m-row*cols)
		cx := 50 + (float64(col)-float64(inRow-1)/2)*cell
		cy := 50 + (float64(row)-float64(rows-1)/2)*cell
		if k == 1 {
			out = append(out, agentPos{cx, cy, cell * 0.36})
			continue
		}
		ring := cell * 0.27
		r := min(cell*0.2, math.Pi*ring/float64(k)*0.9)
		for i := range k {
			a := -math.Pi/2 + 2*math.Pi*float64(i)/float64(k)
			out = append(out, agentPos{cx + ring*math.Cos(a), cy + ring*math.Sin(a), r})
		}
	}
	return out
}

func agentRing(from, to agentPos, t float64) agentPos {
	e := t * t * (3 - 2*t)
	return agentPos{from.x + (to.x-from.x)*e, from.y + (to.y-from.y)*e, from.r + (to.r-from.r)*e}
}

var emojiSet = sync.OnceValue(func() map[string]string {
	set := map[string]string{}
	for _, g := range emojiGroups {
		for _, e := range g {
			set[e] = e
			set[strings.ReplaceAll(e, "\uFE0F", "")] = e
		}
	}
	return set
})

func titleEmoji(title string) string {
	r := []rune(strings.TrimSpace(title))
	for n := min(len(r), 10); n > 0; n-- {
		if e, ok := emojiSet()[string(r[:n])]; ok {
			return e
		}
	}
	return ""
}

func agentStep(i, d, n int) int {
	if i < 0 {
		if d > 0 {
			return 0
		}
		return n - 1
	}
	return ((i+d)%n + n) % n
}

type agentSelection struct {
	current   string
	previous  string
	changedAt time.Time
}

func (s *agentSelection) selectChat(id string) bool {
	if id == s.current {
		return false
	}
	s.previous, s.current, s.changedAt = s.current, id, time.Now()
	return true
}

func (s agentSelection) progress() float64 {
	return min(1, float64(time.Since(s.changedAt))/float64(agentSlide))
}

type agentDotSpec struct {
	kind     string
	emoji    string
	pinned   bool
	initials string
}

type agentTileStyle struct {
	countFont     string
	emojiFont     string
	emojiSize     float64
	emojiBaseline float64
	initialsFont  string
	emojiShadow   bool
}

type agentTileContext struct {
	percent float64
	height  int
	color   string
}

type agentTileFrame struct {
	dots              []agentDotSpec
	groups            []int
	current, previous int
	progress          float64
	context           *agentTileContext
	unavailable       bool
}

func agentShape(b *strings.Builder, x, y, r float64, paint string) {
	fmt.Fprintf(b, `<circle cx="%.1f" cy="%.1f" r="%.1f" %s/>`, x, y, r, paint)
}

func agentDotFill(kind string) string {
	switch kind {
	case agentInput:
		return amber
	case agentDone:
		return "#fff"
	default:
		return gray
	}
}

func drawAgentDot(b *strings.Builder, p agentPos, dot agentDotSpec, style agentTileStyle) {
	if dot.pinned {
		agentShape(b, p.x, p.y, p.r+min(p.r*0.45, 6), `fill="`+pink+`"`)
	}
	opacity := 1.0
	if dot.kind == agentRead {
		agentShape(b, p.x, p.y, p.r-1, `fill="none" stroke="`+gray+`" stroke-width="2"`)
		opacity = 0.4
	} else {
		agentShape(b, p.x, p.y, p.r, `fill="`+agentDotFill(dot.kind)+`"`)
	}
	switch {
	case dot.emoji != "":
		size := p.r * style.emojiSize
		filter := ""
		if style.emojiShadow {
			filter = ` filter="url(#shade)"`
		}
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="middle" font-family="%s" font-size="%.1f" opacity="%g"%s>%s</text>`,
			p.x, p.y+p.r*style.emojiBaseline, style.emojiFont, size, opacity, filter, html.EscapeString(dot.emoji))
	case dot.initials != "":
		fmt.Fprintf(b, `<text x="%.1f" y="%.1f" text-anchor="middle" font-family="%s" font-weight="bold" font-size="%.1f" fill="#000">%s</text>`,
			p.x, p.y+p.r*0.3, style.initialsFont, p.r*0.94, html.EscapeString(dot.initials))
	case style.initialsFont != "":
		b.WriteString(iconAt("chat-dots", "#000", p.x, p.y, p.r*1.4))
	}
}

func agentTileSVG(frame agentTileFrame, style agentTileStyle) string {
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">`)
	if ctx := frame.context; ctx != nil {
		fmt.Fprintf(&b, `<rect width="%.1f" height="%d" fill="%s"/>`, min(ctx.percent, 100), ctx.height, ctx.color)
	}
	switch n := len(frame.dots); {
	case frame.unavailable:
		fmt.Fprintf(&b, `<path d="M44 44l12 12m0-12L44 56" stroke="%s" stroke-width="2.5"/>`, gray)
	case n == 0:
		fmt.Fprintf(&b, `<circle cx="50" cy="50" r="7" fill="none" stroke="%s" stroke-width="2.5"/>`, gray)
	case n > agentMaxDots:
		fill := "#fff"
		for _, dot := range frame.dots {
			if dot.kind == agentInput {
				fill = amber
				break
			}
		}
		fmt.Fprintf(&b, `<text x="50" y="50" dy="0.35em" text-anchor="middle" font-family="%s" font-size="56" fill="%s">%d</text>`, style.countFont, fill, n)
	default:
		if style.emojiShadow {
			b.WriteString(`<defs><filter id="shade" x="-50%" y="-50%" width="200%" height="200%"><feDropShadow dx="0" dy="1" stdDeviation="1.5" flood-color="#000" flood-opacity="0.6"/></filter></defs>`)
		}
		groups := frame.groups
		if len(groups) == 0 {
			groups = make([]int, n)
			for i := range groups {
				groups[i] = 1
			}
		}
		positions := agentLayout(groups)
		for i, dot := range frame.dots {
			drawAgentDot(&b, positions[i], dot, style)
		}
		if frame.current >= 0 {
			p := positions[frame.current]
			if frame.previous >= 0 {
				p = agentRing(positions[frame.previous], p, frame.progress)
			}
			fmt.Fprintf(&b, `<circle cx="%.1f" cy="%.1f" r="%.1f" fill="none" stroke="#fff" stroke-width="1.5"/>`, p.x, p.y, p.r+2.5)
		}
	}
	b.WriteString(`</svg>`)
	return dataURI(b.String())
}
