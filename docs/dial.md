# Ulanzi D100H

Pair **Ulanzi Dial** to the host in Bluetooth settings and select that host on the dial. Close Ulanzi Studio or a separate `dialctl` listener. If the Windows battery poll disrupts the connection, pause it while testing.

The daemon connects over Bluetooth GATT through [d100h](https://github.com/zored/d100h) and retries after 10 seconds on failure. Keep-alive packets suppress the dial's native volume events while connected. The daemon does not write persistent device settings.

## Default bindings

IDs follow the [observed input map](https://github.com/zored/d100h/blob/main/docs/experiments.md#gatt-input-map).

| Input | ID | Tap | Turn while held (left / right) |
|---|---|---|---|
| Knob | 8 | Play / pause | Display brightness down / up |
| Left side, upper | 4 | Russian layout | Previous / next track |
| Left side, lower | 6 | English layout | Seek backward / forward |

With none of these held, turning the knob lowers or raises system volume. Taps fire on release only if no turn occurred during the hold. If several modifiers are held, the knob takes priority, then 4, then 6. A turn suppresses taps for every held modifier. Track changes fire once per detent.

The other buttons still act on press: 1 previous track, 2 play / pause, 3 next track, 5 volume up, 7 Now Playing. Button 6 no longer opens Orca.

## Platform limits

- macOS uses CoreAudio, media keys (Accessibility), MediaRemote seek and DisplayServices brightness. Brightness needs a main display supported by DisplayServices. Enable English and Russian in Keyboard → Input Sources.
- Windows uses Core Audio, SendInput, GSMTC seek through the existing Windows PowerShell helper, and DDC/CI brightness on the primary monitor. Enable DDC/CI in the monitor menu; an internal panel without DDC/CI is unsupported. Add English and Russian keyboard layouts, and run the daemon as the interactive user. Windows applies the layout to the foreground window; an elevated window may reject the request.
- Seek needs an active player that exposes a seekable timeline. Check the daemon log for connection and action errors.

## Overrides

`-dial=false` disables GATT input. `-dial-config /absolute/path/dial.json` can override individual actions with HTTP POSTs to numeric loopback addresses. An empty string disables an action. Omitted keys retain their defaults.

```json
{
  "bindings": {
    "press.7": "",
    "turn.cw.6": "http://127.0.0.1:47119/seek/forward"
  }
}
```

Keys are `turn.cw`, `turn.ccw`, their held variants (append `.4`, `.6` or `.8`), `press.N` and `release.N`. For modifiers, both configured edges run only on a tap. A disconnect clears gesture state and releases any dispatched custom presses with a configured release.

## Windows update

After pulling, run `go vet ./...`, `go test ./...` and `go build -o zored_stream.new.exe .` in `tools\zored_stream`. Stop the current daemon in its interactive session, back up the installed executable, replace it with the new build and restart the same launch task with its existing arguments. Check the log for `dial: connected over GATT`, then try both directions and each tap with a seekable player. Hold each modifier, turn once and release: release must neither switch layouts nor toggle playback.
