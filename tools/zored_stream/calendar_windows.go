package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"

	"github.com/zored/stream/tools/zored_stream/internal/winmedia"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

type outlookCalendarRequest struct {
	Action string
	From   int64
	To     int64
	ID     string
	Start  int64
	Done   bool
}

type outlookCalendarItem struct {
	ID, GlobalID, Title, Notes string
	Start, End                 int64
	AllDay, Reminder, Done     bool
}

const outlookCalendarScript = `
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)

function LocalDate([long]$unix) {
    [DateTimeOffset]::FromUnixTimeSeconds($unix).LocalDateTime
}

function UTCSeconds([datetime]$date) {
    [DateTimeOffset]::new([datetime]::SpecifyKind($date, [DateTimeKind]::Utc)).ToUnixTimeSeconds()
}

function LocalSeconds([datetime]$date) {
    [DateTimeOffset]::new([datetime]::SpecifyKind($date, [DateTimeKind]::Local)).ToUnixTimeSeconds()
}

function Appointments($folder, [datetime]$start, [datetime]$end) {
    $items = $folder.Items
    $items.Sort('[Start]', $false)
    $items.IncludeRecurrences = $true
    $since = $start.ToString('g')
    $until = $end.ToString('g')
    $filtered = $items.Restrict("[End] >= '$since' AND [Start] <= '$until'")
    $count = 0
    for ($item = $filtered.GetFirst(); $null -ne $item; $item = $filtered.GetNext()) {
        if ((++$count) -gt 4096) { throw 'Outlook calendar query exceeded 4096 appointments' }
        if ($item.Class -eq 26) { $item }
    }
}

try {
    $request = ConvertFrom-Json -InputObject ([Console]::In.ReadToEnd())
    if ($null -eq [type]::GetTypeFromProgID('Outlook.Application')) {
        throw 'Classic Outlook for Windows is required (Outlook.Application is not registered)'
    }
    $outlook = New-Object -ComObject Outlook.Application
    $session = $outlook.GetNamespace('MAPI')
    switch ($request.Action) {
        'fetch' {
            $calendar = $session.GetDefaultFolder(9)
            $tasks = $session.GetDefaultFolder(13)
            $start = LocalDate $request.From
            $end = LocalDate $request.To
            $today = [datetime]::Today
            $todayFilter = $today.ToString('g')
            $taskItems = $tasks.Items.Restrict("[Complete] = False OR [DateCompleted] >= '$todayFilter'")
            $rows = @(
                foreach ($item in (Appointments $calendar $start $end.AddMinutes(1))) {
                    $starts = UTCSeconds $item.StartUTC
                    $ends = UTCSeconds $item.EndUTC
                    if ($ends -le $request.From -or $starts -ge $request.To) { continue }
                    @{
                        ID = [string]$item.EntryID; GlobalID = [string]$item.GlobalAppointmentID
                        Title = [string]$item.Subject
                        Notes = [string]$item.Body; Start = $starts; End = $ends
                        AllDay = [bool]$item.AllDayEvent
                    }
                }
                foreach ($item in $taskItems) {
                    if ($item.Class -ne 48) { continue }
                    $done = [bool]$item.Complete
                    $date = [datetime]$item.DueDate
                    $allDay = $true
                    if ($item.ReminderSet) {
                        $date = [datetime]$item.ReminderTime
                        $allDay = $false
                    }
                    if ($done) {
                        $completed = [datetime]$item.DateCompleted
                        if ($completed -lt $today -or $completed -ge $end) { continue }
                        if ($date.Year -ge 4501) { $date = $completed; $allDay = $true }
                    } elseif ($date.Year -ge 4501 -or $date -ge $end) {
                        continue
                    }
                    $seconds = LocalSeconds $date
                    @{
                        ID = [string]$item.EntryID; Title = [string]$item.Subject
                        Notes = [string]$item.Body; Start = $seconds; End = $seconds
                        AllDay = $allDay; Reminder = $true; Done = $done
                    }
                }
            )
            [Console]::WriteLine((ConvertTo-Json -InputObject $rows -Compress))
        }
        'complete' {
            $tasks = $session.GetDefaultFolder(13)
            $item = $session.GetItemFromID($request.ID, $tasks.StoreID)
            if ($item.Class -ne 48 -or $item.Parent.EntryID -ne $tasks.EntryID) {
                throw 'Outlook task is no longer in the default Tasks folder'
            }
            if ($item.Complete -ne $request.Done) {
                $item.Complete = $request.Done
                $item.Save()
            }
        }
        'open' {
            $calendar = $session.GetDefaultFolder(9)
            $start = LocalDate $request.Start
            foreach ($item in (Appointments $calendar $start.AddMinutes(-1) $start.AddMinutes(1))) {
                if ($item.EntryID -eq $request.ID -and (UTCSeconds $item.StartUTC) -eq $request.Start) {
                    $item.Display($false)
                    exit 0
                }
            }
            throw 'Outlook appointment is no longer in the default Calendar folder at the selected time'
        }
        default { throw 'Unknown Outlook calendar action' }
    }
} catch {
    [Console]::Error.WriteLine($_.Exception.Message)
    exit 1
}
`

