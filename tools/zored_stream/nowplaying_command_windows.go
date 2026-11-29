package main

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
	"unicode/utf16"
)

//go:embed nowplaying_windows.ps1
var windowsMediaScript string

//go:embed media_session_windows.ps1
var windowsMediaSession string

var mediaCommandPort = "47133"

func nowPlayingCommand(_, _ string) *exec.Cmd {
	cmd := mediaPowerShell(context.Background(), windowsMediaScript)
	cmd.Env = append(os.Environ(), "ZORED_MEDIA_PARENT="+strconv.Itoa(os.Getpid()), "ZORED_MEDIA_PORT="+mediaCommandPort)
	return cmd
}

func mediaPowerShell(ctx context.Context, script string) *exec.Cmd {
	runes := utf16.Encode([]rune(windowsMediaSession + "\n" + script))
	encoded := make([]byte, len(runes)*2)
	for i, r := range runes {
		binary.LittleEndian.PutUint16(encoded[i*2:], r)
	}
	cmd := exec.CommandContext(ctx, "powershell.exe", "-MTA", "-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(encoded))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd
}

type mediaCommandWriter struct{}

func (mediaCommandWriter) Write(p []byte) (int, error) {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", mediaCommandPort), time.Second)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	return conn.Write(p)
}

func nowPlayingWriter(_ io.Writer) io.Writer { return mediaCommandWriter{} }