var outlookCalendarCommand = sync.OnceValue(func() string {
	chars := utf16.Encode([]rune(outlookCalendarScript))
	data := make([]byte, 2*len(chars))
	for i, char := range chars {
		binary.LittleEndian.PutUint16(data[2*i:], char)
	}
	return base64.StdEncoding.EncodeToString(data)
})

func runOutlookCalendar(req outlookCalendarRequest) ([]byte, error) {
	input, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell.exe", "-STA", "-NoProfile", "-NonInteractive",
		"-EncodedCommand", outlookCalendarCommand())
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	cmd.Stdin = bytes.NewReader(input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("Outlook calendar %s: %w", req.Action, ctx.Err())
	}
	if err != nil {
		return nil, fmt.Errorf("Outlook calendar %s: %w %s", req.Action, err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

func calFetch(from, to time.Time) ([]calItem, error) {
	out, err := runOutlookCalendar(outlookCalendarRequest{Action: "fetch", From: from.Unix(), To: to.Unix()})
	if err != nil {
		return nil, err
	}
	return decodeOutlookCalendar(out)
}

func decodeOutlookCalendar(out []byte) ([]calItem, error) {
	var rows []outlookCalendarItem
	if err := json.Unmarshal(out, &rows); err != nil {
		return nil, fmt.Errorf("Outlook calendar JSON: %w", err)
	}
	items := make([]calItem, len(rows))
	for i, row := range rows {
		if row.ID == "" {
			return nil, fmt.Errorf("Outlook calendar item %d has no entry ID", i)
		}
		id := outlookEventID(row)
		if row.Reminder {
			id = "task:" + row.ID
		}
		items[i] = calItem{id: id, ext: row.ID, title: row.Title, notes: row.Notes,
			start: time.Unix(row.Start, 0), end: time.Unix(row.End, 0),
			allDay: row.AllDay, reminder: row.Reminder, done: row.Done}
	}
	return items, nil
}

func outlookEventID(row outlookCalendarItem) string {
	const globalIDHeader = "040000008200E00074C5B7101A82E008"
	globalID := strings.ToUpper(row.GlobalID)
	if len(globalID) >= 80 && strings.HasPrefix(globalID, globalIDHeader) {
		// MS-OXOCAL uses bytes 16–19 for a recurrence exception's original date.
		return "event:global:" + globalIDHeader + "00000000" + globalID[40:]
	}
	return "event:entry:" + row.ID
}

func calSetDone(id string, done bool) error {
	entry, ok := strings.CutPrefix(id, "task:")
	if !ok || entry == "" {
		return fmt.Errorf("invalid Outlook task ID")
	}
	_, err := runOutlookCalendar(outlookCalendarRequest{Action: "complete", ID: entry, Done: done})
	return err
}

func calOpen(it calItem) error {
	if it.ext == "" || it.reminder {
		return fmt.Errorf("invalid Outlook appointment")
	}
	if err := winmedia.UnlockForeground(); err != nil {
		log.Printf("calendar: allow Outlook foreground: %v", err)
	}
	_, err := runOutlookCalendar(outlookCalendarRequest{Action: "open", ID: it.ext, Start: it.start.Unix()})
	return err
}

var windowsCalendarFont = sync.OnceValue(func() *opentype.Font {
	for _, root := range []string{
		filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "Windows"),
		os.Getenv("WINDIR"),
	} {
		data, err := os.ReadFile(filepath.Join(root, "Fonts", "JetBrainsMono-Regular.ttf"))
		if err != nil {
			continue
		}
		face, err := opentype.Parse(data)
		if err == nil {
			return face
		}
		log.Printf("calendar: load JetBrains Mono: %v", err)
	}
	log.Print("calendar: JetBrains Mono unavailable, using Go Mono")
	return chatLabelFont
})

const calImageScale = 4

func calPNG(w, h float64, rotate bool, bg uint32, texts []calText) (string, error) {
	bounds := image.Rect(0, 0, int(w*calImageScale), int(h*calImageScale))
	canvas := image.NewRGBA(bounds)
	if bg != 0 {
		draw.Draw(canvas, bounds, chatColor(bg), image.Point{}, draw.Src)
	}
	for _, text := range texts {
		if err := drawCalendarText(canvas, text); err != nil {
			return "", err
		}
	}
	if rotate {
		rotated := image.NewRGBA(image.Rect(0, 0, bounds.Dy(), bounds.Dx()))
		for y := 0; y < bounds.Dy(); y++ {
			for x := 0; x < bounds.Dx(); x++ {
				rotated.SetRGBA(y, bounds.Dx()-1-x, canvas.RGBAAt(x, y))
			}
		}
		canvas = rotated
	}
	var data bytes.Buffer
	if err := png.Encode(&data, canvas); err != nil {
		return "", fmt.Errorf("calendar PNG: %w", err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(data.Bytes()), nil
}

func drawCalendarText(canvas *image.RGBA, text calText) error {
	face, err := opentype.NewFace(windowsCalendarFont(), &opentype.FaceOptions{Size: text.size * calImageScale, DPI: 72})
	if err != nil {
		return fmt.Errorf("calendar font: %w", err)
	}
	defer face.Close()
	box := image.Rect(int(text.x*calImageScale), int(text.y*calImageScale),
		int((text.x+text.w)*calImageScale), int((text.y+text.h)*calImageScale))
	drawer := font.Drawer{Dst: canvas.SubImage(box).(*image.RGBA), Face: face}
	mainColor, tailColor := chatColor(text.rgb), chatColor(text.tailRGB)
	main, tail := []rune(text.text), []rune(text.tail)
	runes := append(main, tail...)
	width := fixed.I(box.Dx())
	step := fixed.Int26_6(text.size * 1.25 * calImageScale * 64)
	y := fixed.I(box.Min.Y) + face.Metrics().Ascent
	for start := 0; start < len(runes) && y < fixed.I(box.Max.Y); y += step {
		end := start + 1
		for end < len(runes) && drawer.MeasureString(string(runes[start:end+1])) <= width {
			end++
		}
		x := fixed.I(box.Min.X)
		if text.center {
			x += (width - drawer.MeasureString(string(runes[start:end]))) / 2
		}
		drawer.Dot = fixed.Point26_6{X: x, Y: y}
		split := min(max(start, len(main)), end)
		drawer.Src = mainColor
		drawer.DrawString(string(runes[start:split]))
		drawer.Src = tailColor
		drawer.DrawString(string(runes[split:end]))
		start = end
	}
	return nil
}
